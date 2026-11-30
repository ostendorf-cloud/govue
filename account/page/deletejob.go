// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package page

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"
)

// deleteBatch is how many accounts one claim asks for.
const deleteBatch = 100

// RunDeletions removes the accounts whose grace period has ended. It is one
// shot, for an external cron: the site writes a small program that opens its
// store, calls RunDeletions once and exits, and its own chart holds the
// CronJob. govue ships no binary and RunDeletions starts no goroutine and no
// ticker. It returns the number of accounts it removed and the failures joined,
// so the program can exit non zero.
//
// A run claims the due accounts through [Store.ClaimDeletions] in batches of
// 100 and ends when a claim returns no id it has not handled yet. It returns 0
// and a nil error when nothing is due. The run keeps a set of the ids it
// handled, so each id is handled once per run: a claim can return a failed id
// again when a long run outlasts the lease, and the run skips it. The failed
// account waits for the next run.
//
// Per account it calls [JobConfig.DeleteData] and then [Store.DeleteAccount].
// The data goes first, so a failure leaves the account queued as the handle of
// a later run. A failure is logged by type, never with the text of its cause,
// and the run goes on with the next account. A [Store.DeleteAccount] that
// answers [ErrNotFound] found nothing to do, since the account is no longer
// queued and due: it is neither a removal nor a failure.
//
// The run is idempotent and safe when two runs overlap: the claim hides an
// account from the other run, [JobConfig.DeleteData] must tolerate a repeat,
// and [Store.DeleteAccount] acts once. An ended ctx stops the run before the
// next account and joins its error.
func RunDeletions(ctx context.Context, cfg JobConfig) (removed int, err error) {
	return runDeletions(ctx, cfg, time.Now)
}

// runDeletions is RunDeletions with the clock a test moves.
func runDeletions(ctx context.Context, cfg JobConfig, now func() time.Time) (removed int, err error) {
	if list := cfg.validate(); len(list) > 0 {
		errs := make([]error, len(list))
		for i, text := range list {
			errs[i] = errors.New(text)
		}

		return 0, fmt.Errorf("page: invalid job config: %w", errors.Join(errs...))
	}

	lease := cfg.Lease
	if lease == 0 {
		lease = DefaultDeleteLease
	}

	logger := cfg.Logger
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}

	var (
		handled = map[string]struct{}{}
		errs    []error
	)

	for {
		if err := ctx.Err(); err != nil {
			errs = append(errs, fmt.Errorf("page: run deletions: %w", err))

			break
		}

		ids, err := cfg.Store.ClaimDeletions(ctx, now(), deleteBatch, lease)
		if err != nil {
			cause := typeCause("claim", err)
			logger.ErrorContext(ctx, "page: deletion run stopped", "error", cause.Error())
			errs = append(errs, fmt.Errorf("page: claim deletions: %w", cause))

			break
		}

		fresh := 0

		for _, id := range ids {
			if _, seen := handled[id]; seen {
				continue
			}

			handled[id] = struct{}{}
			fresh++

			if err := ctx.Err(); err != nil {
				errs = append(errs, fmt.Errorf("page: run deletions: %w", err))

				return removed, errors.Join(errs...)
			}

			done, cause := removeOne(ctx, cfg, id, now())
			if cause != nil {
				logger.ErrorContext(ctx, "page: account deletion failed, it stays queued", "error", cause.Error())
				errs = append(errs, fmt.Errorf("page: delete account: %w", cause))

				continue
			}

			if done {
				removed++
			}
		}

		if fresh == 0 {
			break
		}
	}

	return removed, errors.Join(errs...)
}

// removeOne removes the data and then the account. It returns done false and no
// error for an account that is not queued and due any more. A panic of the
// site's code is a failure like any other, and the cause carries the type of
// the error or of the panic value only.
func removeOne(ctx context.Context, cfg JobConfig, id string, at time.Time) (done bool, cause error) {
	var err error

	if cause := guard("DeleteData", func() { err = cfg.DeleteData(ctx, id) }); cause != nil {
		return false, cause
	}

	if err != nil {
		return false, typeCause("DeleteData", err)
	}

	if cause := guard("DeleteAccount", func() { err = cfg.Store.DeleteAccount(ctx, id, at) }); cause != nil {
		return false, cause
	}

	switch {
	case err == nil:
		return true, nil
	case errors.Is(err, ErrNotFound):
		return false, nil
	default:
		return false, typeCause("DeleteAccount", err)
	}
}
