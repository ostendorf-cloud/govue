// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

// Package pagetest proves that a site keeps the contract the deletion of
// [page] relies on: the [page.Store] guards and the rule that a queued account
// cannot sign in on any path. The package has no handler logic of its own to
// check. What it checks is the site's side of it.
//
// Every site runs [Run] against its own storage in its own test suite:
//
//	func TestAccountPageConformance(t *testing.T) {
//		pagetest.Run(t, pagetest.Harness{NewSite: newTestSite})
//	}
//
// A site that mounts the account page for OIDC alone, with no deletion queue
// and no deletion mail, runs [RunIdentities] instead. It runs the identity
// checks below and none of the others, and asks the [Site] for
// [Site.NewAccount] and the OIDC links and identities only.
//
// A [Site] is the site's [page.Config] and four ways to reach its accounts: a
// way to create an account with a known password, a function that makes a
// request with a valid session of an account, and one lookup per sign in path
// that reports whether the account can sign in there now. The suite copies the
// config and replaces the [page.Config.Sender] with a recording one and the
// [page.Config.AccountLimiter] with a limiter of its own, so it reads the
// notice of the deletion and counts the wrong password budget without touching
// the site's. Every other field stays as the site set it, among them the
// session lookup, the texts and the revoke URL. The notice must hold the
// revoke link with its token, as the suite reads the token from the mail body.
//
// The suite serves the handlers with [httptest.NewRecorder], so it opens no
// socket and sees the body, the status and the headers as the handler wrote
// them. A site whose handlers sit behind middleware tests that chain in its
// own tests. The handlers of the suite are [page.Handlers.Delete] and
// [page.Handlers.DeleteRevoke] themselves.
//
// What it checks, each as its own subtest:
//
//   - a deletion through [page.Handlers.Delete] queues the account, and from
//     then on every sign in path and the old session refuse it
//   - a repeat of the request answers 401, sends no second mail and spends none
//     of the wrong password budget
//   - the link of the notice, posted to [page.Handlers.DeleteRevoke], un-queues
//     the account, the old session stays refused and every sign in path works
//     again, and the token is used up
//   - a wrong password queues nothing
//   - [page.Store.SetLogin] answers [page.ErrConflict], never
//     [page.ErrNotFound], for a changed old login, a taken new login and a
//     queued account
//   - [page.Store.QueueDeletion] keeps the first hash and due time on a repeat,
//     [page.Store.ClearDeletion] refuses an unknown, a used and a late hash,
//     and [page.Store.ClaimDeletions] hides an account until its lease ends
//   - [page.Store.ClearDeletion] also refuses a claimed account, whatever the
//     clock of the caller says, so a revoke never races the job
//   - [page.Config.CurrentIdentity] refuses the session of an account queued
//     through [page.Store.QueueDeletion] alone, as when ending the sessions fails
//   - [page.Store.DeleteAccount] answers [page.ErrNotFound] for a live, a revoked
//     and a not yet due account, and removes a queued and due one once
//
// The deletion subtests are skipped for a config without
// [page.Config.DeleteData], since the deletion is off there. The store checks
// do not depend on it.
//
// A site that sets [page.OIDCConfig.Identities] also runs the checks of the
// identity list and unlink, which call the adapter and not the handlers:
//
//   - [page.OIDCIdentities.Identities] lists the links of one account, each
//     with a handle of its own that does not hold the subject
//   - [page.OIDCIdentities.Unlink] removes only the link its handle names and
//     answers [page.ErrNotFound] for an unknown handle and for the handle of
//     another account
//   - [page.OIDCIdentities.Unlink] answers [page.ErrLastMethod] for the last
//     link of an account without a password hash, and lets an account with a
//     password remove its last link
//   - two unlinks that race for the last two methods of an account without a
//     password never both stand
//
// The last two need [Site.NewPasswordlessAccount] and are skipped without it.
// The race check is only as strong as the race detector, so run the suite with
// -race.
//
// The account ids and logins it uses come from [Site.NewAccount]. The store
// may be fresh for every check or shared: no check reads an account of
// another.
package pagetest

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/ostendorf-cloud/govue/account"
	"github.com/ostendorf-cloud/govue/account/page"
	"github.com/ostendorf-cloud/govue/mail"
	"github.com/ostendorf-cloud/govue/ratelimit"
)

