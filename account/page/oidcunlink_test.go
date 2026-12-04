// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package page

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/ostendorf-cloud/govue/account"
	"github.com/ostendorf-cloud/govue/api"
	"github.com/ostendorf-cloud/govue/logging"
)

const (
	issuerOne = "https://one.example.test"
	issuerTwo = "https://two.example.test"
)

// listAnswer is the OIDC part of the info answer as the unlink page reads it.
type listAnswer struct {
	OIDC struct {
		Linked     bool `json:"linked"`
		Unlink     bool `json:"unlink"`
		Identities []struct {
			ID       string `json:"id"`
			Provider string `json:"provider"`
			Label    string `json:"label"`
		} `json:"identities"`
	} `json:"oidc"`
}

func readList(t *testing.T, w *httptest.ResponseRecorder) listAnswer {
	t.Helper()

	var got listAnswer
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatalf("body %q is no info answer: %v", w.Body.String(), err)
	}

	return got
}

// withSet swaps the single provider of the fixture for a set of two.
func withSet(t *testing.T) func(*Config) {
	t.Helper()

	return func(c *Config) {
		c.OIDC.Provider = nil
		c.OIDC.Providers = newOIDCSet(t, map[string]string{"keycloak": issuerOne, "example-cloud": issuerTwo},
			"keycloak", "example-cloud")
	}
}

// withRequestLog gives the request a context logger that writes to logs. The
// line of a failed request goes to that logger and not to the one of the
// fixture, which only the handlers' own lines reach.
func withRequestLog(logs *syncBuffer) func(*http.Request) {
	return func(r *http.Request) {
		logger := slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
		*r = *r.WithContext(logging.NewContext(r.Context(), logger))
	}
}

// assertLoggedByType checks that the request log holds the failure line and
// that the store error text, with its marker and its subject, is not in it.
func assertLoggedByType(t *testing.T, logs *syncBuffer) {
	t.Helper()

	logged := logs.String()
	if !strings.Contains(logged, "request failed") {
		t.Fatalf("the request log has no failure line: %q", logged)
	}

	assertNoLeak(t, "the request log", logged)
}

