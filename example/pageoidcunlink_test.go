// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/ostendorf-cloud/govue/account"
	"github.com/ostendorf-cloud/govue/account/accounttest"
	"github.com/ostendorf-cloud/govue/account/page"
	"github.com/ostendorf-cloud/govue/session"
)

const pageOIDCUnlink = accountPrefix + "/oidc/unlink"

// guardedLog is a log sink that is safe to read while a handler writes.
type guardedLog struct {
	mu  sync.Mutex
	buf strings.Builder
}

func (g *guardedLog) Write(p []byte) (int, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	return g.buf.Write(p)
}

func (g *guardedLog) String() string {
	g.mu.Lock()
	defer g.mu.Unlock()

	return g.buf.String()
}

// subjectOf returns the account id of the session behind the cookie.
func subjectOf(t *testing.T, a *app, cookie *http.Cookie) string {
	t.Helper()

	r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
	r.AddCookie(cookie)

	s, ok, err := a.sessions.Read(t.Context(), r)
	if err != nil || !ok {
		t.Fatalf("read session: %v, found %t", err, ok)
	}

	return s.Subject
}

// identityList is the identity part of the info answer.
type identityList struct {
	Unlink      bool `json:"unlink"`
	HasPassword bool `json:"-"`
	Identities  []struct {
		ID       string `json:"id"`
		Provider string `json:"provider"`
		Label    string `json:"label"`
	} `json:"identities"`
}