// Account is an account the suite created, with the password it knows.
type Account struct {
	Identity account.Identity
	Password string
}

// SignInPath is one way to sign in: the password, a passkey, OIDC or the
// session lookup of a bearer client. Allows reports whether the account can
// sign in there now. It must be false while the account is queued, and true
// for a live one.
type SignInPath struct {
	Name   string
	Allows func(t *testing.T, id account.Identity) bool
}

// Site is what a check runs against. [Harness.NewSite] builds one per check.
type Site struct {
	// Config is the site's page config, with Accounts, Store,
	// CurrentIdentity, DeleteData, RevokeURL and Texts set as in production.
	// Sender, From and AccountLimiter are replaced by the suite. Required.
	Config page.Config

	// NewAccount creates an account with a login nobody uses and a password
	// the suite knows, in the store behind Config. Required.
	NewAccount func(t *testing.T) Account

	// SessionRequest returns a request that carries a valid session of the
	// account, as the site's [page.Config.CurrentIdentity] reads it, for
	// example with the session cookie set. The suite takes the method, the
	// body and the headers itself and reuses the request after the account is
	// queued, so a credential in it must not depend on a single use. Required.
	SessionRequest func(t *testing.T, id account.Identity) *http.Request

	// SignIn has one entry per way to sign in, at least one. The session
	// lookup of [page.Config.CurrentIdentity] needs no entry: the suite checks
	// it through the old session.
	SignIn []SignInPath

	// NewPasswordlessAccount creates an account with no password hash, as one
	// that signed up through a provider, in the store behind Config. It is
	// optional. The checks of the last sign in method need it and are skipped
	// without it.
	NewPasswordlessAccount func(t *testing.T) account.Identity
}

// Harness describes the site under test.
type Harness struct {
	// NewSite returns the site a check runs against. It may return a fresh one
	// or the same every time. Required.
	NewSite func(t *testing.T) Site
}

// RunIdentities checks only the identity list and unlink of the site h
// describes, each guard as its own subtest, with the names and the checks
// [Run] gives them. It is for a site that mounts the account page for OIDC
// alone, with no deletion queue. The checks call [page.OIDCConfig.Links],
// [page.OIDCConfig.Identities] and [Site.NewAccount], and
// [Site.NewPasswordlessAccount] when it is set. The site needs no
// [page.Config.Store], [Site.SessionRequest] or [Site.SignIn], and the suite
// calls no store method and sends no mail. A config without
// [page.OIDCConfig.Identities] fails here, where [Run] skips the checks.
func RunIdentities(t *testing.T, h Harness) {
	t.Helper()

	if h.NewSite == nil {
		t.Fatal("pagetest: Harness.NewSite is required")
	}

	runChecks(t, h, identityChecks, validateIdentities)
}

// Run checks the site h describes, each guard as its own subtest.
func Run(t *testing.T, h Harness) {
	t.Helper()

	if h.NewSite == nil {
		t.Fatal("pagetest: Harness.NewSite is required")
	}

	checks := []check{
		{"Delete/QueuesAndBlocksEveryPath", checkQueuesAndBlocks},
		{"Delete/RepeatAnswers401", checkRepeat},
		{"Delete/WrongPasswordQueuesNothing", checkWrongPassword},
		{"DeleteRevoke/RestoresEveryPath", checkRevoke},
		{"SetLogin/AnswersConflict", checkSetLogin},
		{"QueueDeletion/RepeatKeepsTheFirst", checkQueueRepeat},
		{"ClearDeletion/RefusesUnknownUsedAndLate", checkClearRefusals},
		{"ClaimDeletions/HidesUntilTheLeaseEnds", checkClaimLease},
		{"ClearDeletion/RefusesAClaimedAccount", checkClearAfterClaim},
		{"CurrentIdentity/RefusesAQueuedAccount", checkSessionLookup},
		{"DeleteAccount/ActsOnlyOnQueuedAndDue", checkDeleteAccount},
	}
	checks = append(checks, identityChecks...)

	runChecks(t, h, checks, validate)
}

