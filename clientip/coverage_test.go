// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package clientip_test

import (
	"net/netip"
	"testing"

	"github.com/ostendorf-cloud/govue/clientip"
)

func TestCoversFamily(t *testing.T) {
	t.Parallel()

	prefixes := func(texts ...string) []netip.Prefix {
		out := make([]netip.Prefix, 0, len(texts))
		for _, text := range texts {
			out = append(out, netip.MustParsePrefix(text))
		}
		return out
	}

	for _, tc := range []struct {
		name     string
		prefixes []netip.Prefix
		wantV4   bool
		wantV6   bool
	}{
		{name: "no prefixes"},
		{name: "a narrow list", prefixes: prefixes("10.0.0.0/8", "fd00::/8")},
		{name: "a single IPv4 zero prefix", prefixes: prefixes("0.0.0.0/0"), wantV4: true},
		{name: "a single IPv6 zero prefix", prefixes: prefixes("::/0"), wantV6: true},
		{name: "two IPv4 halves", prefixes: prefixes("0.0.0.0/1", "128.0.0.0/1"), wantV4: true},
		{name: "two IPv6 halves", prefixes: prefixes("::/1", "8000::/1"), wantV6: true},
		{
			name:     "four IPv4 quarters in any order",
			prefixes: prefixes("192.0.0.0/2", "0.0.0.0/2", "128.0.0.0/2", "64.0.0.0/2"),
			wantV4:   true,
		},
		{
			name:     "a half and two quarters",
			prefixes: prefixes("0.0.0.0/1", "128.0.0.0/2", "192.0.0.0/2"),
			wantV4:   true,
		},
		{name: "two IPv4 quarters with a gap", prefixes: prefixes("0.0.0.0/2", "128.0.0.0/1")},
		{name: "one half of each family", prefixes: prefixes("0.0.0.0/1", "8000::/1")},
		{name: "a mapped prefix is IPv6", prefixes: prefixes("::ffff:0.0.0.0/96")},
		{name: "an unmasked prefix is masked", prefixes: prefixes("10.1.2.3/1", "200.1.2.3/1"), wantV4: true},
		{name: "an invalid prefix is skipped", prefixes: []netip.Prefix{{}, netip.MustParsePrefix("10.0.0.0/8")}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			if got := clientip.CoversFamily(tc.prefixes, true); got != tc.wantV4 {
				t.Errorf("CoversFamily(%v, v4) = %v, want %v", tc.prefixes, got, tc.wantV4)
			}
			if got := clientip.CoversFamily(tc.prefixes, false); got != tc.wantV6 {
				t.Errorf("CoversFamily(%v, v6) = %v, want %v", tc.prefixes, got, tc.wantV6)
			}
		})
	}
}
