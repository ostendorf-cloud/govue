// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package mcpauth_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ostendorf-cloud/govue/api"
	"github.com/ostendorf-cloud/govue/mcpauth"
	"github.com/ostendorf-cloud/govue/ratelimit"
)

// probe is the handler behind a guard. It records that it ran and the body it
// read, so a test sees what the guard passed on.
type probe struct {
	reached int
	body    string
	// deadline is the deadline of the request context, zero when it has none.
	deadline time.Time
	// contentLength is the length the handler saw.
	contentLength int64
}

func (p *probe) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p.reached++
	raw, _ := io.ReadAll(r.Body)
	p.body = string(raw)
	p.contentLength = r.ContentLength
	p.deadline, _ = r.Context().Deadline()
	w.WriteHeader(http.StatusOK)
}

// errorCode reads the code of the api error shape out of an answer.
func errorCode(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	var got struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("answer %q is not the error shape: %v", rec.Body.String(), err)
	}
	return got.Error.Code
}

// countingBody is a request body that reports whether the guard read it.
type countingBody struct {
	r     io.Reader
	reads int
}

func (b *countingBody) Read(p []byte) (int, error) {
	b.reads++
	return b.r.Read(p)
}

func (b *countingBody) Close() error { return nil }

// bodyMode sends one request through one guard mode, with a request that is
// good in every other respect, and returns the answer.
type bodyMode struct {
	name string
	// serve runs body through the guard in front of p.
	serve func(t *testing.T, p *probe, body io.Reader) *httptest.ResponseRecorder
}

// tokenBodyMode is the token guard with a valid token and the body cap
// testMaxBody.
func tokenBodyMode() bodyMode {
	return bodyMode{name: "token mode", serve: func(t *testing.T, p *probe, body io.Reader) *httptest.ResponseRecorder {
		t.Helper()
		w := newWorld(t)
		secret, _ := w.mint("read", time.Hour)
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/mcp", body)
		req.Header.Set("Authorization", bearer(secret))
		rec := httptest.NewRecorder()
		w.guard.Middleware(p).ServeHTTP(rec, req)
		return rec
	}}
}

// anonymousBodyMode is the anonymous guard with the body cap testMaxBody. Its
// budgets are generous, so only the body decides.
func anonymousBodyMode() bodyMode {
	return bodyMode{name: "anonymous mode", serve: func(t *testing.T, p *probe, body io.Reader) *httptest.ResponseRecorder {
		t.Helper()
		a := newAnon(t)
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/mcp", body)
		req.RemoteAddr = anonRemote
		rec := httptest.NewRecorder()
		a.guard.Middleware(p).ServeHTTP(rec, req)
		return rec
	}}
}

// bodyModes lists the modes the body rules hold in.
func bodyModes() []bodyMode {
	return []bodyMode{tokenBodyMode(), anonymousBodyMode()}
}