// check is one named subtest of the suite.
type check struct {
	name string
	run  func(*testing.T, Site)
}

// runChecks runs each check as a subtest on a site of its own, after
// validating it.
func runChecks(t *testing.T, h Harness, checks []check, valid func(*testing.T, Site)) {
	t.Helper()

	for _, c := range checks {
		t.Run(c.name, func(t *testing.T) {
			s := h.NewSite(t)
			valid(t, s)
			c.run(t, s)
		})
	}
}

// validateIdentities asks for what the identity checks use and no more.
func validateIdentities(t *testing.T, s Site) {
	t.Helper()

	if s.NewAccount == nil {
		t.Fatal("pagetest: Site needs NewAccount")
	}

	if s.Config.OIDC == nil || s.Config.OIDC.Links == nil || s.Config.OIDC.Identities == nil {
		t.Fatal("pagetest: Site needs Config.OIDC.Links and Config.OIDC.Identities")
	}
}

func validate(t *testing.T, s Site) {
	t.Helper()

	if s.Config.Store == nil || s.NewAccount == nil || s.SessionRequest == nil || len(s.SignIn) == 0 {
		t.Fatal("pagetest: Site needs Config.Store, NewAccount, SessionRequest and at least one SignIn path")
	}

	for _, p := range s.SignIn {
		if p.Name == "" || p.Allows == nil {
			t.Fatal("pagetest: every SignInPath needs a Name and an Allows")
		}
	}
}

// recorder is a [mail.Sender] that keeps what it was given.
type recorder struct {
	mu   sync.Mutex
	sent []mail.Message
}

// Send implements [mail.Sender].
func (r *recorder) Send(_ context.Context, m mail.Message) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.sent = append(r.sent, m)

	return nil
}

func (r *recorder) messages() []mail.Message {
	r.mu.Lock()
	defer r.mu.Unlock()

	return slices.Clone(r.sent)
}

// run is one site under test with its handlers.
type run struct {
	t       *testing.T
	site    Site
	h       *page.Handlers
	sender  *recorder
	limiter *ratelimit.Limiter
}

func newRun(t *testing.T, s Site) *run {
	t.Helper()

	r := &run{
		t:       t,
		site:    s,
		sender:  &recorder{},
		limiter: ratelimit.New(1, time.Hour, 100),
	}

	cfg := s.Config
	cfg.Sender = r.sender
	cfg.AccountLimiter = r.limiter

	if cfg.From == "" {
		cfg.From = "noreply@example.test"
	}

	var err error

	r.h, err = page.New(cfg)
	if err != nil {
		t.Fatalf("pagetest: page.New with the site's config: %v", err)
	}

	return r
}

// needDeletion skips the check for a config without the deletion.
func needDeletion(t *testing.T, s Site) {
	t.Helper()

	if s.Config.DeleteData == nil {
		t.Skip("pagetest: Config.DeleteData is nil, the deletion is off")
	}
}

// answer is the 200 body of the deletion.
type answer struct {
	Due           time.Time `json:"due"`
	SessionsEnded *bool     `json:"sessions_ended"`
}

// serve posts a JSON body to h with the headers and the cookies of base.
func serve(h http.Handler, base *http.Request, body any) *httptest.ResponseRecorder {
	raw, _ := json.Marshal(body)

	var req *http.Request
	if base != nil {
		req = base.Clone(base.Context())
	} else {
		req = httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/", nil)
	}

	req.Method = http.MethodPost
	req.Body = io.NopCloser(bytes.NewReader(raw))
	req.ContentLength = int64(len(raw))
	req.Header.Set("Content-Type", "application/json")

	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)

	return w
}

// del posts the deletion with the session request and the password.
func (r *run) del(session *http.Request, password string) *httptest.ResponseRecorder {
	r.t.Helper()

	return serve(r.h.Delete(), session, map[string]string{"current_password": password})
}

// revoke posts a token without any session.
func (r *run) revoke(token string) *httptest.ResponseRecorder {
	r.t.Helper()

	return serve(r.h.DeleteRevoke(), nil, map[string]string{"token": token})
}

