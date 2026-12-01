// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package mcpauth

import (
	"bytes"
	"errors"
	"io"
	"net/http"

	"github.com/ostendorf-cloud/govue/api"
)

// bufferBody reads the body of r once, under limit bytes, and refuses what the
// guard does not pass on: a body over the cap gets 413 and a JSON-RPC array
// gets 400. It looks at the first byte after white space and nothing more, so
// it never parses the JSON and cannot read another method than the app's
// decoder does. Refusing an array here matters because one counted request
// would otherwise run every message in it.
//
// It returns a copy of r whose body holds the same bytes again, so the handler
// behind the guard reads it as if nothing had happened. The caller's request
// is left as it is. An empty body is not an array and passes: the MCP decoder
// of the app refuses it.
func bufferBody(w http.ResponseWriter, r *http.Request, limit int64) (*http.Request, *api.Error) {
	if r.ContentLength > limit {
		return nil, errBodyTooLarge()
	}
	var body []byte
	if r.Body != nil && r.Body != http.NoBody {
		var err error
		// The writer lets the server close the connection after a body over the
		// cap, instead of reading on to the end of it.
		body, err = io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
		if err != nil {
			var tooLarge *http.MaxBytesError
			if errors.As(err, &tooLarge) {
				return nil, errBodyTooLarge()
			}
			return nil, api.Invalid("the request body could not be read")
		}
	}
	if isArray(body) {
		return nil, api.Invalid("a JSON-RPC batch is not accepted, send one message per request")
	}

	next := r.WithContext(r.Context())
	next.Body = io.NopCloser(bytes.NewReader(body))
	next.ContentLength = int64(len(body))
	next.GetBody = nil
	return next, nil
}

// errBodyTooLarge is the 413 of a body over the cap. The message names no
// size, because the cap is the app's setting.
func errBodyTooLarge() *api.Error {
	return api.New(http.StatusRequestEntityTooLarge, api.CodeRequestTooLarge, "the request body is too large")
}

// isArray reports whether the first byte after JSON white space is "[".
func isArray(body []byte) bool {
	for _, c := range body {
		switch c {
		case ' ', '\t', '\n', '\r':
			continue
		default:
			return c == '['
		}
	}
	return false
}
