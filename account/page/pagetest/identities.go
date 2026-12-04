// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package pagetest

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/ostendorf-cloud/govue/account/page"
)

// needIdentities skips a check for a config without the identity list and
// unlink, and returns the two adapters.
func needIdentities(t *testing.T, s Site) (page.OIDCLinks, page.OIDCIdentities) {
	t.Helper()

	if s.Config.OIDC == nil || s.Config.OIDC.Identities == nil || s.Config.OIDC.Links == nil {
		t.Skip("pagetest: Config.OIDC.Identities is nil, the identity list and unlink are off")
	}

	return s.Config.OIDC.Links, s.Config.OIDC.Identities
}

// needPasswordless skips a check for a site that gives no account without a
// password.
func needPasswordless(t *testing.T, s Site) {
	t.Helper()

	if s.NewPasswordlessAccount == nil {
		t.Skip("pagetest: Site.NewPasswordlessAccount is nil, the last method rule is not checked")
	}
}

// randomHex returns a fresh value for an issuer or a subject, so no check
// reads an identity of another.
func randomHex(t *testing.T) string {
	t.Helper()

	var raw [12]byte
	if _, err := rand.Read(raw[:]); err != nil {
		t.Fatalf("pagetest: rand: %v", err)
	}

	return hex.EncodeToString(raw[:])
}

// linkNew links a fresh identity to the account and returns its subject.
func linkNew(t *testing.T, links page.OIDCLinks, issuer, accountID string) string {
	t.Helper()

	subject := "subject-" + randomHex(t)

	if ok, err := links.Link(t.Context(), accountID, issuer, subject); err != nil || !ok {
		t.Fatalf("pagetest: Link = %v %v, want linked", ok, err)
	}

	return subject
}

// handlesOf returns the handles of the identities of the account.
func handlesOf(t *testing.T, ids page.OIDCIdentities, accountID string) []string {
	t.Helper()

	list, err := ids.Identities(t.Context(), accountID)
	if err != nil {
		t.Fatalf("Identities = %v, want the list", err)
	}

	out := make([]string, 0, len(list))
	for _, item := range list {
		out = append(out, item.ID)
	}

	return out
}

// Identities lists the links of one account, each with a handle that is its
// own and carries no subject.
func checkIdentitiesList(t *testing.T, s Site) {
	links, ids := needIdentities(t, s)
	ctx := t.Context()
	issuer := "https://" + randomHex(t) + ".example.test"

	a, b, empty := s.NewAccount(t).Identity, s.NewAccount(t).Identity, s.NewAccount(t).Identity

	subjectOne := linkNew(t, links, issuer, a.ID)
	subjectTwo := linkNew(t, links, issuer, a.ID)
	linkNew(t, links, issuer, b.ID)

	list, err := ids.Identities(ctx, a.ID)
	if err != nil {
		t.Fatalf("Identities = %v, want the list", err)
	}

	if len(list) != 2 {
		t.Fatalf("Identities of an account with two links = %d entries, want 2", len(list))
	}

	if list[0].ID == "" || list[0].ID == list[1].ID {
		t.Errorf("handles %q and %q must be set and differ", list[0].ID, list[1].ID)
	}

	for _, item := range list {
		if item.Issuer != issuer {
			t.Errorf("an identity reports issuer %q, want the one it was linked with", item.Issuer)
		}

		for _, subject := range []string{subjectOne, subjectTwo} {
			if strings.Contains(item.ID, subject) {
				t.Error("a handle holds the subject of its identity")
			}
		}

		if len(item.ID) > 128 {
			t.Errorf("a handle is %d bytes, the page accepts 128", len(item.ID))
		}
	}

	other, err := ids.Identities(ctx, b.ID)
	if err != nil || len(other) != 1 {
		t.Errorf("Identities of the other account = %d entries and %v, want its one link", len(other), err)
	}

	for _, item := range other {
		if slices.Contains(handlesOf(t, ids, a.ID), item.ID) {
			t.Error("a handle of another account shows in this account's list")
		}
	}

	none, err := ids.Identities(ctx, empty.ID)
	if err != nil || len(none) != 0 {
		t.Errorf("Identities of an account without a link = %d entries and %v, want an empty list and no error", len(none), err)
	}
}

