// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package origin_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/ostendorf-cloud/govue/internal/origin"
)

// The full table of accepted and refused values lives in language's
// TestLegalConfig_Origin and in web/src/i18n/legal.test.ts, which pin this
// rule from both sides. These rows pin the package on its own.
func TestNormalize(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name    string
		raw     string
		want    string
		wantErr bool
	}{
		{name: "plain", raw: "https://example.com", want: "https://example.com"},
		{name: "trailing slash", raw: "https://example.com/", want: "https://example.com"},
		{name: "upper case", raw: "HTTPS://Example.COM:8443", want: "https://example.com:8443"},
		{name: "ipv6", raw: "http://[::1]:8080", want: "http://[::1]:8080"},
		{name: "empty", raw: "", wantErr: true},
		{name: "null", raw: "null", wantErr: true},
		{name: "other scheme", raw: "ftp://example.com", wantErr: true},
		{name: "credentials", raw: "https://user:secret-4711@example.com", wantErr: true},
		{name: "path", raw: "https://example.com/path", wantErr: true},
		{name: "query", raw: "https://example.com?x=1", wantErr: true},
		{name: "port zero", raw: "https://example.com:0", wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got, err := origin.Normalize(tc.raw)
			if tc.wantErr {
				var reason origin.Error
				if !errors.As(err, &reason) {
					t.Fatalf("Normalize(%q) error = %v, want an origin.Error", tc.raw, err)
				}
				if strings.Contains(err.Error(), "secret-4711") {
					t.Errorf("the error quotes the value: %v", err)
				}
				return
			}
			if err != nil || got != tc.want {
				t.Errorf("Normalize(%q) = %q, %v, want %q", tc.raw, got, err, tc.want)
			}
		})
	}
}
