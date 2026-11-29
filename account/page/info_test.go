// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package page

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ostendorf-cloud/govue/account"
	"github.com/ostendorf-cloud/govue/api"
)

// answer is the body of Info as a client reads it. A pointer or a map would
// hide a missing key, so each key is checked on its own below.
type answer struct {
	Login       string `json:"login"`
	Password    bool   `json:"password"`
	HasPassword bool   `json:"has_password"`
	Email       bool   `json:"email"`
	Delete      bool   `json:"delete"`
	OIDC        struct {
		Enabled bool `json:"enabled"`
		Linked  bool `json:"linked"`
	} `json:"oidc"`
}

func readAnswer(t *testing.T, w *httptest.ResponseRecorder) answer {
	t.Helper()

	var got answer
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatalf("body %q is no JSON answer: %v", w.Body.String(), err)
	}

	return got
}

// seedAccount stores an account and returns the identity of its session. A
// non empty hash is a password. The hash is never derived from: HasPassword
// only asks whether one is there.
func seedAccount(t *testing.T, store *failingStore, hash string) account.Identity {
	t.Helper()

	rec, err := store.Create(t.Context(), account.Record{Login: fixLogin, PasswordHash: hash})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	return account.Identity{ID: rec.ID, Login: rec.Login}
}

// Every combination of the four controls builds, and Info reports exactly the
// controls that are on.
func TestInfoReportsWhatIsOn(t *testing.T) {
	t.Parallel()

	controls := []struct {
		name  string
		setup func(*testing.T) func(*Config)
		read  func(answer) bool
	}{
		{"password", withPassword, func(a answer) bool { return a.Password }},
		{"email", withMailChange, func(a answer) bool { return a.Email }},
		{"delete", withDeletion, func(a answer) bool { return a.Delete }},
		{"oidc", withOIDC, func(a answer) bool { return a.OIDC.Enabled }},
	}

	for mask := range 1 << len(controls) {
		var on []string
		for i, c := range controls {
			if mask&(1<<i) != 0 {
				on = append(on, c.name)
			}
		}

		name := "no control"
		if len(on) > 0 {
			name = strings.Join(on, "+")
		}

		t.Run(name, func(t *testing.T) {
			t.Parallel()

			svc, store := newAccounts(t)
			id := seedAccount(t, store, "fake-hash")
			cfg := Config{Accounts: svc, Store: fakeStore{}, CurrentIdentity: session{id: id, ok: true}.current}
			for i, c := range controls {
				if mask&(1<<i) != 0 {
					c.setup(t)(&cfg)
				}
			}

			h, err := New(cfg)
			if err != nil {
				t.Fatalf("New: %v", err)
			}

			w := get(h.Info())
			if w.Code != http.StatusOK {
				t.Fatalf("Info = %d %s, want 200", w.Code, w.Body.String())
			}

			got := readAnswer(t, w)
			for i, c := range controls {
				if want := mask&(1<<i) != 0; c.read(got) != want {
					t.Errorf("%s = %v, want %v", c.name, c.read(got), want)
				}
			}
			if got.OIDC.Linked {
				t.Error("oidc.linked is true, the fake links hold no identity")
			}
		})
	}
}