func (r *run) wait() {
	r.t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if err := r.h.Wait(ctx); err != nil {
		r.t.Fatalf("pagetest: Handlers.Wait: %v", err)
	}
}

// notices returns the mails sent to the login of the account.
func (r *run) notices(login string) []mail.Message {
	r.t.Helper()
	r.wait()

	var out []mail.Message

	for _, m := range r.sender.messages() {
		if slices.Contains(m.To, login) {
			out = append(out, m)
		}
	}

	return out
}

var tokenPattern = regexp.MustCompile(`token=([A-Za-z0-9_-]{43})`)

// token reads the revoke token from the only notice of the account.
func (r *run) token(login string) string {
	r.t.Helper()

	sent := r.notices(login)
	if len(sent) != 1 {
		r.t.Fatalf("%d notices went to the account, want one", len(sent))
	}

	m := tokenPattern.FindStringSubmatch(sent[0].Body)
	if m == nil {
		r.t.Fatal("the notice body holds no revoke link with a token of 43 characters")
	}

	return m[1]
}

// allowed checks every sign in path against want.
func (r *run) allowed(id account.Identity, want bool, when string) {
	r.t.Helper()

	for _, p := range r.site.SignIn {
		if got := p.Allows(r.t, id); got != want {
			r.t.Errorf("sign in path %q allows = %v %s, want %v", p.Name, got, when, want)
		}
	}
}

// sessionLive reports whether the site's session lookup still accepts the
// request.
func (r *run) sessionLive(session *http.Request) bool {
	r.t.Helper()

	_, ok, err := r.site.Config.CurrentIdentity(session.Clone(session.Context()))
	if err != nil {
		r.t.Fatalf("CurrentIdentity: %v", err)
	}

	return ok
}

// queue creates an account and a session request, checks that all is live and
// queues the deletion. It returns the account, the old session request and the
// due time.
func (r *run) queue() (acc Account, session *http.Request, due time.Time) {
	r.t.Helper()

	acc = r.site.NewAccount(r.t)
	session = r.site.SessionRequest(r.t, acc.Identity)

	if !r.sessionLive(session) {
		r.t.Fatal("the session request of a live account is refused by Config.CurrentIdentity")
	}

	r.allowed(acc.Identity, true, "for a live account")

	w := r.del(session, acc.Password)
	if w.Code != http.StatusOK {
		r.t.Fatalf("Delete = %d %s, want 200", w.Code, w.Body.String())
	}

	var got answer
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || got.Due.IsZero() {
		r.t.Fatalf("Delete body %q: %v, want a due time", w.Body.String(), err)
	}

	if got.SessionsEnded == nil || !*got.SessionsEnded {
		r.t.Errorf("sessions_ended in %q, want true", w.Body.String())
	}

	return acc, session, got.Due
}

func checkQueuesAndBlocks(t *testing.T, s Site) {
	needDeletion(t, s)

	r := newRun(t, s)
	acc, session, due := r.queue()

	if !due.After(time.Now()) {
		t.Errorf("due = %v, want a time in the future", due)
	}

	r.allowed(acc.Identity, false, "after the deletion was queued")

	if r.sessionLive(session) {
		t.Error("the old session is still accepted after the deletion was queued")
	}

	if n := len(r.notices(acc.Identity.Login)); n != 1 {
		t.Errorf("%d notices, want one", n)
	}
}

func checkRepeat(t *testing.T, s Site) {
	needDeletion(t, s)

	r := newRun(t, s)
	acc, session, _ := r.queue()

	// The right password and a wrong one, three times each: all the same 401.
	for range 3 {
		for _, password := range []string{acc.Password, "wrong-" + acc.Password} {
			if w := r.del(session, password); w.Code != http.StatusUnauthorized {
				t.Errorf("repeat = %d %s, want 401", w.Code, w.Body.String())
			}
		}
	}

	if n := len(r.notices(acc.Identity.Login)); n != 1 {
		t.Errorf("%d notices after the repeats, want the first only", n)
	}

	if ok, _ := r.limiter.Peek(account.WrongPasswordKey(acc.Identity.ID)); !ok {
		t.Error("a repeat spent the wrong password budget")
	}
}

