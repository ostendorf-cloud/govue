// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/ostendorf-cloud/govue/api"
	"github.com/ostendorf-cloud/govue/mcpauth"
	"github.com/ostendorf-cloud/govue/ratelimit"
)

const (
	// mcpPath is the one route of the MCP endpoint. It has no method in the
	// pattern: the guard answers every method but POST itself, so the answer
	// is the error shape of the api package and the access log carries "/mcp".
	mcpPath = "/mcp"

	// mcpMaxBody is the body cap of the endpoint. A JSON-RPC message of a tool
	// call is small, and the guard buffers the whole body once.
	mcpMaxBody = 64 << 10

	// mcpCallTimeout is the deadline of one call. It is below the write
	// timeout (30 seconds) of httpserver, so a handler that honours its
	// context ends before the answer can no longer be written.
	mcpCallTimeout = 10 * time.Second

	// mcpClientPer and mcpGlobalPer are the periods of the two budgets. The
	// bursts are settings, see config.
	mcpClientPer = time.Minute
	mcpGlobalPer = time.Minute

	// mcpMaxClients bounds the distinct clients the per client budget holds.
	mcpMaxClients = 100_000
)

// buildMCP wires the anonymous mode of mcpauth: an MCP endpoint with no
// account and no token, which a product with no sign in offers. The app sets
// every number, the guard has no default for any of them.
//
// The proxy setting is explicit. TRUSTED_PROXIES lists the proxies whose
// X-Forwarded-For the guard trusts. MCP_DIRECT=true says the example faces its
// clients itself. loadConfig refuses a start with neither, so a product behind
// a proxy that forgets to list it never gives every client one budget key.
//
// The guard gets no origins. The example wires no CORS for the endpoint, so a
// browser page could not read an answer anyway, and the guard still refuses a
// request that carries any Origin header with 403. A product that serves a
// browser client lists its origins here and wires CORS for the path.
func (a *app) buildMCP() error {
	cfg := mcpauth.AnonymousConfig{
		PerClient:      ratelimit.New(a.cfg.mcpClientBurst, mcpClientPer, mcpMaxClients),
		Global:         ratelimit.New(a.cfg.mcpGlobalBurst, mcpGlobalPer, 1),
		MaxBodyBytes:   mcpMaxBody,
		CallTimeout:    mcpCallTimeout,
		TrustedProxies: a.cfg.trustedProxies,
		Direct:         a.cfg.mcpDirect,
	}
	guard, err := mcpauth.NewAnonymous(cfg)
	if err != nil {
		return fmt.Errorf("example: mcp guard: %w", err)
	}
	a.mcp = guard
	return nil
}

// mountMCP registers the endpoint outside the route chain, like the contact
// routes: it reads no session and no cookie, and the session middleware would
// answer a stray Authorization header with 401. The guard checks the origin
// itself and has its own budgets, so the general rate limit stays out.
func (a *app) mountMCP(mux *http.ServeMux) {
	mux.Handle(mcpPath, a.mcp.Middleware(http.HandlerFunc(serveMCP)))
}

// rpcRequest is the part of a JSON-RPC message the stub reads. The guard has
// parsed none of it: that is the product's job, and a real product decodes
// into its MCP server.
type rpcRequest struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
}

// serveMCP is a stub of an MCP server. It answers "ping" and nothing else,
// because the protocol is the product's and not the example's. A stream or a
// subscription would be refused here too, since the guard does not know them.
func serveMCP(w http.ResponseWriter, r *http.Request) {
	var req rpcRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		api.WriteError(w, r, api.Invalid("the request is not a JSON-RPC message"))
		return
	}
	// The request context ends mcpCallTimeout after the guard let the call
	// through. A real tool passes it on to everything it waits for: the
	// deadline only works where the handler honours it.
	reply := map[string]any{"jsonrpc": "2.0", "id": req.ID}
	if req.Method == "ping" {
		reply["result"] = map[string]any{}
	} else {
		reply["error"] = map[string]any{"code": -32601, "message": "method not found"}
	}
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(reply); err != nil {
		// The client is gone, and the status is sent. Nothing else to do.
		return
	}
}