func TestMiddleware_Body(t *testing.T) {
	t.Parallel()

	atCap := `{"a":"` + strings.Repeat("x", testMaxBody-8) + `"}`
	if len(atCap) != testMaxBody {
		t.Fatalf("fixture is %d bytes, want %d", len(atCap), testMaxBody)
	}
	overCap := `{"a":"` + strings.Repeat("x", testMaxBody-7) + `"}`

	// opaque hides the length of a body from the request, like a chunked one.
	opaque := func(s string) io.Reader { return io.NopCloser(strings.NewReader(s)) }

	for _, mode := range bodyModes() {
		t.Run(mode.name, func(t *testing.T) {
			t.Parallel()
			for _, tc := range []struct {
				name        string
				body        io.Reader
				wantStatus  int
				wantCode    string
				wantReached bool
				// wantBody is what the handler must read, for a request that passes.
				wantBody string
			}{
				{
					name: "an object", body: strings.NewReader(`{"jsonrpc":"2.0","id":1}`), wantStatus: http.StatusOK,
					wantReached: true, wantBody: `{"jsonrpc":"2.0","id":1}`,
				},
				{name: "an empty body", body: strings.NewReader(""), wantStatus: http.StatusOK, wantReached: true},
				{
					name: "white space only", body: strings.NewReader(" \n\t\r"), wantStatus: http.StatusOK,
					wantReached: true, wantBody: " \n\t\r",
				},
				{
					name: "a body at the cap", body: strings.NewReader(atCap), wantStatus: http.StatusOK,
					wantReached: true, wantBody: atCap,
				},
				{
					name: "a body at the cap of unknown length", body: opaque(atCap), wantStatus: http.StatusOK,
					wantReached: true, wantBody: atCap,
				},
				{
					name: "a bracket inside an object", body: strings.NewReader(`{"a":[1]}`), wantStatus: http.StatusOK,
					wantReached: true, wantBody: `{"a":[1]}`,
				},
				{
					name: "a bracket inside a string", body: strings.NewReader(`"[x"`), wantStatus: http.StatusOK,
					wantReached: true, wantBody: `"[x"`,
				},
				{
					name: "a body one byte over the cap", body: strings.NewReader(overCap),
					wantStatus: http.StatusRequestEntityTooLarge, wantCode: api.CodeRequestTooLarge,
				},
				{
					name: "a body over the cap of unknown length", body: opaque(overCap),
					wantStatus: http.StatusRequestEntityTooLarge, wantCode: api.CodeRequestTooLarge,
				},
				{
					name: "an array", body: strings.NewReader(`[{"jsonrpc":"2.0","id":1}]`),
					wantStatus: http.StatusBadRequest, wantCode: api.CodeInvalidArgument,
				},
				{
					name: "an empty array", body: strings.NewReader(`[]`),
					wantStatus: http.StatusBadRequest, wantCode: api.CodeInvalidArgument,
				},
				{
					name: "an array after a space", body: strings.NewReader(` [{}]`),
					wantStatus: http.StatusBadRequest, wantCode: api.CodeInvalidArgument,
				},
				{
					name: "an array after a tab, a line feed and a return", body: strings.NewReader("\t\n\r[{}]"),
					wantStatus: http.StatusBadRequest, wantCode: api.CodeInvalidArgument,
				},
				{
					name: "an array of unknown length", body: opaque(`[{}]`),
					wantStatus: http.StatusBadRequest, wantCode: api.CodeInvalidArgument,
				},
				{
					name: "an array over the cap", body: strings.NewReader("[" + strings.Repeat("1,", testMaxBody) + "1]"),
					wantStatus: http.StatusRequestEntityTooLarge, wantCode: api.CodeRequestTooLarge,
				},
			} {
				t.Run(tc.name, func(t *testing.T) {
					t.Parallel()
					p := &probe{}
					rec := mode.serve(t, p, tc.body)

					if rec.Code != tc.wantStatus {
						t.Fatalf("status = %d, want %d (body %q)", rec.Code, tc.wantStatus, rec.Body.String())
					}
					if tc.wantCode != "" {
						if got := errorCode(t, rec); got != tc.wantCode {
							t.Errorf("code = %q, want %q", got, tc.wantCode)
						}
					}
					if (p.reached == 1) != tc.wantReached || p.reached > 1 {
						t.Fatalf("handler ran %d times, want reached = %v", p.reached, tc.wantReached)
					}
					if tc.wantReached {
						if p.body != tc.wantBody {
							t.Errorf("handler read %q, want %q", p.body, tc.wantBody)
						}
						if p.contentLength != int64(len(tc.wantBody)) {
							t.Errorf("handler saw ContentLength %d, want %d", p.contentLength, len(tc.wantBody))
						}
					}
				})
			}
		})
	}
}

func TestMiddleware_BodyCostsAnUnauthenticatedClientNothing(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name string
		auth string
	}{
		{name: "no token"},
		{name: "an unknown token", auth: bearer("tst_" + strings.Repeat("A", 43))},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t)
			body := &countingBody{r: strings.NewReader(`[{}]`)}
			req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/mcp", body)
			if tc.auth != "" {
				req.Header.Set("Authorization", tc.auth)
			}
			p := &probe{}
			rec := httptest.NewRecorder()
			w.guard.Middleware(p).ServeHTTP(rec, req)

			if rec.Code != http.StatusUnauthorized {
				t.Errorf("status = %d, want 401 and not the refusal of the body", rec.Code)
			}
			if body.reads != 0 {
				t.Errorf("the guard read the body %d times before it knew the token", body.reads)
			}
		})
	}
}

func TestMiddleware_ARefusedBodyCostsTheCall(t *testing.T) {
	t.Parallel()

	calls := ratelimit.New(1, time.Hour, 10)
	w := newWorld(t, func(c *mcpauth.Config) { c.Calls = calls })
	secret, _ := w.mint("read", time.Hour)

	send := func(body string) int {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/mcp", strings.NewReader(body))
		req.Header.Set("Authorization", bearer(secret))
		rec := httptest.NewRecorder()
		w.guard.Middleware(&probe{}).ServeHTTP(rec, req)
		return rec.Code
	}

	if got := send(`[{}]`); got != http.StatusBadRequest {
		t.Fatalf("an array: status = %d, want 400", got)
	}
	if got := send(`{}`); got != http.StatusTooManyRequests {
		t.Errorf("the next call: status = %d, want 429, the array spent the one call", got)
	}
}
