// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package clientip

import "net/netip"

// bitNode is one node of a binary trie over the leading bits of an address. A
// node is full when a prefix ends here, or when both of its children are full.
type bitNode struct {
	child [2]*bitNode
	full  bool
}

// CoversFamily reports whether the union of prefixes holds every address of
// one family: IPv4 when v4 is true, IPv6 otherwise. A single /0 does, and so do
// two /1 prefixes that meet. An IPv4-mapped IPv6 prefix belongs to the IPv6
// family, as it does for netip. Invalid prefixes are skipped.
//
// ParseCIDRs refuses a list for which this is true. A caller that builds the
// prefixes itself, with no ParseCIDRs, runs the same check through this
// function.
func CoversFamily(prefixes []netip.Prefix, v4 bool) bool {
	root := &bitNode{}
	for _, p := range prefixes {
		if !p.IsValid() || p.Addr().Is4() != v4 {
			continue
		}
		insertPrefix(root, p.Masked())
	}
	return root.isFull()
}

func insertPrefix(root *bitNode, p netip.Prefix) {
	addr := p.Addr().AsSlice()
	n := root
	for i := 0; i < p.Bits(); i++ {
		if n.full {
			return
		}
		bit := (addr[i/8] >> (7 - uint(i%8))) & 1
		if n.child[bit] == nil {
			n.child[bit] = &bitNode{}
		}
		n = n.child[bit]
	}
	n.full = true
}

func (n *bitNode) isFull() bool {
	if n == nil {
		return false
	}
	if n.full {
		return true
	}
	return n.child[0].isFull() && n.child[1].isFull()
}
