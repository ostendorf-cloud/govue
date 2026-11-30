// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package page

import (
	"context"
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
)

const fixRevoke = "https://app.example.test/account/revoke"

// delStore is a [Store] over the memory deletion queue that records the calls
// of the deletion and fails on demand.
type delStore struct {
	*MemoryDeletions

	mu       sync.Mutex
	queueErr error
	clearErr error
	queued   []TokenHash
	cleared  []TokenHash
}

func (s *delStore) LoginTaken(context.Context, string) (bool, error) { return false, nil }

func (s *delStore) SetLogin(context.Context, string, string, string) error { return nil }

func (s *delStore) QueueDeletion(ctx context.Context, id string, hash TokenHash, due time.Time) (bool, time.Time, error) {
	s.mu.Lock()
	s.queued = append(s.queued, hash)
	err := s.queueErr
	s.mu.Unlock()

	if err != nil {
		return false, time.Time{}, err
	}

	return s.MemoryDeletions.QueueDeletion(ctx, id, hash, due)
}

func (s *delStore) ClearDeletion(ctx context.Context, hash TokenHash, now time.Time) (string, error) {
	s.mu.Lock()
	s.cleared = append(s.cleared, hash)
	err := s.clearErr
	s.mu.Unlock()

	if err != nil {
		return "", err
	}

	return s.MemoryDeletions.ClearDeletion(ctx, hash, now)
}

func (s *delStore) setQueueErr(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.queueErr = err
}

func (s *delStore) setClearErr(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.clearErr = err
}

func (s *delStore) queueCalls() []TokenHash {
	s.mu.Lock()
	defer s.mu.Unlock()

	return append([]TokenHash(nil), s.queued...)
}

// endLog records the calls of the EndSessions callback.
type endLog struct {
	mu    sync.Mutex
	calls []string
	err   error
}

func (e *endLog) end(_ context.Context, id string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.calls = append(e.calls, id)

	return e.err
}

func (e *endLog) setErr(err error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.err = err
}

func (e *endLog) ended() []string {
	e.mu.Lock()
	defer e.mu.Unlock()

	return append([]string(nil), e.calls...)
}

// delFixture is the deletion over fakes, a real account service and the memory
// deletion queue. Its session lookup does what the contract asks of a site: it
// refuses the account while it is queued.
type delFixture struct {
	t *testing.T

	h       *Handlers
	svc     *account.Service
	store   *delStore
	sender  *recSender
	pending *flakyPending
	memory  *MemoryStore
	clock   *testClock
	ends    *endLog
	logs    *syncBuffer
	id      account.Identity
}

// newDelFixture builds the handlers with the deletion and the mail change
// pending store on. A change runs on the config before New.
func newDelFixture(t *testing.T, changes ...func(*Config)) *delFixture {
	t.Helper()

	hash, err := passwordHash()
	if err != nil {
		t.Fatalf("hash the fixture password: %v", err)
	}

	fx := &delFixture{
		t:      t,
		sender: &recSender{},
		memory: NewMemoryStore(0),
		clock:  &testClock{now: fixStart},
		ends:   &endLog{},
		logs:   &syncBuffer{},
	}

	var accounts *failingStore

	fx.svc, accounts = newAccountsEnding(t, fx.ends.end)
	fx.id = seedAccount(t, accounts, hash)
	fx.store = &delStore{MemoryDeletions: NewMemoryDeletions(nil)}
	fx.memory.now = fx.clock.Now
	fx.pending = &flakyPending{PendingStore: fx.memory}

	cfg := Config{
		Accounts: fx.svc,
		Store:    fx.store,
		CurrentIdentity: func(*http.Request) (account.Identity, bool, error) {
			if fx.store.Queued(fx.id.ID) {
				return account.Identity{}, false, nil
			}

			return fx.id, true, nil
		},
		Logger:     slog.New(slog.NewTextHandler(fx.logs, &slog.HandlerOptions{Level: slog.LevelDebug})),
		Sender:     fx.sender,
		From:       fixFrom,
		Pending:    fx.pending,
		ConfirmURL: fixConfirm,
		DeleteData: func(context.Context, string) error { return nil },
		RevokeURL:  fixRevoke,
		Texts: Texts{
			Confirm: func(_, link string) mail.Message { return mail.Message{Subject: "confirm", Body: link} },
			Taken:   func(string) mail.Message { return mail.Message{Subject: "taken"} },
			Notice:  func(string, string, time.Time) mail.Message { return mail.Message{Subject: "notice"} },
			Deletion: func(_, link string, due time.Time) mail.Message {
				return mail.Message{
					Subject: "deletion",
					Body:    fmt.Sprintf("link: %s\ndue: %s", link, due.UTC().Format(time.RFC3339)),
				}
			},
		},
	}
	wide(&cfg)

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

// del posts a deletion request.
func (fx *delFixture) del(password string) *httptest.ResponseRecorder {
	fx.t.Helper()

	return post(fx.h.Delete(), map[string]string{"current_password": password})
}

// revoke posts a revoke token.
func (fx *delFixture) revoke(token string) *httptest.ResponseRecorder {
	fx.t.Helper()

	return post(fx.h.DeleteRevoke(), map[string]string{"token": token})
}

// wait blocks until every mail after an answer has ended.
func (fx *delFixture) wait() {
	fx.t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if err := fx.h.Wait(ctx); err != nil {
		fx.t.Fatalf("Wait: %v", err)
	}
}

// notices waits for the sends and returns the deletion notices.
func (fx *delFixture) notices() []mail.Message {
	fx.t.Helper()
	fx.wait()

	var out []mail.Message

	for _, m := range fx.sender.messages() {
		if m.Subject == "deletion" {
			out = append(out, m)
		}
	}

	return out
}

// token returns the revoke token of the only notice.
func (fx *delFixture) token() string {
	fx.t.Helper()

	sent := fx.notices()
	if len(sent) != 1 {
		fx.t.Fatalf("%d deletion notices, want one", len(sent))
	}

	first, _, _ := strings.Cut(sent[0].Body, "\n")

	u, err := url.Parse(strings.TrimPrefix(first, "link: "))
	if err != nil || u.Query().Get("token") == "" {
		fx.t.Fatal("the notice holds no token link")
	}

	if got := u.Scheme + "://" + u.Host + u.Path; got != fixRevoke {
		fx.t.Fatalf("the link goes to %q, want the configured revoke page", got)
	}

	return u.Query().Get("token")
}

// queue asks for a deletion and returns the token of its notice.
func (fx *delFixture) queue() string {
	fx.t.Helper()

	if w := fx.del(fixPassword); w.Code != http.StatusOK {
		fx.t.Fatalf("deletion = %d %s, want 200", w.Code, w.Body.String())
	}

	return fx.token()
}

// notLogged fails the test when the log holds one of the values.
func (fx *delFixture) notLogged(values ...string) {
	fx.t.Helper()
	fx.wait()

	logged := fx.logs.String()
	for _, v := range values {
		if v != "" && strings.Contains(logged, v) {
			fx.t.Errorf("the log holds %q: %s", v, logged)
		}
	}
}

// delAnswer is the 200 of the deletion and of the revocation.
type delAnswer struct {
	Due           time.Time `json:"due"`
	SessionsEnded *bool     `json:"sessions_ended"`
}