func checkWrongPassword(t *testing.T, s Site) {
	needDeletion(t, s)

	r := newRun(t, s)
	acc := s.NewAccount(t)
	session := s.SessionRequest(t, acc.Identity)

	if w := r.del(session, "wrong-"+acc.Password); w.Code != http.StatusForbidden {
		t.Fatalf("Delete with a wrong password = %d %s, want 403", w.Code, w.Body.String())
	}

	r.allowed(acc.Identity, true, "after a refused deletion")

	if !r.sessionLive(session) {
		t.Error("a refused deletion ended the session")
	}

	if n := len(r.notices(acc.Identity.Login)); n != 0 {
		t.Errorf("%d notices after a refused deletion, want none", n)
	}
}

func checkRevoke(t *testing.T, s Site) {
	needDeletion(t, s)

	r := newRun(t, s)
	acc, session, _ := r.queue()
	token := r.token(acc.Identity.Login)

	w := r.revoke("not-the-token")
	if w.Code != http.StatusBadRequest {
		t.Errorf("an unknown token = %d %s, want 400", w.Code, w.Body.String())
	}

	r.allowed(acc.Identity, false, "after a refused revoke")

	w = r.revoke(token)
	if w.Code != http.StatusOK {
		t.Fatalf("DeleteRevoke = %d %s, want 200", w.Code, w.Body.String())
	}

	var got struct {
		SessionsEnded *bool `json:"sessions_ended"`
	}

	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || got.SessionsEnded == nil || !*got.SessionsEnded {
		t.Errorf("revoke body %q, want sessions_ended true", w.Body.String())
	}

	if len(w.Result().Cookies()) != 0 {
		t.Error("the revoke set a cookie, it starts no session")
	}

	if r.sessionLive(session) {
		t.Error("the old session is accepted again after the revoke")
	}

	r.allowed(acc.Identity, true, "after the revoke")

	if w := r.revoke(token); w.Code != http.StatusBadRequest {
		t.Errorf("a used token = %d %s, want 400", w.Code, w.Body.String())
	}
}

// freshLogin returns a login no account holds.
func freshLogin(t *testing.T) string {
	t.Helper()

	var raw [8]byte
	if _, err := rand.Read(raw[:]); err != nil {
		t.Fatalf("pagetest: rand: %v", err)
	}

	return "fresh-" + hex.EncodeToString(raw[:]) + "@example.test"
}

// freshHash returns a random token hash.
func freshHash(t *testing.T) page.TokenHash {
	t.Helper()

	var h page.TokenHash
	if _, err := rand.Read(h[:]); err != nil {
		t.Fatalf("pagetest: rand: %v", err)
	}

	return h
}

func wantConflict(t *testing.T, what string, err error) {
	t.Helper()

	switch {
	case errors.Is(err, page.ErrNotFound):
		t.Errorf("SetLogin for %s = ErrNotFound, want ErrConflict", what)
	case !errors.Is(err, page.ErrConflict):
		t.Errorf("SetLogin for %s = %v, want ErrConflict", what, err)
	}
}

func checkSetLogin(t *testing.T, s Site) {
	ctx := t.Context()
	store := s.Config.Store

	one, two := s.NewAccount(t).Identity, s.NewAccount(t).Identity

	wantConflict(t, "a changed old login", store.SetLogin(ctx, one.ID, freshLogin(t), freshLogin(t)))
	wantConflict(t, "a taken new login", store.SetLogin(ctx, one.ID, one.Login, two.Login))

	queued := s.NewAccount(t).Identity
	if ok, _, err := store.QueueDeletion(ctx, queued.ID, freshHash(t), time.Now().Add(time.Hour)); err != nil || !ok {
		t.Fatalf("QueueDeletion = %v %v, want queued", ok, err)
	}

	wantConflict(t, "a queued account", store.SetLogin(ctx, queued.ID, queued.Login, freshLogin(t)))

	// The guard does not break the plain case.
	fresh := freshLogin(t)
	if err := store.SetLogin(ctx, one.ID, one.Login, fresh); err != nil {
		t.Errorf("SetLogin for a live account and a free login = %v, want nil", err)
	}
}

