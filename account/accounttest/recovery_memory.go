// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package accounttest

import (
	"context"
	"crypto/sha256"
	"sync"

	"github.com/ostendorf-cloud/govue/account"
)

// MemoryRecoveryStore is an [account.RecoveryStore] in memory, for tests of
// code built on the account package. One mutex guards every call, so a use
// matches and deletes as one step, the way a conditional DELETE does. It
// passes [RunRecovery].
//
// It is a test fake, not a production store: it keeps nothing across a
// restart.
type MemoryRecoveryStore struct {
	mu    sync.Mutex
	codes map[string]map[[sha256.Size]byte]struct{}
}

var _ account.RecoveryStore = (*MemoryRecoveryStore)(nil)

// NewMemoryRecoveryStore returns an empty MemoryRecoveryStore.
func NewMemoryRecoveryStore() *MemoryRecoveryStore {
	return &MemoryRecoveryStore{codes: map[string]map[[sha256.Size]byte]struct{}{}}
}

// ReplaceRecoveryCodes implements [account.RecoveryStore].
func (s *MemoryRecoveryStore) ReplaceRecoveryCodes(_ context.Context, accountID string, hashes [][sha256.Size]byte) error {
	set := make(map[[sha256.Size]byte]struct{}, len(hashes))
	for _, h := range hashes {
		set[h] = struct{}{}
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if len(set) == 0 {
		delete(s.codes, accountID)

		return nil
	}
	s.codes[accountID] = set

	return nil
}

// UseRecoveryCode implements [account.RecoveryStore].
func (s *MemoryRecoveryStore) UseRecoveryCode(_ context.Context, accountID string, hash [sha256.Size]byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	set := s.codes[accountID]
	if _, ok := set[hash]; !ok {
		return account.ErrNotFound
	}
	delete(set, hash)

	return nil
}

// RecoveryCodesLeft implements [account.RecoveryStore].
func (s *MemoryRecoveryStore) RecoveryCodesLeft(_ context.Context, accountID string) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return len(s.codes[accountID]), nil
}
