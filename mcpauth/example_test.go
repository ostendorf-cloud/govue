// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package mcpauth_test

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"time"

	"github.com/ostendorf-cloud/govue/mcpauth"
	"github.com/ostendorf-cloud/govue/ratelimit"
)

// memoryStore is the smallest Store. A product writes the same three methods
// against its own table, scoped to the account the way its other queries are.
type memoryStore struct {
	byHash map[string]mcpauth.Token
}

func (s *memoryStore) Create(_ context.Context, t mcpauth.Token, hash []byte) (mcpauth.Token, error) {
	t.ID = fmt.Sprintf("tok-%d", len(s.byHash)+1)
	s.byHash[string(hash)] = t
	return t, nil
}

func (s *memoryStore) FindByHash(_ context.Context, hash []byte) (mcpauth.Token, error) {
	t, ok := s.byHash[string(hash)]
	if !ok {
		return mcpauth.Token{}, mcpauth.ErrNotFound
	}
	return t, nil
}

func (s *memoryStore) Revoke(_ context.Context, id string, at time.Time) error {
	for h, t := range s.byHash {
		if t.ID == id && t.RevokedAt == nil {
			t.RevokedAt = &at
			s.byHash[h] = t
			return nil
		}
	}
	return mcpauth.ErrNotFound
}

// The guard sits in front of the product's MCP handler. The handler reads the
// token, checks the scope it needs and answers for itself when it falls short.
func Example() {
	guard, err := mcpauth.New(mcpauth.Config{
		Store:          &memoryStore{byHash: map[string]mcpauth.Token{}},
		Logger:         slog.New(slog.DiscardHandler),
		Prefix:         "acme_",
		FailedAttempts: ratelimit.New(10, time.Minute, 10_000),
		MaxBodyBytes:   64 << 10,
		Origins:        []string{"https://app.example.com"},
	})
	if err != nil {
		panic(err)
	}

	// Shown once, to the person who minted it.
	secret, _, err := guard.Mint(context.Background(),
		mcpauth.Token{Owner: "user-1", Name: "laptop", Scope: "read"}, 30*24*time.Hour)
	if err != nil {
		panic(err)
	}

	handler := guard.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token, ok := mcpauth.FromContext(r.Context())
		if !ok {
			// Not behind the middleware: refuse instead of acting for nobody.
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if !guard.Allows(token, "write") {
			http.Error(w, "this token may not write", http.StatusForbidden)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))

	for _, authorization := range []string{"", "Bearer " + secret} {
		req := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/mcp", nil)
		if authorization != "" {
			req.Header.Set("Authorization", authorization)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		fmt.Println(rec.Code)
	}
	// Output:
	// 401
	// 403
}
