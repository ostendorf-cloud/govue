// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ostendorf-cloud/govue/account"
	"github.com/ostendorf-cloud/govue/account/page"
	"github.com/ostendorf-cloud/govue/api"
	"github.com/ostendorf-cloud/govue/session"
	"github.com/ostendorf-cloud/govue/session/devicehttp"
)

const (
	pageDelete       = accountPrefix + "/delete"
	pageRevoke       = accountPrefix + "/delete/revoke"
	pageOtherAccount = "dora@example.com"
)

// requestDeletion posts a deletion request as the session of cookie.
func requestDeletion(t *testing.T, a *app, cookie *http.Cookie, password string) *httptest.ResponseRecorder {
	t.Helper()

	return a.serve(t, accountCall{
		method: http.MethodPost, path: pageDelete, cookie: cookie, token: tokenOf(t, a, cookie),
		body: map[string]string{"current_password": password},
	})
}

// signInWithCode logs in with the password and the code of the secret now.
func signInWithCode(t *testing.T, a *app, clock *testClock, secret string) *httptest.ResponseRecorder {
	t.Helper()

	clock.Add(time.Minute)

	return a.serve(t, accountCall{
		method: http.MethodPost, path: accountPrefix + "/login",
		body: creds(acctLogin, acctPassword, totpNow(t, secret, clock)),
	})
}