func TestInfoAnswer(t *testing.T) {
	t.Parallel()

	t.Run("holds every key a client reads", func(t *testing.T) {
		t.Parallel()

		svc, store := newAccounts(t)
		id := seedAccount(t, store, "fake-hash")
		cfg := Config{Accounts: svc, Store: fakeStore{}, CurrentIdentity: session{id: id, ok: true}.current}
		withOIDC(t)(&cfg)

		h, err := New(cfg)
		if err != nil {
			t.Fatalf("New: %v", err)
		}

		w := get(h.Info())

		var keys map[string]json.RawMessage
		if err := json.Unmarshal(w.Body.Bytes(), &keys); err != nil {
			t.Fatalf("body %q: %v", w.Body.String(), err)
		}
		for _, key := range []string{"login", "password", "has_password", "email", "delete", "oidc"} {
			if _, ok := keys[key]; !ok {
				t.Errorf("answer %s has no key %q", w.Body.String(), key)
			}
		}
		if len(keys) != 6 {
			t.Errorf("answer has %d keys, want 6: %s", len(keys), w.Body.String())
		}

		var oidcKeys map[string]json.RawMessage
		if err := json.Unmarshal(keys["oidc"], &oidcKeys); err != nil {
			t.Fatalf("oidc %s: %v", keys["oidc"], err)
		}
		for _, key := range []string{"enabled", "linked"} {
			if _, ok := oidcKeys[key]; !ok {
				t.Errorf("oidc %s has no key %q", keys["oidc"], key)
			}
		}

		if got := w.Header().Get("Content-Type"); !strings.HasPrefix(got, "application/json") {
			t.Errorf("Content-Type = %q, want application/json", got)
		}
		if got := w.Header().Get("Cache-Control"); got != "no-store" {
			t.Errorf("Cache-Control = %q, want no-store", got)
		}
		if got := readAnswer(t, w).Login; got != fixLogin {
			t.Errorf("login = %q, want %q", got, fixLogin)
		}
	})

	t.Run("has_password follows the stored hash", func(t *testing.T) {
		t.Parallel()

		tests := []struct {
			name string
			hash string
			want bool
		}{
			{"account with a password hash", "fake-hash", true},
			{"account without a password hash", "", false},
		}

		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()

				svc, store := newAccounts(t)
				id := seedAccount(t, store, tt.hash)
				cfg := Config{Accounts: svc, Store: fakeStore{}, CurrentIdentity: session{id: id, ok: true}.current}
				withPassword(t)(&cfg)

				h, err := New(cfg)
				if err != nil {
					t.Fatalf("New: %v", err)
				}

				w := get(h.Info())
				if w.Code != http.StatusOK {
					t.Fatalf("Info = %d %s, want 200", w.Code, w.Body.String())
				}

				got := readAnswer(t, w)
				if got.HasPassword != tt.want {
					t.Errorf("has_password = %v, want %v", got.HasPassword, tt.want)
				}
				// The form is on in both cases: has_password is what hides its
				// controls for an account that cannot use them.
				if !got.Password {
					t.Error("password = false, want true")
				}
			})
		}
	})

	t.Run("has_password is false for an identity that is not the account", func(t *testing.T) {
		t.Parallel()

		svc, store := newAccounts(t)
		id := seedAccount(t, store, "fake-hash")
		id.ID = "another-account"

		cfg := Config{Accounts: svc, Store: fakeStore{}, CurrentIdentity: session{id: id, ok: true}.current}
		h, err := New(cfg)
		if err != nil {
			t.Fatalf("New: %v", err)
		}

		if got := readAnswer(t, get(h.Info())); got.HasPassword {
			t.Error("has_password = true for an identity of another account")
		}
	})

	t.Run("oidc.linked follows the link store", func(t *testing.T) {
		t.Parallel()

		for _, linked := range []bool{true, false} {
			svc, store := newAccounts(t)
			id := seedAccount(t, store, "fake-hash")
			cfg := Config{Accounts: svc, Store: fakeStore{}, CurrentIdentity: session{id: id, ok: true}.current}
			withOIDC(t)(&cfg)
			cfg.OIDC.Links = fakeLinks{linked: linked}

			h, err := New(cfg)
			if err != nil {
				t.Fatalf("New: %v", err)
			}

			got := readAnswer(t, get(h.Info()))
			if !got.OIDC.Enabled || got.OIDC.Linked != linked {
				t.Errorf("oidc = %+v, want enabled and linked %v", got.OIDC, linked)
			}
		}
	})

	t.Run("oidc reports neither flag while the link is off", func(t *testing.T) {
		t.Parallel()

		svc, store := newAccounts(t)
		id := seedAccount(t, store, "fake-hash")
		cfg := Config{Accounts: svc, Store: fakeStore{}, CurrentIdentity: session{id: id, ok: true}.current}

		h, err := New(cfg)
		if err != nil {
			t.Fatalf("New: %v", err)
		}

		if got := readAnswer(t, get(h.Info())).OIDC; got.Enabled || got.Linked {
			t.Errorf("oidc = %+v, want neither", got)
		}
	})
}

