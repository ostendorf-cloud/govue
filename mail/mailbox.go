// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package mail

import "strings"

// folding is how one provider spells the same mailbox in several ways.
type folding struct {
	// plus drops a "+tag" at the end of the local part.
	plus bool
	// dots drops every dot of the local part.
	dots bool
}

// foldedProviders is the one list of domains whose spellings are folded. A
// domain is on it only with a source for each rule, and the list is
// documented in the package doc. Every other domain keeps its local part as
// written, because the same spelling can be two mailboxes at another
// provider. Keys are lower case.
//
// gmail.com: dots, source Gmail Help article 7436150
// (https://support.google.com/mail/answer/7436150), and plus tags, source the
// section "Use Gmail aliases" of Gmail Help article 12096
// (https://support.google.com/mail/answer/12096).
var foldedProviders = map[string]folding{
	"gmail.com": {plus: true, dots: true},
}

// MailboxKey returns the key of the mailbox of address, so that two spellings
// of one mailbox give one key. The key is for comparing and counting only. It
// is not an address, so a message is always sent to the address as the
// visitor gave it and never to the key.
//
// The key is the address in lower case. For a domain on the list in the
// package doc, a "+tag" at the end of the local part is removed and the dots
// of the local part are removed too. For every other domain the local part
// keeps its dots and its tag. Only the first "+" counts, and a local part that
// starts with "+" keeps its tag.
//
// The address is expected to be one bare mailbox that [Build] or the caller
// already validated. An input without a local part and a domain, or one that
// would fold to an empty local part, comes back in lower case and is not
// folded. Non ASCII input is lowered with Unicode rules and never folded
// unless its domain is on the list, which is ASCII.
func MailboxKey(address string) string {
	address = strings.ToLower(address)
	at := strings.LastIndexByte(address, '@')
	if at < 0 {
		return address
	}
	local, domain := address[:at], address[at+1:]
	rule, ok := foldedProviders[domain]
	if !ok {
		return address
	}
	folded := local
	if rule.plus {
		if plus := strings.IndexByte(folded, '+'); plus > 0 {
			folded = folded[:plus]
		}
	}
	if rule.dots {
		folded = strings.ReplaceAll(folded, ".", "")
	}
	if folded == "" {
		return address
	}
	return folded + "@" + domain
}