func TestInfoListsTheIdentities(t *testing.T) {
	t.Parallel()

	t.Run("a set names each identity by its provider", func(t *testing.T) {
		t.Parallel()

		fx := newUnlinkFixture(t, withSet(t))
		fx.links.hold(issuerOne, linkSubject, fx.id.ID)
		fx.links.hold(issuerTwo, otherSubject, fx.id.ID)
		fx.links.hold(issuerOne, "someone-else", "another-account")

		w := get(fx.h.Info())
		if w.Code != http.StatusOK {
			t.Fatalf("Info = %d %s, want 200", w.Code, w.Body.String())
		}

		got := readList(t, w)
		if !got.OIDC.Unlink || !got.OIDC.Linked || len(got.OIDC.Identities) != 2 {
			t.Fatalf("oidc = %+v, want unlink, linked and two identities", got.OIDC)
		}

		first, second := got.OIDC.Identities[0], got.OIDC.Identities[1]
		if first.Provider != "keycloak" || first.Label != "Sign in with keycloak" {
			t.Errorf("first = %+v, want the keycloak provider and its label", first)
		}

		if second.Provider != "example-cloud" || second.Label != "Sign in with example-cloud" {
			t.Errorf("second = %+v, want the example-cloud provider and its label", second)
		}

		if first.ID == "" || first.ID == second.ID {
			t.Errorf("handles %q and %q must be set and differ", first.ID, second.ID)
		}

		// Subject, issuer and the other account's identity stay on the server.
		assertNoLeak(t, "the info answer", w.Body.String(), issuerOne, issuerTwo, "someone-else", "another-account")
	})

	t.Run("a single provider gives handles without a name", func(t *testing.T) {
		t.Parallel()

		fx := newUnlinkFixture(t)
		fx.links.hold("https://issuer.example.test", linkSubject, fx.id.ID)

		w := get(fx.h.Info())
		got := readList(t, w)

		if len(got.OIDC.Identities) != 1 || got.OIDC.Identities[0].ID == "" {
			t.Fatalf("identities = %+v, want one with a handle", got.OIDC.Identities)
		}

		if got.OIDC.Identities[0].Provider != "" || got.OIDC.Identities[0].Label != "" {
			t.Errorf("identity = %+v, want no provider and no label for a single provider", got.OIDC.Identities[0])
		}

		assertNoLeak(t, "the info answer", w.Body.String(), "issuer.example.test")
	})

	t.Run("an issuer the set does not hold shows without a name", func(t *testing.T) {
		t.Parallel()

		fx := newUnlinkFixture(t, withSet(t))
		fx.links.hold("https://retired.example.test", linkSubject, fx.id.ID)

		w := get(fx.h.Info())
		got := readList(t, w)

		if len(got.OIDC.Identities) != 1 || got.OIDC.Identities[0].Provider != "" {
			t.Errorf("identities = %+v, want one with no provider", got.OIDC.Identities)
		}

		assertNoLeak(t, "the info answer", w.Body.String(), "retired.example.test")
	})

	t.Run("an account without a link has an empty list", func(t *testing.T) {
		t.Parallel()

		fx := newUnlinkFixture(t)

		got := readList(t, get(fx.h.Info()))
		if !got.OIDC.Unlink || got.OIDC.Linked || len(got.OIDC.Identities) != 0 {
			t.Errorf("oidc = %+v, want unlink and no identity", got.OIDC)
		}
	})

	t.Run("a site without the identity interface offers no list", func(t *testing.T) {
		t.Parallel()

		fx := newUnlinkFixture(t, func(c *Config) { c.OIDC.Identities = nil })
		fx.links.hold("https://issuer.example.test", linkSubject, fx.id.ID)

		w := get(fx.h.Info())

		var keys struct {
			OIDC map[string]json.RawMessage `json:"oidc"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &keys); err != nil {
			t.Fatal(err)
		}

		if string(keys.OIDC["unlink"]) != "false" {
			t.Errorf("unlink = %s, want false", keys.OIDC["unlink"])
		}

		if _, ok := keys.OIDC["identities"]; ok {
			t.Error("the answer lists identities without the interface")
		}

		if !readList(t, w).OIDC.Linked {
			t.Error("linked is false, Linked still answers for the old interface")
		}
	})

	t.Run("a failing list is an opaque 500", func(t *testing.T) {
		t.Parallel()

		fx := newUnlinkFixture(t)
		fx.links.listErr = errors.New("marker-cause-text " + linkSubject)

		reqLogs := &syncBuffer{}

		r := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/info", nil)
		withRequestLog(reqLogs)(r)

		w := httptest.NewRecorder()
		fx.h.Info().ServeHTTP(w, r)

		if w.Code != http.StatusInternalServerError || codeOf(t, w) != api.CodeInternal {
			t.Errorf("Info = %d %s, want 500 %s", w.Code, w.Body.String(), api.CodeInternal)
		}

		assertNoLeak(t, "the info answer", w.Body.String())
		assertLoggedByType(t, reqLogs)
	})

	t.Run("a failing Linked of a site without the identity interface is an opaque 500", func(t *testing.T) {
		t.Parallel()

		fx := newUnlinkFixture(t, func(c *Config) { c.OIDC.Identities = nil })
		fx.links.linkedErr = errors.New("marker-cause-text " + linkSubject)

		reqLogs := &syncBuffer{}

		r := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/info", nil)
		withRequestLog(reqLogs)(r)

		w := httptest.NewRecorder()
		fx.h.Info().ServeHTTP(w, r)

		if w.Code != http.StatusInternalServerError || codeOf(t, w) != api.CodeInternal {
			t.Errorf("Info = %d %s, want 500 %s", w.Code, w.Body.String(), api.CodeInternal)
		}

		assertNoLeak(t, "the info answer", w.Body.String())
		assertLoggedByType(t, reqLogs)
	})
}

func TestOIDCUnlink(t *testing.T) {
	t.Parallel()

	const issuer = unlinkIssuer

	t.Run("removes the identity and reports it", func(t *testing.T) {
		t.Parallel()

		fx := newUnlinkFixture(t)
		fx.links.hold(issuer, linkSubject, fx.id.ID)
		fx.links.hold(issuer, otherSubject, fx.id.ID)

		handle := fx.links.handleOf(linkSubject)

		w := fx.unlink(handle, fixPassword)
		if w.Code != http.StatusNoContent {
			t.Fatalf("unlink = %d %s, want 204", w.Code, w.Body.String())
		}

		if w.Body.Len() != 0 {
			t.Errorf("body = %q, want none", w.Body.String())
		}

		if got := w.Header().Get("Cache-Control"); !strings.Contains(got, "no-store") {
			t.Errorf("Cache-Control = %q, want no-store", got)
		}

		if fx.links.holds(fx.id.ID, linkSubject) {
			t.Error("the identity is still linked")
		}

		if !fx.links.holds(fx.id.ID, otherSubject) {
			t.Error("the other identity was removed too")
		}

		calls := fx.changes.got()
		if len(calls) != 1 || calls[0] != (oidcChangeCall{accountID: fx.id.ID, change: OIDCUnlinked}) {
			t.Errorf("changed calls = %+v, want one unlinked for the account", calls)
		}

		assertNoLeak(t, "the log", fx.logs.String(), issuer, fixPassword)
	})

	t.Run("a wrong password refuses and spends the budget", func(t *testing.T) {
		t.Parallel()

		fx := newUnlinkFixture(t)
		fx.links.hold(issuer, linkSubject, fx.id.ID)

		w := fx.unlink(fx.links.handleOf(linkSubject), fixWrong)
		if w.Code != http.StatusForbidden || codeOf(t, w) != account.CodeInvalidCredentials {
			t.Fatalf("unlink = %d %s, want 403 %s", w.Code, w.Body.String(), account.CodeInvalidCredentials)
		}

		if !fx.links.holds(fx.id.ID, linkSubject) {
			t.Error("the identity was removed")
		}

		if n := len(fx.links.unlinkCalls()); n != 0 {
			t.Errorf("Unlink ran %d times after a wrong password", n)
		}

		if len(fx.changes.got()) != 0 {
			t.Error("the changed callback ran for a refused unlink")
		}

		assertNoLeak(t, "the answer", w.Body.String(), fixWrong, fixPassword)
	})

	t.Run("a spent budget answers 429 before the password is read", func(t *testing.T) {
		t.Parallel()

		fx := newUnlinkFixture(t)
		fx.links.hold(issuer, linkSubject, fx.id.ID)
		drain(fx.h.limiter, account.WrongPasswordKey(fx.id.ID))

		w := fx.unlink(fx.links.handleOf(linkSubject), fixPassword)
		if w.Code != http.StatusTooManyRequests || codeOf(t, w) != api.CodeTooManyRequests {
			t.Errorf("unlink = %d %s, want 429 %s", w.Code, w.Body.String(), api.CodeTooManyRequests)
		}

		if !fx.links.holds(fx.id.ID, linkSubject) {
			t.Error("the identity was removed over budget")
		}
	})

	t.Run("an account without a password gets the answer of a wrong password", func(t *testing.T) {
		t.Parallel()

		fx := newUnlinkFixture(t)
		fx.who.id = fx.bare
		fx.links.hold(issuer, linkSubject, fx.bare.ID)
		fx.links.hold(issuer, otherSubject, fx.bare.ID)

		handle := fx.links.handleOf(linkSubject)

		var first *httptest.ResponseRecorder

		for _, password := range []string{"", fixPassword, fixWrong} {
			w := fx.unlink(handle, password)
			if w.Code != http.StatusForbidden || codeOf(t, w) != account.CodeInvalidCredentials {
				t.Fatalf("unlink with %q = %d %s, want 403 %s", password, w.Code, w.Body.String(), account.CodeInvalidCredentials)
			}

			if first == nil {
				first = w
			} else if w.Body.String() != first.Body.String() {
				t.Errorf("the answer differs by password: %q and %q", first.Body.String(), w.Body.String())
			}
		}

		if !fx.links.holds(fx.bare.ID, linkSubject) {
			t.Error("a passwordless account unlinked an identity")
		}

		if n := len(fx.links.unlinkCalls()); n != 0 {
			t.Errorf("Unlink ran %d times for a passwordless account", n)
		}
	})

	t.Run("a bearer client is refused before anything else", func(t *testing.T) {
		t.Parallel()

		for _, authz := range []string{"Bearer fake-device-token", "Bearer "} {
			fx := newUnlinkFixture(t)
			fx.links.hold(issuer, linkSubject, fx.id.ID)

			w := fx.unlink(fx.links.handleOf(linkSubject), fixPassword,
				func(r *http.Request) { r.Header.Set("Authorization", authz) })
			if w.Code != http.StatusForbidden || codeOf(t, w) != api.CodePermissionDenied {
				t.Errorf("unlink with %q = %d %s, want 403 %s", authz, w.Code, w.Body.String(), api.CodePermissionDenied)
			}

			if !fx.links.holds(fx.id.ID, linkSubject) {
				t.Errorf("a bearer client unlinked with %q", authz)
			}
		}
	})

	t.Run("a cross site request is refused", func(t *testing.T) {
		t.Parallel()

		fx := newUnlinkFixture(t)
		fx.links.hold(issuer, linkSubject, fx.id.ID)

		w := fx.unlink(fx.links.handleOf(linkSubject), fixPassword,
			func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "cross-site") })
		if w.Code != http.StatusForbidden || codeOf(t, w) != api.CodePermissionDenied {
			t.Errorf("unlink = %d %s, want 403 %s", w.Code, w.Body.String(), api.CodePermissionDenied)
		}

		if !fx.links.holds(fx.id.ID, linkSubject) {
			t.Error("a cross site request unlinked")
		}
	})

	t.Run("a foreign origin is refused", func(t *testing.T) {
		t.Parallel()

		fx := newUnlinkFixture(t)
		fx.links.hold(issuer, linkSubject, fx.id.ID)

		w := fx.unlink(fx.links.handleOf(linkSubject), fixPassword,
			func(r *http.Request) { r.Header.Set("Origin", "https://evil.example.test") })
		if w.Code != http.StatusForbidden {
			t.Errorf("unlink = %d %s, want 403", w.Code, w.Body.String())
		}

		if !fx.links.holds(fx.id.ID, linkSubject) {
			t.Error("a foreign origin unlinked")
		}
	})

	t.Run("a wrong method is refused", func(t *testing.T) {
		t.Parallel()

		fx := newUnlinkFixture(t)

		for _, method := range []string{http.MethodGet, http.MethodDelete, http.MethodPut} {
			w := httptest.NewRecorder()
			fx.h.OIDCUnlink().ServeHTTP(w, httptest.NewRequestWithContext(t.Context(), method, "/oidc/unlink", nil))

			if w.Code != http.StatusMethodNotAllowed {
				t.Errorf("%s = %d, want 405", method, w.Code)
			}
		}
	})

	t.Run("a wrong content type is refused", func(t *testing.T) {
		t.Parallel()

		fx := newUnlinkFixture(t)

		w := post(fx.h.OIDCUnlink(), `{"id":"link-1","current_password":"x"}`,
			func(r *http.Request) { r.Header.Set("Content-Type", "text/plain") })
		if w.Code != http.StatusUnsupportedMediaType && w.Code != http.StatusBadRequest {
			t.Errorf("unlink = %d %s, want 4xx", w.Code, w.Body.String())
		}

		if n := len(fx.links.unlinkCalls()); n != 0 {
			t.Errorf("Unlink ran %d times", n)
		}
	})

	t.Run("no session answers 401 and a failing session store 503", func(t *testing.T) {
		t.Parallel()

		for _, tc := range []struct {
			name string
			who  session
			want int
		}{
			{"no session", session{}, http.StatusUnauthorized},
			{"store down", session{err: errFake}, http.StatusServiceUnavailable},
		} {
			fx := newUnlinkFixture(t)
			fx.links.hold(issuer, linkSubject, fx.id.ID)
			handle := fx.links.handleOf(linkSubject)
			*fx.who = tc.who

			w := fx.unlink(handle, fixPassword)
			if w.Code != tc.want {
				t.Errorf("%s: unlink = %d %s, want %d", tc.name, w.Code, w.Body.String(), tc.want)
			}

			if n := len(fx.links.unlinkCalls()); n != 0 {
				t.Errorf("%s: Unlink ran %d times", tc.name, n)
			}
		}
	})

	t.Run("a missing or oversized id is a 400", func(t *testing.T) {
		t.Parallel()

		for _, handle := range []string{"", strings.Repeat("h", maxIdentityID+1)} {
			fx := newUnlinkFixture(t)

			w := fx.unlink(handle, fixPassword)
			if w.Code != http.StatusBadRequest {
				t.Errorf("unlink with a %d byte id = %d %s, want 400", len(handle), w.Code, w.Body.String())
			}

			if n := len(fx.links.unlinkCalls()); n != 0 {
				t.Errorf("Unlink ran %d times", n)
			}
		}
	})

	t.Run("an unknown handle and a foreign handle answer alike", func(t *testing.T) {
		t.Parallel()

		fx := newUnlinkFixture(t)
		fx.links.hold(issuer, linkSubject, fx.id.ID)
		fx.links.hold(issuer, otherSubject, "another-account")

		foreign := fx.links.handleOf(otherSubject)

		unknown := fx.unlink("no-such-handle", fixPassword)
		other := fx.unlink(foreign, fixPassword)

		for name, w := range map[string]*httptest.ResponseRecorder{"unknown": unknown, "foreign": other} {
			if w.Code != http.StatusNotFound {
				t.Errorf("%s handle = %d %s, want 404", name, w.Code, w.Body.String())
			}
		}

		if unknown.Body.String() != other.Body.String() {
			t.Errorf("the answers differ: %q and %q", unknown.Body.String(), other.Body.String())
		}

		if !fx.links.holds("another-account", otherSubject) {
			t.Error("the identity of another account was removed")
		}

		if len(fx.changes.got()) != 0 {
			t.Error("the changed callback ran for a refused unlink")
		}
	})

	t.Run("the last method is a 409", func(t *testing.T) {
		t.Parallel()

		// The page never reaches this with its own password rule, so the
		// adapter answers it directly.
		fx := newUnlinkFixture(t)
		fx.links.unlinkErr = ErrLastMethod

		w := fx.unlink("link-1", fixPassword)
		if w.Code != http.StatusConflict || codeOf(t, w) != CodeLastSignInMethod {
			t.Errorf("unlink = %d %s, want 409 %s", w.Code, w.Body.String(), CodeLastSignInMethod)
		}

		if len(fx.changes.got()) != 0 {
			t.Error("the changed callback ran for a refused unlink")
		}
	})

	t.Run("an adapter failure is an opaque 500", func(t *testing.T) {
		t.Parallel()

		fx := newUnlinkFixture(t)
		fx.links.unlinkErr = errors.New("marker-cause-text " + linkSubject)

		reqLogs := &syncBuffer{}

		w := fx.unlink("link-1", fixPassword, withRequestLog(reqLogs))
		if w.Code != http.StatusInternalServerError || codeOf(t, w) != api.CodeInternal {
			t.Errorf("unlink = %d %s, want 500 %s", w.Code, w.Body.String(), api.CodeInternal)
		}

		assertNoLeak(t, "the answer", w.Body.String())
		assertLoggedByType(t, reqLogs)

		if len(fx.changes.got()) != 0 {
			t.Error("the changed callback ran for a failed unlink")
		}
	})

	t.Run("a site without the interface answers 404", func(t *testing.T) {
		t.Parallel()

		fx := newUnlinkFixture(t, func(c *Config) { c.OIDC.Identities = nil })

		w := fx.unlink("link-1", fixPassword)
		if w.Code != http.StatusNotFound {
			t.Errorf("unlink = %d %s, want 404", w.Code, w.Body.String())
		}

		off := newUnlinkFixture(t, func(c *Config) { c.OIDC = nil })

		w = off.unlink("link-1", fixPassword)
		if w.Code != http.StatusNotFound {
			t.Errorf("unlink without OIDC = %d %s, want 404", w.Code, w.Body.String())
		}
	})

	t.Run("a failing or panicking callback does not undo the unlink", func(t *testing.T) {
		t.Parallel()

		for _, tc := range []struct {
			name  string
			set   func(*oidcChangeLog)
			wants string
		}{
			{"error", func(c *oidcChangeLog) { c.err = errors.New("marker-cause-text") }, "errorString"},
			{"panic", func(c *oidcChangeLog) { c.panicWith = "marker-cause-text" }, "panic"},
		} {
			fx := newUnlinkFixture(t)
			tc.set(fx.changes)
			fx.links.hold(issuer, linkSubject, fx.id.ID)
			fx.links.hold(issuer, otherSubject, fx.id.ID)

			w := fx.unlink(fx.links.handleOf(linkSubject), fixPassword)
			if w.Code != http.StatusNoContent {
				t.Fatalf("%s: unlink = %d %s, want 204", tc.name, w.Code, w.Body.String())
			}

			if fx.links.holds(fx.id.ID, linkSubject) {
				t.Errorf("%s: the identity is still linked", tc.name)
			}

			logged := fx.logs.String()
			if !strings.Contains(logged, "changed callback failed") {
				t.Errorf("%s: the failure was not logged: %q", tc.name, logged)
			}

			assertNoLeak(t, "the log", logged, issuer, fixPassword)
		}
	})

	t.Run("a callback runs after the change and with the account id only", func(t *testing.T) {
		t.Parallel()

		fx := newUnlinkFixture(t)
		fx.links.hold(issuer, linkSubject, fx.id.ID)
		fx.links.hold(issuer, otherSubject, fx.id.ID)

		var heldAtCall bool

		fx.h.link.changed = func(_ context.Context, accountID string, change OIDCChange) error {
			heldAtCall = fx.links.holds(accountID, linkSubject)

			return nil
		}

		if w := fx.unlink(fx.links.handleOf(linkSubject), fixPassword); w.Code != http.StatusNoContent {
			t.Fatalf("unlink = %d, want 204", w.Code)
		}

		if heldAtCall {
			t.Error("the callback ran before the identity was removed")
		}
	})
}

// A link finish reports the link with the account of the session.
func TestOIDCLinkFinishReports(t *testing.T) {
	t.Parallel()

	changes := &oidcChangeLog{}
	f := newLinkFixture(t, func(c *Config) { c.OIDC.Changed = changes.changed })

	cookie, login := f.begin()

	if w := f.finish(cookie, login, linkSubject); w.Code != http.StatusSeeOther {
		t.Fatalf("finish = %d %s, want 303", w.Code, w.Body.String())
	}

	calls := changes.got()
	if len(calls) != 1 || calls[0] != (oidcChangeCall{accountID: accountA, change: OIDCLinked}) {
		t.Errorf("changed calls = %+v, want one linked for %s", calls, accountA)
	}
}

// A failed link reports nothing.
func TestOIDCLinkFinishRefusedReportsNothing(t *testing.T) {
	t.Parallel()

	changes := &oidcChangeLog{}
	f := newLinkFixture(t, func(c *Config) { c.OIDC.Changed = changes.changed })
	f.links.hold(idpIssuer, linkSubject, accountB)

	cookie, login := f.begin()
	f.finish(cookie, login, linkSubject)

	if n := len(changes.got()); n != 0 {
		t.Errorf("changed ran %d times for a refused link", n)
	}
}

// The atomic step of the adapter contract: two unlinks of the last two methods
// of a passwordless account never both succeed. The memory adapter does the
// check and the removal under one lock, and the race detector watches it.
func TestMemLinksUnlinkIsAtomic(t *testing.T) {
	t.Parallel()

	const issuer = unlinkIssuer

	for round := range 50 {
		links := newMemLinks()
		links.passwordless["bare"] = true
		links.hold(issuer, linkSubject, "bare")
		links.hold(issuer, otherSubject, "bare")

		handles := []string{links.handleOf(linkSubject), links.handleOf(otherSubject)}
		results := make([]error, len(handles))

		var wg sync.WaitGroup

		start := make(chan struct{})

		for i, handle := range handles {
			wg.Add(1)

			go func() {
				defer wg.Done()

				<-start

				results[i] = links.Unlink(t.Context(), "bare", handle)
			}()
		}

		close(start)
		wg.Wait()

		var ok, last int

		for _, err := range results {
			switch {
			case err == nil:
				ok++
			case errors.Is(err, ErrLastMethod):
				last++
			default:
				t.Fatalf("round %d: unexpected error %v", round, err)
			}
		}

		if ok != 1 || last != 1 {
			t.Fatalf("round %d: %d unlinks stood and %d were refused, want 1 and 1", round, ok, last)
		}

		list, err := links.Identities(t.Context(), "bare")
		if err != nil || len(list) != 1 {
			t.Fatalf("round %d: the account holds %d identities (%v), want 1", round, len(list), err)
		}
	}
}