func readIdentityList(t *testing.T, a *app, cookie *http.Cookie) (identityList, string) {
	t.Helper()

	w := browserCall(t, a, http.MethodGet, pageInfo, "", cookie)
	if w.Code != http.StatusOK {
		t.Fatalf("info = %d %s, want 200", w.Code, w.Body.String())
	}

	var got struct {
		HasPassword bool         `json:"has_password"`
		OIDC        identityList `json:"oidc"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatalf("body %q: %v", w.Body.String(), err)
	}

	got.OIDC.HasPassword = got.HasPassword

	return got.OIDC, w.Body.String()
}

func unlinkCall(t *testing.T, a *app, cookie *http.Cookie, handle, password string) *httptest.ResponseRecorder {
	t.Helper()

	return a.serve(t, accountCall{
		method: http.MethodPost, path: pageOIDCUnlink, cookie: cookie, token: tokenOf(t, a, cookie),
		body: map[string]string{"id": handle, "current_password": password},
	})
}

// The list and the unlink over the real chain, for an account with a password.
func TestAccountPageOIDCUnlinkOverHTTP(t *testing.T) {
	t.Parallel()

	logs := &guardedLog{}
	a, clock := newLoggedAccountApp(t, true, 100, logs)

	cookie := enrol(t, a, clock, acctLogin, nil, "")
	if cookie == nil {
		t.Fatal("the account has no session")
	}

	id := subjectOf(t, a, cookie)

	const (
		subjectOne = "subject-secret-one"
		subjectTwo = "subject-secret-two"
	)

	for _, subject := range []string{subjectOne, subjectTwo} {
		if linked, err := a.pageLinks.Link(t.Context(), id, linkIssuer, subject); err != nil || !linked {
			t.Fatalf("Link = %t, %v, want true", linked, err)
		}
	}

	list, raw := readIdentityList(t, a, cookie)
	if !list.Unlink || len(list.Identities) != 2 {
		t.Fatalf("info = unlink %t and %d identities, want true and 2", list.Unlink, len(list.Identities))
	}

	for _, secret := range []string{subjectOne, subjectTwo, linkIssuer} {
		if strings.Contains(raw, secret) {
			t.Errorf("the info answer holds %q, it must show the handle and the label only", secret)
		}
	}

	handle := list.Identities[0].ID

	t.Run("a wrong password removes nothing", func(t *testing.T) {
		if w := unlinkCall(t, a, cookie, handle, "not the password"); w.Code != http.StatusForbidden {
			t.Errorf("unlink = %d %s, want 403", w.Code, w.Body.String())
		}

		if after, _ := readIdentityList(t, a, cookie); len(after.Identities) != 2 {
			t.Errorf("%d identities after a refusal, want 2", len(after.Identities))
		}
	})

	t.Run("no CSRF token", func(t *testing.T) {
		w := a.serve(t, accountCall{
			method: http.MethodPost, path: pageOIDCUnlink, cookie: cookie,
			body: map[string]string{"id": handle, "current_password": acctPassword},
		})
		if w.Code != http.StatusForbidden {
			t.Errorf("unlink without a CSRF token = %d, want 403", w.Code)
		}
	})

	t.Run("cross site", func(t *testing.T) {
		w := a.serve(t, accountCall{
			method: http.MethodPost, path: pageOIDCUnlink, cookie: cookie, token: tokenOf(t, a, cookie),
			site: "cross-site", body: map[string]string{"id": handle, "current_password": acctPassword},
		})
		if w.Code != http.StatusForbidden {
			t.Errorf("cross site unlink = %d, want 403", w.Code)
		}
	})

	t.Run("no session", func(t *testing.T) {
		w := a.serve(t, accountCall{
			method: http.MethodPost, path: pageOIDCUnlink,
			body: map[string]string{"id": handle, "current_password": acctPassword},
		})
		if w.Code != http.StatusUnauthorized {
			t.Errorf("unlink without a session = %d, want 401", w.Code)
		}
	})

	t.Run("a bearer client", func(t *testing.T) {
		w := a.serve(t, accountCall{
			method: http.MethodPost, path: pageOIDCUnlink, authorization: "Bearer fake-device-token-1",
			body: map[string]string{"id": handle, "current_password": acctPassword},
		})
		if w.Code != http.StatusUnauthorized && w.Code != http.StatusForbidden {
			t.Errorf("unlink by a bearer client = %d, want 401 or 403", w.Code)
		}
	})

	t.Run("an unknown handle", func(t *testing.T) {
		if w := unlinkCall(t, a, cookie, "no-such-handle", acctPassword); w.Code != http.StatusNotFound {
			t.Errorf("unlink of an unknown handle = %d, want 404", w.Code)
		}
	})

	t.Run("the removal", func(t *testing.T) {
		if w := unlinkCall(t, a, cookie, handle, acctPassword); w.Code != http.StatusNoContent {
			t.Fatalf("unlink = %d %s, want 204", w.Code, w.Body.String())
		}

		after, _ := readIdentityList(t, a, cookie)
		if len(after.Identities) != 1 || after.Identities[0].ID == handle {
			t.Errorf("identities after the unlink = %+v, want only the other one", after.Identities)
		}

		// The identity is free again: another account may link it.
		if _, err := a.pageLinks.AccountOf(t.Context(), linkIssuer, subjectOne); err != nil && !errors.Is(err, page.ErrNotFound) {
			t.Errorf("AccountOf: %v", err)
		}

		// An account with a password may remove its last link.
		if w := unlinkCall(t, a, cookie, after.Identities[0].ID, acctPassword); w.Code != http.StatusNoContent {
			t.Errorf("unlink of the last link of an account with a password = %d, want 204", w.Code)
		}
	})

	t.Run("the audit holds no identity", func(t *testing.T) {
		out := logs.String()
		if strings.Count(out, "sign in method changed") != 2 || !strings.Contains(out, id) {
			t.Errorf("log = %q, want two audit lines with the account id", out)
		}

		for _, secret := range []string{subjectOne, subjectTwo, linkIssuer, acctPassword, acctLogin} {
			if strings.Contains(out, secret) {
				t.Errorf("the log holds %q", secret)
			}
		}
	})
}

// registered creates an account through a provider, with no password, and
// returns it with a session cookie.
func registered(t *testing.T, a *app, login, subject string) (account.Record, *http.Cookie) {
	t.Helper()

	rec, err := a.pageLinks.Register(t.Context(), account.Record{Login: login}, linkIssuer, subject)
	if err != nil {
		t.Fatalf("Register: %v", err)
	}

	w := httptest.NewRecorder()
	if _, err := a.sessions.Start(t.Context(), w, session.Session{Subject: rec.ID, Username: rec.Login}); err != nil {
		t.Fatalf("start session: %v", err)
	}

	for _, c := range w.Result().Cookies() {
		if c.Name == a.sessions.CookieName() {
			return rec, c
		}
	}

	t.Fatal("no session cookie")

	return rec, nil
}

// An account that signed up through a provider has no password. The route
// answers 403 as for a wrong password, and the adapter refuses its last method
// even when the route is bypassed.
func TestAccountPageOIDCUnlinkPasswordless(t *testing.T) {
	t.Parallel()

	a, _ := newAccountApp(t, true, 100)

	rec, cookie := registered(t, a, "sso@example.test", "subject-sso")

	list, _ := readIdentityList(t, a, cookie)
	if len(list.Identities) != 1 || list.HasPassword {
		t.Fatalf("info = %d identities, has_password %t, want 1 and false", len(list.Identities), list.HasPassword)
	}

	for _, password := range []string{"", acctPassword} {
		if w := unlinkCall(t, a, cookie, list.Identities[0].ID, password); w.Code != http.StatusForbidden {
			t.Errorf("unlink with password %q = %d %s, want 403", password, w.Code, w.Body.String())
		}
	}

	if err := a.pageLinks.Unlink(t.Context(), rec.ID, list.Identities[0].ID); !errors.Is(err, page.ErrLastMethod) {
		t.Errorf("Unlink of the only method = %v, want ErrLastMethod", err)
	}

	if got, _ := a.pageLinks.Identities(t.Context(), rec.ID); len(got) != 1 {
		t.Errorf("%d links after the refusals, want 1", len(got))
	}
}

// The check of the last method and the removal run under one lock: of two
// unlinks of the last two links of an account without a password, exactly one
// stands. Run with -race.
func TestMemoryLinksUnlinkKeepsOneMethod(t *testing.T) {
	t.Parallel()

	logins := newRenamedLogins(accounttest.NewMemoryStore(accounttest.MemoryConfig{}))
	links := newMemoryLinks(logins)

	for round := range 50 {
		rec, err := links.Register(t.Context(), account.Record{Login: "race-" + strings.Repeat("x", round) + "@example.test"}, linkIssuer, "first-"+strings.Repeat("x", round))
		if err != nil {
			t.Fatalf("Register: %v", err)
		}

		if linked, err := links.Link(t.Context(), rec.ID, linkIssuer, "second-"+strings.Repeat("x", round)); err != nil || !linked {
			t.Fatalf("Link = %t, %v, want true", linked, err)
		}

		list, err := links.Identities(t.Context(), rec.ID)
		if err != nil || len(list) != 2 {
			t.Fatalf("Identities = %d, %v, want 2", len(list), err)
		}

		var (
			wg      sync.WaitGroup
			start   = make(chan struct{})
			stood   atomic.Int32
			refused atomic.Int32
		)

		for _, item := range list {
			wg.Add(1)

			go func() {
				defer wg.Done()

				<-start

				switch err := links.Unlink(t.Context(), rec.ID, item.ID); {
				case err == nil:
					stood.Add(1)
				case errors.Is(err, page.ErrLastMethod):
					refused.Add(1)
				default:
					t.Errorf("Unlink: %v", err)
				}
			}()
		}

		close(start)
		wg.Wait()

		left, _ := links.Identities(t.Context(), rec.ID)
		if stood.Load() != 1 || refused.Load() != 1 || len(left) != 1 {
			t.Fatalf("round %d: %d stood, %d refused, %d left, want 1, 1, 1", round, stood.Load(), refused.Load(), len(left))
		}
	}
}

// The handle of a link is not the subject, and another account's handle is
// unknown.
func TestMemoryLinksUnlinkHandles(t *testing.T) {
	t.Parallel()

	logins := newRenamedLogins(accounttest.NewMemoryStore(accounttest.MemoryConfig{}))
	links := newMemoryLinks(logins)

	one, err := links.Register(t.Context(), account.Record{Login: "one@example.test"}, linkIssuer, "subject-one")
	if err != nil {
		t.Fatalf("Register: %v", err)
	}

	two, err := links.Register(t.Context(), account.Record{Login: "two@example.test"}, linkIssuer, "subject-two")
	if err != nil {
		t.Fatalf("Register: %v", err)
	}

	mine, _ := links.Identities(t.Context(), one.ID)
	theirs, _ := links.Identities(t.Context(), two.ID)

	if len(mine) != 1 || len(theirs) != 1 || mine[0].ID == "" || mine[0].ID == theirs[0].ID {
		t.Fatalf("handles %+v and %+v, want one each and distinct", mine, theirs)
	}

	if strings.Contains(mine[0].ID, "subject") || mine[0].Issuer != linkIssuer {
		t.Errorf("identity %+v: the handle must not hold the subject and the issuer must be kept", mine[0])
	}

	if err := links.Unlink(t.Context(), one.ID, theirs[0].ID); !errors.Is(err, page.ErrNotFound) {
		t.Errorf("Unlink with the handle of another account = %v, want ErrNotFound", err)
	}

	if got, _ := links.Linked(t.Context(), two.ID); !got {
		t.Error("the other account lost its link")
	}
}
