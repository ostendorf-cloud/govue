// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/ostendorf-cloud/govue/account"
	"github.com/ostendorf-cloud/govue/account/page"
)

// errPageStore is what the example's page store answers. The routes that call
// the store are not mounted here, so nothing reaches it.
var errPageStore = errors.New("example: the account page store has no tables")

// pageStore is a [page.Store] with no tables behind it. The page requires
// one, and the info route reads none of it. A product writes an adapter over
// its own accounts table, see the package doc of account/page for the schema.
type pageStore struct{}

func (pageStore) LoginTaken(context.Context, string) (bool, error) { return false, errPageStore }

func (pageStore) SetLogin(context.Context, string, string, string) error { return errPageStore }

func (pageStore) QueueDeletion(context.Context, string, page.TokenHash, time.Time) (bool, time.Time, error) {
	return false, time.Time{}, errPageStore
}

func (pageStore) ClearDeletion(context.Context, page.TokenHash, time.Time) (string, error) {
	return "", errPageStore
}

func (pageStore) ClaimDeletions(context.Context, time.Time, int, time.Duration) ([]string, error) {
	return nil, errPageStore
}

func (pageStore) DeleteAccount(context.Context, string, time.Time) error { return errPageStore }

// buildAccountPage wires the account page over the same service as the account
// handlers. It takes the one limiter value that ChangePassword was built with,
// so a wrong password on the password route spends the budget the page counts
// under the same key.
func (a *app) buildAccountPage(service *account.Service) error {
	handlers, err := page.New(page.Config{
		Accounts:        service,
		Store:           pageStore{},
		CurrentIdentity: a.currentIdentity,
		AccountLimiter:  a.accountLimiter,
		Logger:          a.logger,
		TrustedOrigins:  a.cfg.allowedOrigins,
		Password:        true,
	})
	if err != nil {
		return fmt.Errorf("example: account page: %w", err)
	}
	a.accountPage = handlers

	return nil
}

// mountAccountPage registers the routes of the account page, behind the
// session chain like the other routes of a signed in account.
func (a *app) mountAccountPage(mux *http.ServeMux, route func(http.Handler) http.Handler) {
	mux.Handle("GET "+accountPrefix+"/info", route(a.accountPage.Info()))
}
