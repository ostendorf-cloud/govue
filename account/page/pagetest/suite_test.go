// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package pagetest_test

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ostendorf-cloud/govue/account"
	"github.com/ostendorf-cloud/govue/account/accounttest"
	"github.com/ostendorf-cloud/govue/account/page"
	"github.com/ostendorf-cloud/govue/account/page/pagetest"
	"github.com/ostendorf-cloud/govue/mail"
	"github.com/ostendorf-cloud/govue/oidc"
)

const (
	password   = "fake-correct-password-1"
	revokePage = "https://app.example.test/account/revoke"
)

var passwordHash = sync.OnceValues(func() (string, error) {
	hasher, err := account.NewHasher(account.HasherConfig{})
	if err != nil {
		return "", err
	}

	return hasher.HashPassword(context.Background(), password)
})

// faults breaks one rule of the contract on a memory site. The zero value is
// the site that keeps every rule.
type faults struct {
	// clearIgnoresDue lets ClearDeletion revoke an account that is due.
	clearIgnoresDue bool
	// claimIgnoresLease lets ClaimDeletions hand out an account again at once.
	claimIgnoresLease bool
	// setLoginIgnoresQueue lets SetLogin rename a queued account.
	setLoginIgnoresQueue bool
	// repeatReportsQueued makes a repeated QueueDeletion answer queued true.
	repeatReportsQueued bool
	// passkeyIgnoresQueue lets a queued account sign in with a passkey.
	passkeyIgnoresQueue bool
	// lookupIgnoresQueue lets the session lookup accept a queued account.
	lookupIgnoresQueue bool
	// deleteIgnoresQueueAndDue lets DeleteAccount act on any account.
	deleteIgnoresQueueAndDue bool
	// clearIgnoresClaim lets ClearDeletion revoke an account a job has claimed.
	clearIgnoresClaim bool
	// clearKeepsQueue lets ClearDeletion use the token up and leave the account
	// queued.
	clearKeepsQueue bool
	// endSessionsDoesNothing makes the site's end of the sessions a no-op that
	// reports success.
	endSessionsDoesNothing bool
	// identity breaks a rule of the identity list and unlink.
	identity identityFaults
}

// ledger is what a faultQueue remembers on the side: the accounts it queued by
// token hash, and the ones a job claimed. The memory queue offers no way to
// ignore a claim, so a site that ignores it answers from this record.
type ledger struct {
	mu      sync.Mutex
	queued  map[page.TokenHash]ledgerEntry
	claimed map[string]bool
}

type ledgerEntry struct {
	id  string
	due time.Time
}

func newLedger() *ledger {
	return &ledger{queued: map[page.TokenHash]ledgerEntry{}, claimed: map[string]bool{}}
}

func (l *ledger) queue(hash page.TokenHash, id string, due time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()

	l.queued[hash] = ledgerEntry{id: id, due: due}
}

func (l *ledger) claim(ids []string) {
	l.mu.Lock()
	defer l.mu.Unlock()

	for _, id := range ids {
		l.claimed[id] = true
	}
}

func (l *ledger) forget(hash page.TokenHash) {
	l.mu.Lock()
	defer l.mu.Unlock()

	delete(l.queued, hash)
}

// claimedBefore returns the account of a hash that is claimed and not yet due
// at now, and forgets the hash: the token is used up.
func (l *ledger) claimedBefore(hash page.TokenHash, now time.Time) (string, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()

	e, ok := l.queued[hash]
	if !ok || !l.claimed[e.id] || !now.Before(e.due) {
		return "", false
	}

	delete(l.queued, hash)

	return e.id, true
}

// faultQueue is the deletion queue of a memory site with the faults applied.
// Its methods hide those of the embedded queue.
type faultQueue struct {
	*page.MemoryDeletions

	f   faults
	led *ledger
}

func (q faultQueue) QueueDeletion(ctx context.Context, id string, hash page.TokenHash, due time.Time) (bool, time.Time, error) {
	queued, stored, err := q.MemoryDeletions.QueueDeletion(ctx, id, hash, due)
	if err == nil && queued {
		q.led.queue(hash, id, stored)
	}

	if err == nil && q.f.repeatReportsQueued {
		queued = true
	}

	return queued, stored, err
}