// Unlink removes the one link its handle names, for the account that holds it
// and for no other.
func checkUnlinkRemovesOne(t *testing.T, s Site) {
	links, ids := needIdentities(t, s)
	ctx := t.Context()
	issuer := "https://" + randomHex(t) + ".example.test"

	a, b := s.NewAccount(t).Identity, s.NewAccount(t).Identity

	linkNew(t, links, issuer, a.ID)
	linkNew(t, links, issuer, a.ID)
	linkNew(t, links, issuer, b.ID)

	mine := handlesOf(t, ids, a.ID)
	theirs := handlesOf(t, ids, b.ID)

	if len(mine) != 2 || len(theirs) != 1 {
		t.Fatalf("setup: %d and %d links, want 2 and 1", len(mine), len(theirs))
	}

	// Another account's handle and an unknown one are the same refusal, and
	// change nothing.
	for name, handle := range map[string]string{"another account's handle": theirs[0], "an unknown handle": "no-such-" + randomHex(t)} {
		if err := ids.Unlink(ctx, a.ID, handle); !errors.Is(err, page.ErrNotFound) {
			t.Errorf("Unlink with %s = %v, want ErrNotFound", name, err)
		}
	}

	if got := handlesOf(t, ids, b.ID); !slices.Equal(got, theirs) {
		t.Error("an unlink with the handle of another account removed that account's link")
	}

	if err := ids.Unlink(ctx, a.ID, mine[0]); err != nil {
		t.Fatalf("Unlink of a held identity = %v, want nil", err)
	}

	if got := handlesOf(t, ids, a.ID); !slices.Equal(got, []string{mine[1]}) {
		t.Errorf("handles after the unlink = %v, want only %q", got, mine[1])
	}

	if err := ids.Unlink(ctx, a.ID, mine[0]); !errors.Is(err, page.ErrNotFound) {
		t.Errorf("a repeated Unlink = %v, want ErrNotFound", err)
	}

	// An account with a password may remove its last link.
	if err := ids.Unlink(ctx, a.ID, mine[1]); err != nil {
		t.Errorf("Unlink of the last link of an account with a password = %v, want nil", err)
	}

	if got := handlesOf(t, ids, a.ID); len(got) != 0 {
		t.Errorf("handles after both unlinks = %v, want none", got)
	}
}

// An account without a password keeps its last link.
func checkUnlinkKeepsTheLastMethod(t *testing.T, s Site) {
	links, ids := needIdentities(t, s)
	needPasswordless(t, s)

	ctx := t.Context()
	issuer := "https://" + randomHex(t) + ".example.test"
	bare := s.NewPasswordlessAccount(t)

	linkNew(t, links, issuer, bare.ID)

	only := handlesOf(t, ids, bare.ID)
	if len(only) != 1 {
		t.Fatalf("setup: %d links, want 1", len(only))
	}

	if err := ids.Unlink(ctx, bare.ID, only[0]); !errors.Is(err, page.ErrLastMethod) {
		t.Fatalf("Unlink of the only method = %v, want ErrLastMethod", err)
	}

	if got := handlesOf(t, ids, bare.ID); !slices.Equal(got, only) {
		t.Errorf("handles after the refusal = %v, want %v", got, only)
	}

	// With a second link the first may go, and then the second is the last.
	linkNew(t, links, issuer, bare.ID)

	both := handlesOf(t, ids, bare.ID)
	if len(both) != 2 {
		t.Fatalf("setup: %d links, want 2", len(both))
	}

	if err := ids.Unlink(ctx, bare.ID, both[0]); err != nil {
		t.Fatalf("Unlink with a second method left = %v, want nil", err)
	}

	if err := ids.Unlink(ctx, bare.ID, both[1]); !errors.Is(err, page.ErrLastMethod) {
		t.Errorf("Unlink of the method left = %v, want ErrLastMethod", err)
	}

	// The refusal names the rule before the handle: an unknown handle of a
	// passwordless account is still not found.
	if err := ids.Unlink(ctx, bare.ID, "no-such-"+randomHex(t)); !errors.Is(err, page.ErrNotFound) {
		t.Errorf("Unlink of an unknown handle = %v, want ErrNotFound", err)
	}
}

// The check of the last method and the removal are one atomic step: two unlinks
// that race for the last two methods of a passwordless account never both stand.
func checkConcurrentUnlinks(t *testing.T, s Site) {
	links, ids := needIdentities(t, s)
	needPasswordless(t, s)

	ctx := t.Context()
	issuer := "https://" + randomHex(t) + ".example.test"

	for round := range 20 {
		bare := s.NewPasswordlessAccount(t)

		linkNew(t, links, issuer, bare.ID)
		linkNew(t, links, issuer, bare.ID)

		handles := handlesOf(t, ids, bare.ID)
		if len(handles) != 2 {
			t.Fatalf("round %d: setup has %d links, want 2", round, len(handles))
		}

		results := make([]error, len(handles))
		start := make(chan struct{})

		var wg sync.WaitGroup

		for i, handle := range handles {
			wg.Add(1)

			go func() {
				defer wg.Done()

				<-start

				results[i] = ids.Unlink(ctx, bare.ID, handle)
			}()
		}

		close(start)
		wg.Wait()

		var stood, refused int

		for _, err := range results {
			switch {
			case err == nil:
				stood++
			case errors.Is(err, page.ErrLastMethod):
				refused++
			default:
				t.Fatalf("round %d: Unlink = %v, want nil or ErrLastMethod", round, err)
			}
		}

		if left := handlesOf(t, ids, bare.ID); stood != 1 || refused != 1 || len(left) != 1 {
			t.Fatalf("round %d: %d unlinks stood, %d were refused and %d links are left, want 1, 1 and 1",
				round, stood, refused, len(left))
		}
	}
}

// identityChecks are the checks of the identity list and unlink, run for a
// site that sets Config.OIDC.Identities.
var identityChecks = []struct {
	name string
	run  func(*testing.T, Site)
}{
	{"OIDCIdentities/ListsTheLinksOfOneAccount", checkIdentitiesList},
	{"OIDCIdentities/UnlinkRemovesOnlyItsOwnLink", checkUnlinkRemovesOne},
	{"OIDCIdentities/UnlinkKeepsTheLastMethod", checkUnlinkKeepsTheLastMethod},
	{"OIDCIdentities/ConcurrentUnlinksKeepOneMethod", checkConcurrentUnlinks},
}