// The whole deletion over the real chain: the request behind the session and
// the CSRF token, no way in for the queued account, the revoke with neither
// session nor token, and the way back in.
func TestAccountPageDeletionOverHTTP(t *testing.T) {
	t.Parallel()
	a, clock := newAccountApp(t, true, 100)

	w := a.serve(t, accountCall{
		method: http.MethodPost, path: accountPrefix + "/signup",
		body: map[string]string{"login": acctLogin, "password": acctPassword},
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("signup = %d %s, want 201", w.Code, w.Body.String())
	}
	secret := signupSecret(t, w.Body.Bytes())

	clock.Add(time.Minute)
	w = a.serve(t, accountCall{
		method: http.MethodPost, path: accountPrefix + "/confirm",
		body: creds(acctLogin, acctPassword, totpNow(t, secret, clock)),
	})
	cookie := sessionCookie(a, w)
	if w.Code != http.StatusOK || cookie == nil {
		t.Fatalf("confirm = %d %s, want 200 with a session", w.Code, w.Body.String())
	}

	if w := requestDeletion(t, a, cookie, "fake-wrong-password-1"); w.Code != http.StatusForbidden {
		t.Fatalf("deletion with a wrong password = %d, want 403", w.Code)
	}

	csrfToken := tokenOf(t, a, cookie)

	w = requestDeletion(t, a, cookie, acctPassword)
	if w.Code != http.StatusOK {
		t.Fatalf("deletion = %d %s, want 200", w.Code, w.Body.String())
	}

	var got struct {
		Due           time.Time `json:"due"`
		SessionsEnded bool      `json:"sessions_ended"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || !got.SessionsEnded || got.Due.IsZero() {
		t.Fatalf("deletion answer = %s (%v), want due and sessions_ended true", w.Body.String(), err)
	}

	waitPageMail(t, a)

	if a.pageSender.n != 1 || !strings.Contains(a.pageSender.last.Body, "?token=") {
		t.Fatalf("sender = %d %+v, want one deletion notice with a revoke link", a.pageSender.n, a.pageSender.last)
	}
	token := linkToken(t, a.pageSender.last.Body)

	if got := notesStatus(t, a, cookie); got != http.StatusUnauthorized {
		t.Errorf("old session = %d, want 401", got)
	}

	// A repeat with the cookie and the CSRF token the page still holds answers
	// 401 and sends no second notice.
	repeat := a.serve(t, accountCall{
		method: http.MethodPost, path: pageDelete, cookie: cookie, token: csrfToken,
		body: map[string]string{"current_password": acctPassword},
	})
	if repeat.Code != http.StatusUnauthorized {
		t.Errorf("repeat = %d, want 401", repeat.Code)
	}
	waitPageMail(t, a)

	if a.pageSender.n != 1 {
		t.Errorf("mails = %d after the repeat, want 1", a.pageSender.n)
	}

	// The password with a valid code gets nothing while the account is queued.
	if w := signInWithCode(t, a, clock, secret); w.Code != http.StatusUnauthorized || sessionCookie(a, w) != nil {
		t.Errorf("login of a queued account = %d, want 401 without a session", w.Code)
	}

	// The revoke needs no session and no CSRF token, and starts no session.
	w = a.serve(t, accountCall{method: http.MethodPost, path: pageRevoke, body: map[string]string{"token": token}})
	if w.Code != http.StatusOK {
		t.Fatalf("revoke = %d %s, want 200", w.Code, w.Body.String())
	}
	if sessionCookie(a, w) != nil {
		t.Error("the revoke started a session")
	}

	if got := notesStatus(t, a, cookie); got != http.StatusUnauthorized {
		t.Errorf("old session after the revoke = %d, want 401", got)
	}

	w = a.serve(t, accountCall{method: http.MethodPost, path: pageRevoke, body: map[string]string{"token": token}})
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "token_invalid") {
		t.Errorf("second revoke = %d %s, want 400 token_invalid", w.Code, w.Body.String())
	}

	w = signInWithCode(t, a, clock, secret)
	if again := sessionCookie(a, w); w.Code != http.StatusOK || again == nil || notesStatus(t, a, again) != http.StatusOK {
		t.Errorf("login after the revoke = %d, want 200 with a working session", w.Code)
	}
}

func TestAccountPageDeletionRefusals(t *testing.T) {
	t.Parallel()
	a, clock := newAccountApp(t, true, 100)

	cookie := enrol(t, a, clock, acctLogin, nil, "")
	if cookie == nil {
		t.Fatal("the account has no session")
	}

	body := map[string]string{"current_password": acctPassword}

	t.Run("no session", func(t *testing.T) {
		t.Parallel()

		if w := a.serve(t, accountCall{method: http.MethodPost, path: pageDelete, body: body}); w.Code != http.StatusUnauthorized {
			t.Errorf("request without a session = %d, want 401", w.Code)
		}
	})

	t.Run("no CSRF token", func(t *testing.T) {
		t.Parallel()

		if w := a.serve(t, accountCall{method: http.MethodPost, path: pageDelete, cookie: cookie, body: body}); w.Code != http.StatusForbidden {
			t.Errorf("request without a CSRF token = %d, want 403", w.Code)
		}
	})

	t.Run("revoke from a foreign origin", func(t *testing.T) {
		t.Parallel()

		w := a.serve(t, accountCall{
			method: http.MethodPost, path: pageRevoke, site: "cross-site", origin: "https://evil.example.test",
			body: map[string]string{"token": "x"},
		})
		if w.Code != http.StatusForbidden {
			t.Errorf("revoke from a foreign origin = %d, want 403", w.Code)
		}
	})

	t.Run("revoke from the web origin", func(t *testing.T) {
		t.Parallel()

		w := a.serve(t, accountCall{
			method: http.MethodPost, path: pageRevoke, site: "cross-site", origin: webOrigin,
			body: map[string]string{"token": "x"},
		})
		if w.Code != http.StatusBadRequest || w.Header().Get("Access-Control-Allow-Origin") != webOrigin {
			t.Errorf("revoke from the web origin = %d, Allow-Origin %q, want 400 with CORS",
				w.Code, w.Header().Get("Access-Control-Allow-Origin"))
		}
		if w.Header().Get("Access-Control-Allow-Credentials") != "" {
			t.Error("the revoke route allows credentials, want none")
		}
	})
}

// A queued account cannot rename its login, and the job removes it once the
// grace period is over: the data goes first, the login is free afterwards, and
// an account that is not due stays.
func TestAccountPageRunDeletions(t *testing.T) {
	t.Parallel()
	a, clock := newAccountApp(t, true, 100)

	due := enrol(t, a, clock, acctLogin, nil, "")
	later := enrol(t, a, clock, pageOtherAccount, nil, "")

	if due == nil || later == nil {
		t.Fatal("an account has no session")
	}

	// The second account asks over HTTP, so its due time is a week away.
	if w := requestDeletion(t, a, later, acctPassword); w.Code != http.StatusOK {
		t.Fatalf("deletion = %d %s, want 200", w.Code, w.Body.String())
	}

	// The first one is queued with a due time in the past, since the handler
	// takes the wall clock and the job takes it too.
	ctx := context.Background()

	rec, err := a.accountStore.FindByLogin(ctx, acctLogin)
	if err != nil {
		t.Fatalf("FindByLogin: %v", err)
	}

	if _, _, err := a.accountStore.deletions.QueueDeletion(ctx, rec.ID, page.TokenHash{1}, time.Now().Add(-time.Minute)); err != nil {
		t.Fatalf("QueueDeletion: %v", err)
	}

	if err := a.accountStore.setLogin(rec.ID, acctLogin, pageNewLogin); !errors.Is(err, page.ErrConflict) {
		t.Errorf("setLogin of a queued account = %v, want ErrConflict", err)
	}

	job := page.JobConfig{
		Store:      pageStore{MemoryDeletions: a.accountStore.deletions, logins: a.accountStore},
		DeleteData: a.deleteAccountData,
		Logger:     a.logger,
	}

	removed, err := page.RunDeletions(ctx, job)
	if err != nil || removed != 1 {
		t.Fatalf("RunDeletions = %d, %v, want 1 and no error", removed, err)
	}

	if _, err := a.accountStore.FindByLogin(ctx, acctLogin); !errors.Is(err, account.ErrNotFound) {
		t.Errorf("FindByLogin of the removed account = %v, want ErrNotFound", err)
	}

	if a.accountStore.queued(rec.ID) {
		t.Error("the removed account is still queued")
	}

	// Nothing is due now, and the login of the first account is free again.
	if removed, err := page.RunDeletions(ctx, job); err != nil || removed != 0 {
		t.Errorf("second RunDeletions = %d, %v, want 0 and no error", removed, err)
	}

	if got := notesStatus(t, a, due); got != http.StatusUnauthorized {
		t.Errorf("session of the removed account = %d, want 401", got)
	}

	w := a.serve(t, accountCall{
		method: http.MethodPost, path: accountPrefix + "/signup",
		body: map[string]string{"login": acctLogin, "password": acctPassword},
	})
	if w.Code != http.StatusCreated {
		t.Errorf("signup with the freed login = %d, want 201", w.Code)
	}
}

// failingSubjects is a session store whose EndAll fails: the deletion queues
// the account and its sessions stay alive.
type failingSubjects struct{ session.Store }

func (failingSubjects) DeleteSubject(context.Context, string) error {
	return errors.New("fake session store failure")
}

type failingDeviceSubjects struct{ session.DeviceStore }

func (failingDeviceSubjects) DeleteSubject(context.Context, string, time.Time) error {
	return errors.New("fake device store failure")
}

// A deletion whose EndAll fails leaves the sessions of the queued account
// alive. Every path that reads a session refuses them: the notes, the account
// page, the passkeys and the device routes, for the cookie and for a device
// token.
func TestAccountPageQueuedSessionRefusedWhenEndAllFails(t *testing.T) {
	t.Parallel()
	a, clock := newPasskeyApp(t, 100)

	// The app's session manager, over stores that cannot end a subject. It is
	// swapped in before the first session. The chain, the CSRF protector and the
	// account routes read a.sessions on every request, but the device handlers
	// keep the manager they were built with, so they are rebuilt below.
	failing, err := session.New(session.Config{
		Store:          failingSubjects{session.NewMemoryStore(a.cfg.now, maxSessions)},
		AllowPlainHTTP: a.cfg.allowPlainHTTP,
		Now:            a.cfg.now,
		Devices:        session.DeviceConfig{Store: failingDeviceSubjects{session.NewMemoryDeviceStore(a.cfg.now, maxSessions)}},
		OnBearerRefusal: func(w http.ResponseWriter, r *http.Request) {
			api.WriteError(w, r, api.Unauthenticated("the token is not valid"))
		},
	})
	if err != nil {
		t.Fatalf("session.New: %v", err)
	}

	a.sessions = failing

	// Without this the device routes would answer from the old manager and its
	// healthy stores, and a missing liveOnly would go unseen. Issue is not under
	// test, so the credential check refuses everything.
	a.devices, err = devicehttp.NewHandlers(devicehttp.HandlerConfig{
		Sessions: failing,
		VerifyCredentials: func(context.Context, devicehttp.Credentials) (string, error) {
			return "", devicehttp.ErrInvalidCredentials
		},
		Now: a.cfg.now,
	})
	if err != nil {
		t.Fatalf("devicehttp.NewHandlers: %v", err)
	}

	cookie := enrol(t, a, clock, acctLogin, nil, "")
	if cookie == nil {
		t.Fatal("the account has no session")
	}

	rec, err := a.accountStore.FindByLogin(t.Context(), acctLogin)
	if err != nil {
		t.Fatalf("FindByLogin: %v", err)
	}

	device, _, err := a.sessions.IssueDevice(t.Context(), rec.ID, "phone", clock.Now())
	if err != nil {
		t.Fatalf("IssueDevice: %v", err)
	}

	// Sign out ends its token, so the queued case and the live probe each get a
	// device of their own. Rotate keeps the token: inside the minimum interval a
	// live device is refused with a 409, which a queued account must not reach.
	signOutToken, _, err := a.sessions.IssueDevice(t.Context(), rec.ID, "tablet", clock.Now())
	if err != nil {
		t.Fatalf("IssueDevice: %v", err)
	}

	probeToken, _, err := a.sessions.IssueDevice(t.Context(), rec.ID, "watch", clock.Now())
	if err != nil {
		t.Fatalf("IssueDevice: %v", err)
	}

	bearer := "Bearer " + device
	csrfToken := tokenOf(t, a, cookie)

	// Each call carries the session of the account, a cookie or a token. live
	// is the status before the deletion, zero where the route has no useful
	// answer for a live account.
	calls := []struct {
		name string
		call accountCall
		live int
	}{
		{"notes", accountCall{method: http.MethodGet, path: "/notes", cookie: cookie}, http.StatusOK},
		{"notes with a device token", accountCall{method: http.MethodGet, path: "/notes", authorization: bearer}, http.StatusOK},
		{"account page info", accountCall{method: http.MethodGet, path: accountPrefix + "/info", cookie: cookie}, http.StatusOK},
		{"passkey list", accountCall{method: http.MethodGet, path: passkeyPrefix, cookie: cookie}, http.StatusOK},
		{"passkey register", accountCall{
			method: http.MethodPost, path: passkeyPrefix + "/register/begin", cookie: cookie, token: csrfToken, body: map[string]any{},
		}, http.StatusOK},
		{"passkey delete", accountCall{
			method: http.MethodPost, path: passkeyPrefix + "/delete", cookie: cookie, token: csrfToken, body: map[string]any{},
		}, 0},
		{"device list", accountCall{method: http.MethodGet, path: authPrefix + "/devices", cookie: cookie}, http.StatusOK},
		{"device list with a device token", accountCall{method: http.MethodGet, path: authPrefix + "/devices", authorization: bearer}, http.StatusOK},
		{"device revoke", accountCall{
			method: http.MethodDelete, path: authPrefix + "/devices/unknown", cookie: cookie, token: csrfToken,
		}, 0},
		{"device rotate", accountCall{
			method: http.MethodPost, path: authPrefix + "/token/rotate", authorization: bearer, body: map[string]string{"nonce": "queued-nonce"},
		}, http.StatusConflict},
		{"device sign out", accountCall{method: http.MethodDelete, path: authPrefix + "/token", authorization: "Bearer " + signOutToken}, http.StatusNoContent},
	}

	// The live check of a call that ends the session it carries runs on a
	// device of its own.
	liveProbes := map[string]accountCall{
		"device sign out": {method: http.MethodDelete, path: authPrefix + "/token", authorization: "Bearer " + probeToken},
	}

	for _, c := range calls {
		if c.live == 0 {
			continue
		}

		call := c.call
		if probe, ok := liveProbes[c.name]; ok {
			call = probe
		}

		if w := a.serve(t, call); w.Code != c.live {
			t.Fatalf("%s of a live account = %d %s, want %d", c.name, w.Code, w.Body.String(), c.live)
		}
	}

	w := requestDeletion(t, a, cookie, acctPassword)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"sessions_ended":false`) {
		t.Fatalf("deletion = %d %s, want 200 with sessions_ended false", w.Code, w.Body.String())
	}

	if !a.accountStore.queued(rec.ID) {
		t.Fatal("the account is not queued")
	}

	for _, c := range calls {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			if w := a.serve(t, c.call); w.Code != http.StatusUnauthorized {
				t.Errorf("%s of a queued account = %d %s, want 401", c.name, w.Code, w.Body.String())
			}
		})
	}
}