func checkQueueRepeat(t *testing.T, s Site) {
	ctx := t.Context()
	store := s.Config.Store
	id := s.NewAccount(t).Identity.ID

	first, second := freshHash(t), freshHash(t)
	due := time.Now().Add(time.Hour).Truncate(time.Second)

	if ok, stored, err := store.QueueDeletion(ctx, id, first, due); err != nil || !ok || !stored.Equal(due) {
		t.Fatalf("first QueueDeletion = %v %v %v, want queued with the due time", ok, stored, err)
	}

	ok, stored, err := store.QueueDeletion(ctx, id, second, due.Add(time.Hour))
	if err != nil || ok || !stored.Equal(due) {
		t.Errorf("repeat QueueDeletion = %v %v %v, want not queued with the first due time", ok, stored, err)
	}

	if _, err := store.ClearDeletion(ctx, second, time.Now()); !errors.Is(err, page.ErrNotFound) {
		t.Errorf("ClearDeletion with the hash of a repeat = %v, want ErrNotFound", err)
	}

	if got, err := store.ClearDeletion(ctx, first, time.Now()); err != nil || got != id {
		t.Errorf("ClearDeletion with the first hash = %q %v, want the account", got, err)
	}
}

func checkClearRefusals(t *testing.T, s Site) {
	ctx := t.Context()
	store := s.Config.Store

	if _, err := store.ClearDeletion(ctx, freshHash(t), time.Now()); !errors.Is(err, page.ErrNotFound) {
		t.Errorf("ClearDeletion with an unknown hash = %v, want ErrNotFound", err)
	}

	id := s.NewAccount(t).Identity.ID
	hash := freshHash(t)
	due := time.Now().Add(time.Hour)

	if _, _, err := store.QueueDeletion(ctx, id, hash, due); err != nil {
		t.Fatalf("QueueDeletion: %v", err)
	}

	// At the due time and after it the token is late.
	if _, err := store.ClearDeletion(ctx, hash, due); !errors.Is(err, page.ErrNotFound) {
		t.Errorf("ClearDeletion at the due time = %v, want ErrNotFound", err)
	}

	if _, err := store.ClearDeletion(ctx, hash, due.Add(time.Minute)); !errors.Is(err, page.ErrNotFound) {
		t.Errorf("ClearDeletion after the due time = %v, want ErrNotFound", err)
	}

	// A late attempt used nothing up: the account is still queued, and the
	// token still works before the due time.
	if got, err := store.ClearDeletion(ctx, hash, due.Add(-time.Minute)); err != nil || got != id {
		t.Errorf("ClearDeletion before the due time = %q %v, want the account", got, err)
	}

	if _, err := store.ClearDeletion(ctx, hash, due.Add(-time.Minute)); !errors.Is(err, page.ErrNotFound) {
		t.Errorf("ClearDeletion with a used hash = %v, want ErrNotFound", err)
	}
}

func checkClaimLease(t *testing.T, s Site) {
	ctx := t.Context()
	store := s.Config.Store
	id := s.NewAccount(t).Identity.ID
	due := time.Now().Add(time.Hour)
	lease := 10 * time.Minute

	if _, _, err := store.QueueDeletion(ctx, id, freshHash(t), due); err != nil {
		t.Fatalf("QueueDeletion: %v", err)
	}

	claim := func(now time.Time) bool {
		t.Helper()

		ids, err := store.ClaimDeletions(ctx, now, 1000, lease)
		if err != nil {
			t.Fatalf("ClaimDeletions: %v", err)
		}

		return slices.Contains(ids, id)
	}

	if claim(due.Add(-time.Second)) {
		t.Error("an account was claimed before its due time")
	}

	if !claim(due) {
		t.Fatal("an account was not claimed at its due time")
	}

	if claim(due) {
		t.Error("a claimed account was claimed again within its lease")
	}

	if claim(due.Add(lease - time.Second)) {
		t.Error("a claimed account was claimed again before its lease ended")
	}

	if !claim(due.Add(lease + time.Second)) {
		t.Error("an account was not claimed again after its lease ended")
	}
}

