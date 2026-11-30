// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package page

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ostendorf-cloud/govue/account"
	"github.com/ostendorf-cloud/govue/mail"
	"github.com/ostendorf-cloud/govue/ratelimit"
)

// Fake values only. None of them is anybody's password or address.
const (
	fixPassword = "fake-correct-password-1"
	fixWrong    = "fake-wrong-password-1"
	fixNew      = "bob@example.net"
	fixTaken    = "carol@example.net"
	fixConfirm  = "https://app.example.test/account/confirm"
)

// fixStart is the time the fixture clock starts at.
var fixStart = time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)

// passwordHash is one Argon2id hash of fixPassword, derived once for every
// test of the package, since a derivation takes 64 MiB and noticeable time.
var passwordHash = sync.OnceValues(func() (string, error) {
	hasher, err := account.NewHasher(account.HasherConfig{})
	if err != nil {
		return "", err
	}

	return hasher.HashPassword(context.Background(), fixPassword)
})

// testClock is a clock a test moves.
type testClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *testClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()

	return c.now
}

func (c *testClock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// syncBuffer is a log sink that is safe for the goroutines of the handlers.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()

	return b.buf.String()
}

// setCall is one call of [Store.SetLogin].
type setCall struct{ id, oldLogin, newLogin string }

// recStore is a [Store] that records the calls of the mail change and answers
// what a test tells it to.
type recStore struct {
	fakeStore

	mu       sync.Mutex
	taken    map[string]bool
	takenErr error
	setErr   error
	lookups  []string
	sets     []setCall
}

func (s *recStore) LoginTaken(_ context.Context, login string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lookups = append(s.lookups, login)

	return s.taken[login], s.takenErr
}

func (s *recStore) SetLogin(_ context.Context, id, oldLogin, newLogin string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sets = append(s.sets, setCall{id, oldLogin, newLogin})

	return s.setErr
}

func (s *recStore) setCalls() []setCall {
	s.mu.Lock()
	defer s.mu.Unlock()

	return append([]setCall(nil), s.sets...)
}

func (s *recStore) lookupCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()

	return len(s.lookups)
}

// recSender is a [mail.Sender] that keeps what it gets and can fail or panic.
type recSender struct {
	mu        sync.Mutex
	msgs      []mail.Message
	fail      error
	panicWith any
}

func (s *recSender) Send(_ context.Context, m mail.Message) error {
	s.mu.Lock()
	s.msgs = append(s.msgs, m)
	fail, p := s.fail, s.panicWith
	s.mu.Unlock()

	if p != nil {
		panic(p)
	}

	return fail
}

func (s *recSender) messages() []mail.Message {
	s.mu.Lock()
	defer s.mu.Unlock()

	return append([]mail.Message(nil), s.msgs...)
}

// flakyPending is a [PendingStore] that fails on demand.
type flakyPending struct {
	PendingStore

	mu   sync.Mutex
	put  error
	take error
	drop error
}

func (p *flakyPending) failures() (put, take, drop error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	return p.put, p.take, p.drop
}

func (p *flakyPending) Put(ctx context.Context, hash TokenHash, c Change) error {
	if put, _, _ := p.failures(); put != nil {
		return put
	}

	return p.PendingStore.Put(ctx, hash, c)
}

func (p *flakyPending) Take(ctx context.Context, hash TokenHash, now time.Time) (Change, error) {
	if _, take, _ := p.failures(); take != nil {
		return Change{}, take
	}

	return p.PendingStore.Take(ctx, hash, now)
}

func (p *flakyPending) Drop(ctx context.Context, accountID string) error {
	if _, _, drop := p.failures(); drop != nil {
		return drop
	}

	return p.PendingStore.Drop(ctx, accountID)
}

// changeLog records the calls of [Config.Changed].
type changeLog struct {
	mu    sync.Mutex
	calls [][2]string
	err   error
	panic any
}

func (c *changeLog) changed(_ context.Context, accountID, newLogin string) error {
	c.mu.Lock()
	c.calls = append(c.calls, [2]string{accountID, newLogin})
	err, p := c.err, c.panic
	c.mu.Unlock()

	if p != nil {
		panic(p)
	}

	return err
}

func (c *changeLog) count() int {
	c.mu.Lock()
	defer c.mu.Unlock()

	return len(c.calls)
}

// mailFixture is the mail change over fakes and a real account service.
type mailFixture struct {
	t *testing.T

	h       *Handlers
	svc     *account.Service
	store   *recStore
	sender  *recSender
	pending *flakyPending
	memory  *MemoryStore
	clock   *testClock
	changes *changeLog
	logs    *syncBuffer
	id      account.Identity
	session *session
}

