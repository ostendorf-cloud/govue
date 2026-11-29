// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package mcpauth

import (
	"context"
	"errors"
	"fmt"
)

// AuditEntry is one change a token made. It holds no secret and no hash,
// because the guard never has them after the mint.
type AuditEntry struct {
	// TokenID and Owner name the token and the account it acts as.
	TokenID string
	Owner   string
	// Action names what the change did, such as "create_edge". The product
	// owns the names.
	Action string
	// Subject is the id of what the action created or changed.
	Subject string
}

// Recorder is the product's append-only audit table. Record must write in the
// transaction that ctx carries, the transaction of the change it describes,
// so the two commit or roll back together. An error from Record must reach the
// change, which then rolls back: a change that cannot be recorded does not
// happen.
type Recorder interface {
	Record(ctx context.Context, e AuditEntry) error
}

// errNoRecorder fails every change of a guard wired without a recorder,
// because a change nobody can account for must not happen.
var errNoRecorder = errors.New("mcpauth: no audit recorder")

// Audit returns the hook a product's change calls after its write succeeded,
// inside its transaction, with the action and the id of the subject. The hook
// records an entry that names t and returns the error of rec unchanged, so
// the product returns it from the transaction and the change rolls back.
//
// A nil rec gives a hook that always fails. An audit that silently does
// nothing is worse than a change that is refused. A token with no ID or no
// Owner, such as the zero Token, gives a hook that fails with ErrInvalid:
// an entry that names nobody accounts for nothing.
func Audit(rec Recorder, t Token) func(ctx context.Context, action, subject string) error {
	return func(ctx context.Context, action, subject string) error {
		if rec == nil {
			return errNoRecorder
		}
		if t.ID == "" || t.Owner == "" {
			return fmt.Errorf("mcpauth: audit: %w", ErrInvalid)
		}
		return rec.Record(ctx, AuditEntry{TokenID: t.ID, Owner: t.Owner, Action: action, Subject: subject})
	}
}
