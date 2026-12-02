// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// mcpDo sends one request to the MCP route of a through the whole handler
// chain. remote is the TCP peer.
func mcpDo(t *testing.T, a *app, method, remote, body string, mod func(*http.Request)) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequestWithContext(t.Context(), method, mcpPath, strings.NewReader(body))
	r.RemoteAddr = remote
	if mod != nil {
		mod(r)
	}
	w := httptest.NewRecorder()
	a.handler().ServeHTTP(w, r)
	return w
}

func mcpErrorCode(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	var got struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatalf("body %q is not the error shape: %v", w.Body.String(), err)
	}
	return got.Error.Code
}

func TestMCP_Anonymous(t *testing.T) {
	t.Parallel()

	const peer = "192.0.2.10:4000"
	ping := `{"jsonrpc":"2.0","id":7,"method":"ping"}`

	for _, tc := range []struct {
		name     string
		method   string
		body     string
		mod      func(*http.Request)
		want     int
		wantCode string
	}{
		{name: "a ping", method: http.MethodPost, body: ping, want: http.StatusOK},
		{name: "an unknown method", method: http.MethodPost, body: `{"jsonrpc":"2.0","id":1,"method":"x"}`, want: http.StatusOK},
		{
			// ALLOWED_ORIGINS lists this origin for the rest of the example. The MCP
			// guard takes no origins, because no CORS is wired for the endpoint.
			name: "an origin the site lists elsewhere", method: http.MethodPost, body: ping, want: http.StatusForbidden,
			wantCode: "permission_denied", mod: func(r *http.Request) { r.Header.Set("Origin", "https://app.example.test") },
		},
		{
			name: "an unlisted origin", method: http.MethodPost, body: ping, want: http.StatusForbidden,
			wantCode: "permission_denied", mod: func(r *http.Request) { r.Header.Set("Origin", "https://evil.example.org") },
		},
		{name: "a stream request", method: http.MethodGet, want: http.StatusMethodNotAllowed, wantCode: "method_not_allowed"},
		{
			name: "a batch", method: http.MethodPost, body: `[` + ping + `]`, want: http.StatusBadRequest,
			wantCode: "invalid_argument",
		},
		{
			name: "a body over the cap", method: http.MethodPost, body: `{"p":"` + strings.Repeat("x", mcpMaxBody) + `"}`,
			want: http.StatusRequestEntityTooLarge, wantCode: "request_too_large",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			a, _ := newTestApp(t, 1000)
			w := mcpDo(t, a, tc.method, peer, tc.body, tc.mod)

			if w.Code != tc.want {
				t.Fatalf("status = %d, want %d (body %q)", w.Code, tc.want, w.Body.String())
			}
			if tc.wantCode != "" {
				if got := mcpErrorCode(t, w); got != tc.wantCode {
					t.Errorf("code = %q, want %q", got, tc.wantCode)
				}
			}
		})
	}

	t.Run("the stub echoes the id", func(t *testing.T) {
		t.Parallel()
		a, _ := newTestApp(t, 1000)
		w := mcpDo(t, a, http.MethodPost, peer, ping, nil)

		var got struct {
			ID     int             `json:"id"`
			Result json.RawMessage `json:"result"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
			t.Fatalf("body %q: %v", w.Body.String(), err)
		}
		if got.ID != 7 || got.Result == nil {
			t.Errorf("answer = %q, want id 7 and a result", w.Body.String())
		}
	})
}

func TestMCP_Budgets(t *testing.T) {
	t.Parallel()

	ping := `{"jsonrpc":"2.0","id":1,"method":"ping"}`

	t.Run("an empty client budget gives 429 with Retry-After", func(t *testing.T) {
		t.Parallel()
		a, _ := newTestAppEnv(t, 1000, map[string]string{"MCP_CLIENT_BURST": "2"})
		for i := range 2 {
			if w := mcpDo(t, a, http.MethodPost, "192.0.2.10:1", ping, nil); w.Code != http.StatusOK {
				t.Fatalf("call %d: status = %d, want 200", i+1, w.Code)
			}
		}
		w := mcpDo(t, a, http.MethodPost, "192.0.2.10:1", ping, nil)
		if w.Code != http.StatusTooManyRequests {
			t.Fatalf("status = %d, want 429", w.Code)
		}
		if w.Header().Get("Retry-After") == "" {
			t.Error("no Retry-After on the 429")
		}
		if w := mcpDo(t, a, http.MethodPost, "192.0.2.11:1", ping, nil); w.Code != http.StatusOK {
			t.Errorf("another client: status = %d, want 200", w.Code)
		}
	})

	t.Run("an empty global budget gives 429 for another client", func(t *testing.T) {
		t.Parallel()
		a, _ := newTestAppEnv(t, 1000, map[string]string{"MCP_GLOBAL_BURST": "1"})
		if w := mcpDo(t, a, http.MethodPost, "192.0.2.10:1", ping, nil); w.Code != http.StatusOK {
			t.Fatalf("first call: status = %d, want 200", w.Code)
		}
		if w := mcpDo(t, a, http.MethodPost, "192.0.2.11:1", ping, nil); w.Code != http.StatusTooManyRequests {
			t.Fatalf("second client: status = %d, want 429", w.Code)
		}
	})
}

func TestMCP_ProxySetting(t *testing.T) {
	t.Parallel()

	ping := `{"jsonrpc":"2.0","id":1,"method":"ping"}`

	t.Run("a trusted proxy lends the forwarded client as the key", func(t *testing.T) {
		t.Parallel()
		a, _ := newTestAppEnv(t, 1000, map[string]string{
			"TRUSTED_PROXIES": "10.0.0.0/8", "MCP_DIRECT": "", "MCP_CLIENT_BURST": "1",
		})
		forwarded := func(client string) func(*http.Request) {
			return func(r *http.Request) { r.Header.Set("X-Forwarded-For", client) }
		}
		if w := mcpDo(t, a, http.MethodPost, "10.0.0.1:1", ping, forwarded("198.51.100.1")); w.Code != http.StatusOK {
			t.Fatalf("first client: status = %d, want 200", w.Code)
		}
		if w := mcpDo(t, a, http.MethodPost, "10.0.0.1:1", ping, forwarded("198.51.100.1")); w.Code != http.StatusTooManyRequests {
			t.Fatalf("same client: status = %d, want 429", w.Code)
		}
		if w := mcpDo(t, a, http.MethodPost, "10.0.0.1:1", ping, forwarded("198.51.100.2")); w.Code != http.StatusOK {
			t.Fatalf("other client: status = %d, want 200", w.Code)
		}
	})

	t.Run("with no proxy the peer is the key and the header is ignored", func(t *testing.T) {
		t.Parallel()
		a, _ := newTestAppEnv(t, 1000, map[string]string{"MCP_CLIENT_BURST": "1"})
		forwarded := func(client string) func(*http.Request) {
			return func(r *http.Request) { r.Header.Set("X-Forwarded-For", client) }
		}
		if w := mcpDo(t, a, http.MethodPost, "192.0.2.10:1", ping, forwarded("198.51.100.1")); w.Code != http.StatusOK {
			t.Fatalf("first call: status = %d, want 200", w.Code)
		}
		if w := mcpDo(t, a, http.MethodPost, "192.0.2.10:1", ping, forwarded("198.51.100.2")); w.Code != http.StatusTooManyRequests {
			t.Fatalf("forged client: status = %d, want 429, the peer is the key", w.Code)
		}
	})

	t.Run("a proxy list that covers every address stops the start", func(t *testing.T) {
		t.Parallel()
		env := testEnv(t, 1000)
		env["TRUSTED_PROXIES"] = "0.0.0.0/0"
		env["MCP_DIRECT"] = ""
		cfg, err := loadConfig(func(key string) string { return env[key] })
		if err != nil {
			t.Fatalf("loadConfig: %v", err)
		}
		if _, err := newApp(cfg, nil); err == nil {
			t.Fatal("newApp accepted a trusted proxy list that covers every address")
		}
	})
}

// The example never picks the proxy setting for itself: either the proxies are
// listed or MCP_DIRECT says there is none.
func TestLoadConfig_MCPProxyChoice(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name string
		env  map[string]string
		ok   bool
	}{
		{name: "direct only", env: map[string]string{"MCP_DIRECT": "true"}, ok: true},
		{name: "proxies only", env: map[string]string{"MCP_DIRECT": "", "TRUSTED_PROXIES": "10.0.0.0/8"}, ok: true},
		{name: "neither", env: map[string]string{"MCP_DIRECT": ""}},
		{name: "direct switched off and no proxies", env: map[string]string{"MCP_DIRECT": "false"}},
		{name: "both", env: map[string]string{"MCP_DIRECT": "true", "TRUSTED_PROXIES": "10.0.0.0/8"}},
		{name: "not a bool", env: map[string]string{"MCP_DIRECT": "maybe"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			env := testEnv(t, 1000)
			for k, v := range tc.env {
				env[k] = v
			}
			_, err := loadConfig(func(key string) string { return env[key] })
			if (err == nil) != tc.ok {
				t.Fatalf("loadConfig error = %v, want ok = %v", err, tc.ok)
			}
			if err != nil && !strings.Contains(err.Error(), "MCP_DIRECT") {
				t.Errorf("error does not name MCP_DIRECT: %v", err)
			}
		})
	}
}

func TestLoadConfig_MCPBudgets(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name string
		env  map[string]string
		ok   bool
	}{
		{name: "the defaults", ok: true},
		{name: "set", env: map[string]string{"MCP_CLIENT_BURST": "5", "MCP_GLOBAL_BURST": "50"}, ok: true},
		{name: "a zero client budget", env: map[string]string{"MCP_CLIENT_BURST": "0"}},
		{name: "a zero global budget", env: map[string]string{"MCP_GLOBAL_BURST": "0"}},
		{name: "not a number", env: map[string]string{"MCP_CLIENT_BURST": "many"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			env := testEnv(t, 1000)
			for k, v := range tc.env {
				env[k] = v
			}
			_, err := loadConfig(func(key string) string { return env[key] })
			if (err == nil) != tc.ok {
				t.Fatalf("loadConfig error = %v, want ok = %v", err, tc.ok)
			}
		})
	}
}