func TestInfoRefuses(t *testing.T) {
	t.Parallel()

	t.Run("a method other than GET", func(t *testing.T) {
		t.Parallel()

		for _, method := range []string{
			http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete, http.MethodHead, http.MethodOptions,
		} {
			svc, store := newAccounts(t)
			id := seedAccount(t, store, "fake-hash")
			h, err := New(Config{Accounts: svc, Store: fakeStore{}, CurrentIdentity: session{id: id, ok: true}.current})
			if err != nil {
				t.Fatalf("New: %v", err)
			}

			w := serve(h.Info(), method)
			if w.Code != http.StatusMethodNotAllowed {
				t.Errorf("%s = %d, want 405", method, w.Code)
			}
			if got := w.Header().Get("Allow"); got != http.MethodGet {
				t.Errorf("%s: Allow = %q, want GET", method, got)
			}
			if strings.Contains(w.Body.String(), fixLogin) {
				t.Errorf("%s: the refusal names the login", method)
			}
		}
	})

	t.Run("a request without a session", func(t *testing.T) {
		t.Parallel()

		svc, _ := newAccounts(t)
		h, err := New(Config{Accounts: svc, Store: fakeStore{}, CurrentIdentity: session{}.current})
		if err != nil {
			t.Fatalf("New: %v", err)
		}

		w := get(h.Info())
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("Info = %d %s, want 401", w.Code, w.Body.String())
		}
		var body struct {
			Error struct {
				Code string `json:"code"`
			} `json:"error"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || body.Error.Code != api.CodeUnauthenticated {
			t.Errorf("body %q, err %v, want code %q", w.Body.String(), err, api.CodeUnauthenticated)
		}
	})

	t.Run("a session store that fails", func(t *testing.T) {
		t.Parallel()

		svc, _ := newAccounts(t)
		h, err := New(Config{Accounts: svc, Store: fakeStore{}, CurrentIdentity: session{err: errFake}.current})
		if err != nil {
			t.Fatalf("New: %v", err)
		}

		w := get(h.Info())
		if w.Code != http.StatusServiceUnavailable {
			t.Fatalf("Info = %d %s, want 503", w.Code, w.Body.String())
		}
		if strings.Contains(w.Body.String(), "marker-cause-text") {
			t.Errorf("the answer carries the cause: %s", w.Body.String())
		}
	})

	t.Run("a cross origin caller of another site", func(t *testing.T) {
		t.Parallel()

		// A GET is a safe method, so the origin check lets it through: the
		// answer is for the signed in account and nobody else reads it. The
		// test pins that Info stays reachable and does not refuse on Origin.
		svc, store := newAccounts(t)
		id := seedAccount(t, store, "fake-hash")
		h, err := New(Config{Accounts: svc, Store: fakeStore{}, CurrentIdentity: session{id: id, ok: true}.current})
		if err != nil {
			t.Fatalf("New: %v", err)
		}

		r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/info", nil)
		r.Header.Set("Origin", "https://app.example.test")
		w := httptest.NewRecorder()
		h.Info().ServeHTTP(w, r)

		if w.Code != http.StatusOK {
			t.Errorf("Info = %d, want 200", w.Code)
		}
	})
}

// A store failure is a 500 that carries no cause, for the password lookup and
// for the link lookup alike.
func TestInfoStoreFailure(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		setup func(t *testing.T, store *failingStore, c *Config)
	}{
		{"password lookup", func(_ *testing.T, store *failingStore, _ *Config) { store.failWith(errFake) }},
		{"link lookup", func(t *testing.T, _ *failingStore, c *Config) {
			withOIDC(t)(c)
			c.OIDC.Links = fakeLinks{err: errFake}
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			svc, store := newAccounts(t)
			id := seedAccount(t, store, "fake-hash")
			cfg := Config{Accounts: svc, Store: fakeStore{}, CurrentIdentity: session{id: id, ok: true}.current}
			tt.setup(t, store, &cfg)

			h, err := New(cfg)
			if err != nil {
				t.Fatalf("New: %v", err)
			}

			w := get(h.Info())
			if w.Code != http.StatusInternalServerError {
				t.Fatalf("Info = %d %s, want 500", w.Code, w.Body.String())
			}
			if strings.Contains(w.Body.String(), "marker-cause-text") {
				t.Errorf("the answer carries the cause: %s", w.Body.String())
			}
		})
	}
}