func (q faultQueue) ClearDeletion(ctx context.Context, hash page.TokenHash, now time.Time) (string, error) {
	if q.f.clearIgnoresDue {
		// Before every due time, whatever the clock says.
		now = time.Time{}
	}

	id, err := q.MemoryDeletions.ClearDeletion(ctx, hash, now)

	switch {
	case err == nil:
		q.led.forget(hash)

		if q.f.clearKeepsQueue {
			// The token is gone and the account stays queued, under a hash
			// nobody holds.
			other := hash
			other[0] ^= 0xff

			if _, _, err := q.MemoryDeletions.QueueDeletion(ctx, id, other, time.Now().Add(time.Hour)); err != nil {
				return "", err
			}
		}
	case q.f.clearIgnoresClaim && errors.Is(err, page.ErrNotFound):
		if claimed, ok := q.led.claimedBefore(hash, now); ok {
			return claimed, nil
		}
	}

	return id, err
}

func (q faultQueue) ClaimDeletions(ctx context.Context, now time.Time, limit int, lease time.Duration) ([]string, error) {
	if q.f.claimIgnoresLease {
		lease = 0
	}

	ids, err := q.MemoryDeletions.ClaimDeletions(ctx, now, limit, lease)
	if err == nil {
		q.led.claim(ids)
	}

	return ids, err
}

func (q faultQueue) DeleteAccount(ctx context.Context, id string, now time.Time) error {
	if !q.f.deleteIgnoresQueueAndDue {
		return q.MemoryDeletions.DeleteAccount(ctx, id, now)
	}

	// A clock far past every due time, and success for an account that is not
	// queued at all.
	err := q.MemoryDeletions.DeleteAccount(ctx, id, time.Date(9999, 1, 1, 0, 0, 0, 0, time.UTC))
	if errors.Is(err, page.ErrNotFound) {
		return nil
	}

	return err
}

// memorySite is a site over memory: accounts, sessions and the deletion queue.
// Each lookup refuses a queued account, as the contract asks, unless a fault
// says otherwise.
type memorySite struct {
	deletions *page.MemoryDeletions
	queue     faultQueue
	faults    faults
	accounts  *accounttest.MemoryStore
	svc       *account.Service
	identity  *memoryIdentities

	mu       sync.Mutex
	logins   map[string]string
	sessions map[string]string
}

// guarded is the account store of the password sign in path.
type guarded struct {
	*accounttest.MemoryStore

	site *memorySite
}

func (g guarded) FindByLogin(ctx context.Context, login string) (account.Record, error) {
	rec, err := g.MemoryStore.FindByLogin(ctx, login)
	if err != nil {
		return account.Record{}, err
	}

	if g.site.deletions.Queued(rec.ID) {
		return account.Record{}, account.ErrNotFound
	}

	return rec, nil
}

// pageStore is the [page.Store] of the site.
type pageStore struct {
	faultQueue

	site *memorySite
}

func (s pageStore) LoginTaken(_ context.Context, login string) (bool, error) {
	s.site.mu.Lock()
	defer s.site.mu.Unlock()

	for _, l := range s.site.logins {
		if l == login {
			return true, nil
		}
	}

	return false, nil
}

func (s pageStore) SetLogin(_ context.Context, id, oldLogin, newLogin string) error {
	s.site.mu.Lock()
	defer s.site.mu.Unlock()

	if (s.site.deletions.Queued(id) && !s.site.faults.setLoginIgnoresQueue) || s.site.logins[id] != oldLogin {
		return page.ErrConflict
	}

	for other, l := range s.site.logins {
		if other != id && l == newLogin {
			return page.ErrConflict
		}
	}

	s.site.logins[id] = newLogin

	return nil
}

func newMemorySite(t *testing.T) pagetest.Site {
	t.Helper()

	return newFaultySite(t, faults{})
}