// newMailFixture builds the handlers with the mail change on. A change runs
// on the config before New.
func newMailFixture(t *testing.T, changes ...func(*Config)) *mailFixture {
	t.Helper()

	hash, err := passwordHash()
	if err != nil {
		t.Fatalf("hash the fixture password: %v", err)
	}

	svc, accounts := newAccounts(t)
	id := seedAccount(t, accounts, hash)

	fx := &mailFixture{
		t:       t,
		svc:     svc,
		store:   &recStore{taken: map[string]bool{}},
		sender:  &recSender{},
		memory:  NewMemoryStore(0),
		clock:   &testClock{now: fixStart},
		changes: &changeLog{},
		logs:    &syncBuffer{},
		id:      id,
		session: &session{id: id, ok: true},
	}
	fx.memory.now = fx.clock.Now
	fx.pending = &flakyPending{PendingStore: fx.memory}

	cfg := Config{
		Accounts:        svc,
		Store:           fx.store,
		CurrentIdentity: fx.session.current,
		Logger:          slog.New(slog.NewTextHandler(fx.logs, &slog.HandlerOptions{Level: slog.LevelDebug})),
		Sender:          fx.sender,
		From:            fixFrom,
		Pending:         fx.pending,
		ConfirmURL:      fixConfirm,
		Changed:         fx.changes.changed,
		Texts: Texts{
			Confirm: func(_, link string) mail.Message {
				return mail.Message{Subject: "confirm", Body: "link: " + link}
			},
			Taken: func(string) mail.Message {
				return mail.Message{Subject: "taken", Body: "somebody asked for this address"}
			},
			Notice: func(_, newLogin string, at time.Time) mail.Message {
				return mail.Message{
					Subject: "notice",
					Body:    fmt.Sprintf("the login of your account is now %s since %s", newLogin, at.Format(time.RFC3339)),
				}
			},
		},
	}
	for _, change := range changes {
		change(&cfg)
	}

	fx.h, err = New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	fx.h.now = fx.clock.Now

	return fx
}

// wide gives the account limiter a burst that no test of the other steps
// reaches. It refills over a day, so a test that drains a key does not see
// the key refill while a slow derivation runs.
func wide(c *Config) { c.AccountLimiter = ratelimit.New(1000, 24*time.Hour, 100) }

// post serves one JSON POST to h.
func post(h http.Handler, body any, edit ...func(*http.Request)) *httptest.ResponseRecorder {
	var raw []byte

	switch b := body.(type) {
	case string:
		raw = []byte(b)
	default:
		raw, _ = json.Marshal(b)
	}

	r := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/email", bytes.NewReader(raw))
	r.Header.Set("Content-Type", "application/json")

	for _, e := range edit {
		e(r)
	}

	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)

	return w
}

// email posts a mail change request.
func (fx *mailFixture) email(password, newEmail string) *httptest.ResponseRecorder {
	fx.t.Helper()

	return post(fx.h.Email(), map[string]string{"current_password": password, "new_email": newEmail})
}

// confirm posts the confirmation of a token.
func (fx *mailFixture) confirm(token string) *httptest.ResponseRecorder {
	fx.t.Helper()

	return post(fx.h.EmailConfirm(), map[string]string{"token": token})
}

// wait blocks until every mail and callback after an answer has ended.
func (fx *mailFixture) wait() {
	fx.t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if err := fx.h.Wait(ctx); err != nil {
		fx.t.Fatalf("Wait: %v", err)
	}
}

// mails waits for the sends and returns the messages with this subject.
func (fx *mailFixture) mails(subject string) []mail.Message {
	fx.t.Helper()
	fx.wait()

	var out []mail.Message

	for _, m := range fx.sender.messages() {
		if m.Subject == subject {
			out = append(out, m)
		}
	}

	return out
}

// tokenOf returns the token of the last confirmation mail.
func (fx *mailFixture) tokenOf() string {
	fx.t.Helper()

	sent := fx.mails("confirm")
	if len(sent) == 0 {
		fx.t.Fatal("no confirmation mail was sent")
	}

	link := strings.TrimPrefix(sent[len(sent)-1].Body, "link: ")

	u, err := url.Parse(link)
	if err != nil || u.Query().Get("token") == "" {
		fx.t.Fatalf("the confirmation mail holds no token link")
	}

	if got := u.Scheme + "://" + u.Host + u.Path; got != fixConfirm {
		fx.t.Fatalf("the link goes to %q, want the configured confirm page", got)
	}

	return u.Query().Get("token")
}

// requestAndToken asks for a change and returns the token of its mail.
func (fx *mailFixture) requestAndToken(newEmail string) string {
	fx.t.Helper()

	if w := fx.email(fixPassword, newEmail); w.Code != http.StatusAccepted {
		fx.t.Fatalf("request for %s = %d %s, want 202", "the new address", w.Code, w.Body.String())
	}

	return fx.tokenOf()
}

// code returns the error code of a refusal, and "" for an answer without one.
func code(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()

	var body struct {
		Error struct {
			Code    string         `json:"code"`
			Details map[string]any `json:"details"`
		} `json:"error"`
	}

	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		return ""
	}

	return body.Error.Code
}

// detail returns the detail code of one field of a refusal.
func detail(t *testing.T, w *httptest.ResponseRecorder, field string) string {
	t.Helper()

	var body struct {
		Error struct {
			Details map[string]any `json:"details"`
		} `json:"error"`
	}

	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("body %q: %v", w.Body.String(), err)
	}

	got, _ := body.Error.Details[field].(string)

	return got
}

// notLogged fails the test when the log holds one of the values.
func (fx *mailFixture) notLogged(values ...string) {
	fx.t.Helper()
	fx.wait()

	logged := fx.logs.String()
	for _, v := range values {
		if v != "" && strings.Contains(logged, v) {
			fx.t.Errorf("the log holds %q: %s", v, logged)
		}
	}
}
