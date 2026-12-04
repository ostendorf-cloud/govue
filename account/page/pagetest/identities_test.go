// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package pagetest_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/ostendorf-cloud/govue/account/page"
)

// loginStub is an [oidc.LoginStore] that keeps nothing. The identity checks
// never reach the handlers, the config only has to be valid.
type loginStub struct{}

func (loginStub) SetLoginCookie(http.ResponseWriter, any) error { return nil }

func (loginStub) ReadLoginCookie(http.ResponseWriter, *http.Request, any) error {
	return errors.New("no cookie")
}

func (loginStub) ClearLoginCookie(http.ResponseWriter) {}

// identityFaults break one rule of the identity contract on the memory
// adapter. The zero value keeps every rule.
type identityFaults struct {
	// unlinkNotAtomic reads the count of the methods and removes the link in two
	// separate steps, with a pause between them for a second caller.
	unlinkNotAtomic bool
	// unlinkIgnoresOwner removes the link of any account that the handle names.
	unlinkIgnoresOwner bool
	// unlinkIgnoresLastMethod never refuses the last method.
	unlinkIgnoresLastMethod bool
	// handleIsSubject makes the handle the subject of the identity.
	handleIsSubject bool
}

// memoryIdentities is the [page.OIDCLinks] and [page.OIDCIdentities] of the
// memory site. passwordless stands for the read of the password hash that a
// SQL adapter does in the same transaction as the removal.
type memoryIdentities struct {
	f identityFaults

	mu           sync.Mutex
	links        map[string]memoryLink
	passwordless map[string]bool
	issued       int
}

type memoryLink struct {
	account, issuer, subject, handle string
}

func newMemoryIdentities(f identityFaults) *memoryIdentities {
	return &memoryIdentities{f: f, links: map[string]memoryLink{}, passwordless: map[string]bool{}}
}

func (m *memoryIdentities) markPasswordless(id string) {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.passwordless[id] = true
}

func (m *memoryIdentities) Linked(_ context.Context, id string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	for _, l := range m.links {
		if l.account == id {
			return true, nil
		}
	}

	return false, nil
}

func (m *memoryIdentities) Link(_ context.Context, id, issuer, subject string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	key := issuer + "\x00" + subject
	if held, ok := m.links[key]; ok {
		return held.account == id, nil
	}

	m.issued++

	handle := fmt.Sprintf("handle-%d", m.issued)
	if m.f.handleIsSubject {
		handle = subject
	}

	m.links[key] = memoryLink{account: id, issuer: issuer, subject: subject, handle: handle}

	return true, nil
}

func (m *memoryIdentities) Identities(_ context.Context, id string) ([]page.OIDCIdentity, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	out := []page.OIDCIdentity{}

	for _, l := range m.links {
		if l.account == id {
			out = append(out, page.OIDCIdentity{ID: l.handle, Issuer: l.issuer})
		}
	}

	return out, nil
}

func (m *memoryIdentities) Unlink(_ context.Context, id, handle string) error {
	m.mu.Lock()

	var (
		key  string
		held int
	)

	for k, l := range m.links {
		if l.handle == handle && (l.account == id || m.f.unlinkIgnoresOwner) {
			key = k
		}

		if l.account == id {
			held++
		}
	}

	if key == "" {
		m.mu.Unlock()

		return page.ErrNotFound
	}

	if m.passwordless[id] && held == 1 && !m.f.unlinkIgnoresLastMethod {
		m.mu.Unlock()

		return page.ErrLastMethod
	}

	if m.f.unlinkNotAtomic {
		// The check ran under the lock, the removal runs under a later one,
		// and a second caller gets in between. The pause is bounded, so a
		// lone caller is not stuck.
		m.mu.Unlock()
		time.Sleep(20 * time.Millisecond)
		m.mu.Lock()
	}

	delete(m.links, key)
	m.mu.Unlock()

	return nil
}