func newFaultySite(t *testing.T, f faults) pagetest.Site {
	t.Helper()

	deletions := page.NewMemoryDeletions(nil)
	site := &memorySite{
		deletions: deletions,
		queue:     faultQueue{MemoryDeletions: deletions, f: f, led: newLedger()},
		faults:    f,
		accounts:  accounttest.NewMemoryStore(accounttest.MemoryConfig{}),
		identity:  newMemoryIdentities(f.identity),
		logins:    map[string]string{},
		sessions:  map[string]string{},
	}

	hasher, err := account.NewHasher(account.HasherConfig{})
	if err != nil {
		t.Fatalf("NewHasher: %v", err)
	}

	site.svc, err = account.NewService(account.ServiceConfig{
		Store:  guarded{MemoryStore: site.accounts, site: site},
		Hasher: hasher,
		Issuer: "Example",
		EndSessions: func(_ context.Context, id string) error {
			if f.endSessionsDoesNothing {
				return nil
			}

			site.mu.Lock()
			defer site.mu.Unlock()

			for token, owner := range site.sessions {
				if owner == id {
					delete(site.sessions, token)
				}
			}

			return nil
		},
		Logger: slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}

	provider, err := oidc.New(oidc.Config{
		Issuer:       "https://issuer.example.test",
		ClientID:     "fake-client",
		ClientSecret: "fake-client-secret",
		RedirectURL:  "https://app.example.test/callback",
	})
	if err != nil {
		t.Fatalf("oidc.New: %v", err)
	}

	// The password path signs in through the guarded store, the passkey path
	// through a lookup by id.
	guard := guarded{MemoryStore: site.accounts, site: site}

	return pagetest.Site{
		Config: page.Config{
			Accounts: site.svc,
			Store:    pageStore{faultQueue: site.queue, site: site},
			CurrentIdentity: func(r *http.Request) (account.Identity, bool, error) {
				cookie, err := r.Cookie("sid")
				if err != nil {
					return account.Identity{}, false, nil
				}

				site.mu.Lock()
				defer site.mu.Unlock()

				id, ok := site.sessions[cookie.Value]
				if !ok || (site.deletions.Queued(id) && !f.lookupIgnoresQueue) {
					return account.Identity{}, false, nil
				}

				return account.Identity{ID: id, Login: site.logins[id]}, true, nil
			},
			DeleteData: func(context.Context, string) error { return nil },
			OIDC: &page.OIDCConfig{
				Provider:   provider,
				Logins:     loginStub{},
				Links:      site.identity,
				Identities: site.identity,
			},
			RevokeURL: revokePage,
			Texts: page.Texts{
				Deletion: func(_, link string, due time.Time) mail.Message {
					return mail.Message{Subject: "deletion", Body: link + "\n" + due.UTC().Format(time.RFC3339)}
				},
			},
		},
		NewAccount: func(t *testing.T) pagetest.Account {
			t.Helper()

			hash, err := passwordHash()
			if err != nil {
				t.Fatalf("hash: %v", err)
			}

			var raw [8]byte
			if _, err := rand.Read(raw[:]); err != nil {
				t.Fatalf("rand: %v", err)
			}

			login := "person-" + hex.EncodeToString(raw[:]) + "@example.test"

			rec, err := site.accounts.Create(t.Context(), account.Record{Login: login, PasswordHash: hash})
			if err != nil {
				t.Fatalf("Create: %v", err)
			}

			site.mu.Lock()
			site.logins[rec.ID] = login
			site.mu.Unlock()

			return pagetest.Account{Identity: account.Identity{ID: rec.ID, Login: login}, Password: password}
		},
		NewPasswordlessAccount: func(t *testing.T) account.Identity {
			t.Helper()

			var raw [8]byte
			if _, err := rand.Read(raw[:]); err != nil {
				t.Fatalf("rand: %v", err)
			}

			login := "provider-" + hex.EncodeToString(raw[:]) + "@example.test"

			rec, err := site.accounts.Create(t.Context(), account.Record{Login: login})
			if err != nil {
				t.Fatalf("Create: %v", err)
			}

			site.mu.Lock()
			site.logins[rec.ID] = login
			site.mu.Unlock()
			site.identity.markPasswordless(rec.ID)

			return account.Identity{ID: rec.ID, Login: login}
		},
		SessionRequest: func(t *testing.T, id account.Identity) *http.Request {
			t.Helper()

			var raw [16]byte
			if _, err := rand.Read(raw[:]); err != nil {
				t.Fatalf("rand: %v", err)
			}

			token := hex.EncodeToString(raw[:])

			site.mu.Lock()
			site.sessions[token] = id.ID
			site.mu.Unlock()

			r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
			r.AddCookie(&http.Cookie{Name: "sid", Value: token})

			return r
		},
		SignIn: []pagetest.SignInPath{
			{
				Name: "password",
				Allows: func(t *testing.T, id account.Identity) bool {
					t.Helper()

					_, err := guard.FindByLogin(t.Context(), id.Login)

					return err == nil
				},
			},
			{
				Name: "passkey",
				Allows: func(_ *testing.T, id account.Identity) bool {
					return f.passkeyIgnoresQueue || !site.deletions.Queued(id.ID)
				},
			},
		},
	}
}

func TestRun_memorySite(t *testing.T) {
	t.Parallel()

	pagetest.Run(t, pagetest.Harness{NewSite: newMemorySite})
}

// faultEnv names the fault the helper test runs a site with.
const faultEnv = "PAGETEST_FAULT"

// brokenSites are the sites a conformance suite must fail: each one breaks a
// single rule of the contract. The none case is the control, the same run
// without a fault, so a failure of the others is the fault and nothing else.
var brokenSites = []struct {
	name   string
	faults faults
	// failing is the name of a check that has to fail. Empty for the control,
	// which has to pass.
	failing string
}{
	{"none", faults{}, ""},
	{"ClearDeletion ignores the due time", faults{clearIgnoresDue: true}, "ClearDeletion/RefusesUnknownUsedAndLate"},
	{"ClaimDeletions ignores the lease", faults{claimIgnoresLease: true}, "ClaimDeletions/HidesUntilTheLeaseEnds"},
	{"SetLogin ignores the queue", faults{setLoginIgnoresQueue: true}, "SetLogin/AnswersConflict"},
	{"a repeated QueueDeletion reports queued", faults{repeatReportsQueued: true}, "QueueDeletion/RepeatKeepsTheFirst"},
	{"the passkey path ignores the queue", faults{passkeyIgnoresQueue: true}, "Delete/QueuesAndBlocksEveryPath"},
	{"the session lookup ignores the queue", faults{lookupIgnoresQueue: true}, "CurrentIdentity/RefusesAQueuedAccount"},
	{"DeleteAccount ignores the queue and the due time", faults{deleteIgnoresQueueAndDue: true}, "DeleteAccount/ActsOnlyOnQueuedAndDue"},
	{"ClearDeletion ignores the claim", faults{clearIgnoresClaim: true}, "ClearDeletion/RefusesAClaimedAccount"},
	{"ClearDeletion leaves the account queued", faults{clearKeepsQueue: true}, "DeleteRevoke/RestoresEveryPath"},
	{"a queued account keeps a live session", faults{lookupIgnoresQueue: true, endSessionsDoesNothing: true}, "Delete/RepeatAnswers401"},
	{"a handle is the subject", faults{identity: identityFaults{handleIsSubject: true}}, "OIDCIdentities/ListsTheLinksOfOneAccount"},
	{"Unlink ignores the owner", faults{identity: identityFaults{unlinkIgnoresOwner: true}}, "OIDCIdentities/UnlinkRemovesOnlyItsOwnLink"},
	{"Unlink ignores the last method", faults{identity: identityFaults{unlinkIgnoresLastMethod: true}}, "OIDCIdentities/UnlinkKeepsTheLastMethod"},
	{"Unlink checks and removes in two steps", faults{identity: identityFaults{unlinkNotAtomic: true}}, "OIDCIdentities/ConcurrentUnlinksKeepOneMethod"},
}

// TestRun_faultHelper runs the suite on one broken site, named by the
// environment, and is skipped without it. TestRun_brokenSite starts it in a
// process of its own: pagetest.Run takes a *testing.T, and a failure of it
// cannot be caught inside the test that runs it.
func TestRun_faultHelper(t *testing.T) {
	name := os.Getenv(faultEnv)
	if name == "" {
		t.Skip("started by TestRun_brokenSite")
	}

	for _, b := range brokenSites {
		if b.name == name {
			pagetest.Run(t, pagetest.Harness{NewSite: func(t *testing.T) pagetest.Site { return newFaultySite(t, b.faults) }})

			return
		}
	}

	t.Fatalf("no broken site named %q", name)
}

// Every guard of the suite has to bite: a site that breaks one rule makes Run
// fail, and the same site without the fault passes.
func TestRun_brokenSite(t *testing.T) {
	t.Parallel()

	for _, b := range brokenSites {
		t.Run(b.name, func(t *testing.T) {
			t.Parallel()

			// The test binary runs itself, and only the helper test.
			//nolint:gosec // G204: the binary is this test, the arguments are constants.
			cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestRun_faultHelper$", "-test.v", "-test.count=1")
			cmd.Env = append(os.Environ(), faultEnv+"="+b.name)

			out, err := cmd.CombinedOutput()

			var exit *exec.ExitError

			switch {
			case b.failing == "":
				if err != nil {
					t.Fatalf("the site without a fault fails the suite: %v\n%s", err, out)
				}
			case !errors.As(err, &exit):
				t.Fatalf("the broken site passes the suite, err = %v\n%s", err, out)
			case !strings.Contains(string(out), "--- FAIL: TestRun_faultHelper/"+b.failing):
				t.Errorf("no check named %q failed\n%s", b.failing, out)
			}
		})
	}
}

// refusingStore is a [page.Store] that fails the test on every call.
type refusingStore struct{ t *testing.T }

func (s refusingStore) LoginTaken(context.Context, string) (bool, error) {
	s.t.Helper()
	s.t.Fatal("the identity checks called Store.LoginTaken")

	return false, nil
}

func (s refusingStore) SetLogin(context.Context, string, string, string) error {
	s.t.Helper()
	s.t.Fatal("the identity checks called Store.SetLogin")

	return nil
}

func (s refusingStore) QueueDeletion(context.Context, string, page.TokenHash, time.Time) (bool, time.Time, error) {
	s.t.Helper()
	s.t.Fatal("the identity checks called Store.QueueDeletion")

	return false, time.Time{}, nil
}

func (s refusingStore) ClearDeletion(context.Context, page.TokenHash, time.Time) (string, error) {
	s.t.Helper()
	s.t.Fatal("the identity checks called Store.ClearDeletion")

	return "", nil
}

func (s refusingStore) ClaimDeletions(context.Context, time.Time, int, time.Duration) ([]string, error) {
	s.t.Helper()
	s.t.Fatal("the identity checks called Store.ClaimDeletions")

	return nil, nil
}

func (s refusingStore) DeleteAccount(context.Context, string, time.Time) error {
	s.t.Helper()
	s.t.Fatal("the identity checks called Store.DeleteAccount")

	return nil
}

// refusingSender is a [mail.Sender] that fails the test on every send.
type refusingSender struct{ t *testing.T }

func (s refusingSender) Send(context.Context, mail.Message) error {
	s.t.Helper()
	s.t.Fatal("the identity checks sent a mail")

	return nil
}

// A site with no deletion store, no deletion mail, no session and no sign in
// path passes RunIdentities, which calls none of them.
func TestRunIdentities_siteWithoutDeletion(t *testing.T) {
	t.Parallel()

	var ran []string

	pagetest.RunIdentities(t, pagetest.Harness{
		NewSite: func(t *testing.T) pagetest.Site {
			s := newMemorySite(t)
			s.Config.Store = refusingStore{t: t}
			s.Config.Sender = refusingSender{t: t}
			s.Config.DeleteData = nil
			s.Config.RevokeURL = ""
			s.Config.Texts = page.Texts{}
			s.SessionRequest = nil
			s.SignIn = nil

			ran = append(ran, t.Name())

			return s
		},
	})

	if len(ran) != 4 {
		t.Errorf("RunIdentities ran %d checks, want the 4 identity checks: %v", len(ran), ran)
	}
}

// A config without DeleteData skips the deletion checks and keeps the store
// checks.
func TestRun_memorySiteWithoutDeletion(t *testing.T) {
	t.Parallel()

	pagetest.Run(t, pagetest.Harness{
		NewSite: func(t *testing.T) pagetest.Site {
			s := newMemorySite(t)
			s.Config.DeleteData = nil
			s.Config.RevokeURL = ""
			s.Config.Texts = page.Texts{}

			return s
		},
	})
}
