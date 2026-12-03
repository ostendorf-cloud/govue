// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/ostendorf-cloud/govue/account"
	"github.com/ostendorf-cloud/govue/account/accounttest"
	"github.com/ostendorf-cloud/govue/account/page"
)

// A rename and the deletion of the same account that run at the same time must
// finish. The deletion holds the lock of the queue and takes the lock of the
// logins, so a rename that holds the lock of the logins while it asks the queue
// takes the two in the opposite order and both wait for ever.
func TestRenamedLoginsRenameDuringDeletion(t *testing.T) {
	t.Parallel()

	const accounts = 200

	store := newRenamedLogins(accounttest.NewMemoryStore(accounttest.MemoryConfig{}))
	ctx := t.Context()
	past := time.Now().Add(-time.Minute)

	ids := make([]string, accounts)

	for i := range ids {
		rec, err := store.Create(ctx, account.Record{Login: fmt.Sprintf("user-%d@example.test", i)})
		if err != nil {
			t.Fatalf("Create %d: %v", i, err)
		}

		if _, _, err := store.deletions.QueueDeletion(ctx, rec.ID, page.TokenHash{byte(i), byte(i >> 8)}, past); err != nil {
			t.Fatalf("QueueDeletion %d: %v", i, err)
		}

		ids[i] = rec.ID
	}

	var (
		wg       sync.WaitGroup
		start    = make(chan struct{})
		finished = make(chan struct{})
		failures = make(chan error, 2*accounts)
	)

	for i, id := range ids {
		wg.Add(2)

		go func() {
			defer wg.Done()
			<-start

			// A queued account keeps its login, so the rename is refused with a
			// conflict, or it ran first and the account was not queued yet.
			err := store.setLogin(id, fmt.Sprintf("user-%d@example.test", i), fmt.Sprintf("renamed-%d@example.test", i))
			if err != nil && !errors.Is(err, page.ErrConflict) {
				failures <- fmt.Errorf("setLogin %d: %w", i, err)
			}
		}()

		go func() {
			defer wg.Done()
			<-start

			if err := store.deletions.DeleteAccount(ctx, id, time.Now()); err != nil {
				failures <- fmt.Errorf("DeleteAccount %d: %w", i, err)
			}
		}()
	}

	go func() {
		wg.Wait()
		close(finished)
	}()

	close(start)

	select {
	case <-finished:
	case <-time.After(10 * time.Second):
		t.Fatal("a rename and a deletion of the same account did not finish, the locks are taken in opposite order")
	}

	close(failures)

	for err := range failures {
		t.Error(err)
	}

	for i, id := range ids {
		if store.queued(id) {
			t.Errorf("account %d is still queued after its deletion", i)
		}

		if _, ok := store.loginOf(id); ok {
			t.Errorf("account %d still holds a login after its deletion", i)
		}
	}
}