// A claimed account is late for a revoke whatever the clock of the revoking
// process says: from the claim on the job deletes the data.
func checkClearAfterClaim(t *testing.T, s Site) {
	ctx := t.Context()
	store := s.Config.Store
	id := s.NewAccount(t).Identity.ID
	hash := freshHash(t)
	due := time.Now().Add(time.Hour)

	if _, _, err := store.QueueDeletion(ctx, id, hash, due); err != nil {
		t.Fatalf("QueueDeletion: %v", err)
	}

	ids, err := store.ClaimDeletions(ctx, due, 1000, 10*time.Minute)
	if err != nil || !slices.Contains(ids, id) {
		t.Fatalf("ClaimDeletions at the due time = %v %v, want the account", ids, err)
	}

	// The revoking process runs a minute behind the job, so by its clock the
	// account is not due yet.
	if got, err := store.ClearDeletion(ctx, hash, due.Add(-time.Minute)); !errors.Is(err, page.ErrNotFound) {
		t.Errorf("ClearDeletion of a claimed account before its due time = %q %v, want ErrNotFound", got, err)
	}
}

// The session lookup refuses a queued account on its own account, without
// Handlers.Delete having ended the session: the end of the sessions can fail.
func checkSessionLookup(t *testing.T, s Site) {
	needDeletion(t, s)

	ctx := t.Context()
	r := newRun(t, s)
	acc := s.NewAccount(t)
	session := s.SessionRequest(t, acc.Identity)

	if !r.sessionLive(session) {
		t.Fatal("the session request of a live account is refused by Config.CurrentIdentity")
	}

	hash := freshHash(t)

	if ok, _, err := s.Config.Store.QueueDeletion(ctx, acc.Identity.ID, hash, time.Now().Add(time.Hour)); err != nil || !ok {
		t.Fatalf("QueueDeletion = %v %v, want queued", ok, err)
	}

	if r.sessionLive(session) {
		t.Error("a session of a queued account is accepted while its sessions were not ended")
	}

	// The refusal follows the queue: without it the session works again.
	if got, err := s.Config.Store.ClearDeletion(ctx, hash, time.Now()); err != nil || got != acc.Identity.ID {
		t.Fatalf("ClearDeletion = %q %v, want the account", got, err)
	}

	if !r.sessionLive(session) {
		t.Error("the session is still refused after the queue was cleared")
	}
}

// DeleteAccount acts once, on an account that is queued and due.
func checkDeleteAccount(t *testing.T, s Site) {
	ctx := t.Context()
	store := s.Config.Store
	due := time.Now().Add(time.Hour)

	wantNotFound := func(what, id string, now time.Time) {
		t.Helper()

		if err := store.DeleteAccount(ctx, id, now); !errors.Is(err, page.ErrNotFound) {
			t.Errorf("DeleteAccount of %s = %v, want ErrNotFound", what, err)
		}
	}

	queue := func() (id string, hash page.TokenHash) {
		t.Helper()

		id, hash = s.NewAccount(t).Identity.ID, freshHash(t)
		if ok, _, err := store.QueueDeletion(ctx, id, hash, due); err != nil || !ok {
			t.Fatalf("QueueDeletion = %v %v, want queued", ok, err)
		}

		return id, hash
	}

	live := s.NewAccount(t).Identity.ID
	wantNotFound("a live account", live, due.Add(time.Hour))

	// Not yet due: nothing happens, and the account is still queued.
	early, earlyHash := queue()
	wantNotFound("an account that is not due", early, due.Add(-time.Second))

	if got, err := store.ClearDeletion(ctx, earlyHash, due.Add(-time.Minute)); err != nil || got != early {
		t.Errorf("ClearDeletion after a refused DeleteAccount = %q %v, want the account", got, err)
	}

	// Revoked: the account is live again, however late the call.
	wantNotFound("a revoked account", early, due.Add(time.Hour))

	// Due: the account goes once.
	late, _ := queue()

	if err := store.DeleteAccount(ctx, late, due); err != nil {
		t.Errorf("DeleteAccount of a due account = %v, want nil", err)
	}

	wantNotFound("an account that was deleted", late, due.Add(time.Hour))
}
