// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

// Package origin holds the one rule for what counts as a web origin,
// scheme://host[:port]. language.LegalConfig.Origin and the origin list of
// mcpauth both apply it, and legalOrigin in web/src/i18n/legal.ts accepts and
// refuses the same inputs. A second copy would drift from the TypeScript one.
package origin

import (
	"net/netip"
	"net/url"
	"strconv"
	"strings"
)

// Error says why a value is not an origin. Its text never holds the value,
// because a pasted value can carry a credential.
type Error string

// Error returns the reason.
func (e Error) Error() string { return string(e) }

// Normalize returns raw as scheme://host[:port] in lower case with no
// trailing slash. It applies the rules of envconf.Loader.URL, and a path is
// refused as well, since a target is built as origin + a path. A port outside
// 1 to 65535 is refused. No error carries the value.
func Normalize(raw string) (string, error) {
	u, err := url.Parse(raw)
	switch {
	case err != nil:
		return "", Error("Origin must be a valid URL (the value is not shown)")
	case u.Scheme != "http" && u.Scheme != "https":
		return "", Error("Origin must start with http:// or https:// (the value is not shown)")
	case u.Host == "" || u.Hostname() == "":
		return "", Error("Origin must contain a host (the value is not shown)")
	case u.User != nil:
		return "", Error("Origin must not contain credentials")
	case u.RawQuery != "" || u.Fragment != "" || u.ForceQuery || strings.Contains(raw, "#"):
		return "", Error("Origin must not contain a query or a fragment (the value is not shown)")
	case strings.TrimSuffix(u.EscapedPath(), "/") != "" || u.Opaque != "":
		return "", Error("Origin must not contain a path (the value is not shown)")
	case !plainHost(u.Host):
		return "", Error("Origin must hold an ASCII host and a numeric port (the value is not shown)")
	case !validPort(u.Port()):
		return "", Error("Origin port must be between 1 and 65535 (the value is not shown)")
	case !validHostname(u.Hostname(), strings.HasPrefix(u.Host, "[")):
		return "", Error("Origin must hold a valid host name or IP address (the value is not shown)")
	}
	return u.Scheme + "://" + strings.ToLower(u.Host), nil
}

// validPort reports whether port is empty or a number from 1 to 65535. The
// parser has already refused anything but digits.
func validPort(port string) bool {
	if port == "" {
		return true
	}
	n, err := strconv.Atoi(port)
	return err == nil && n >= 1 && n <= 65535
}

// validHostname applies the host rules that the URL parser of a browser
// applies, so the Go side and legalOrigin in web/src/i18n/legal.ts accept the
// same values. A bracketed host must be an IPv6 address. Any other host holds
// none of the characters < > ^ | [ ], and when its last label is a number,
// such as 256.1.1.1 or 0x7f.1, it must be a dotted quad with decimal parts
// from 0 to 255 and no leading zero, a form that every parser reads the same
// way.
func validHostname(name string, bracketed bool) bool {
	if bracketed {
		addr, err := netip.ParseAddr(name)
		return err == nil && addr.Is6()
	}
	label := strings.TrimSuffix(name, ".")
	label = label[strings.LastIndex(label, ".")+1:]
	if isNumberLabel(label) {
		addr, err := netip.ParseAddr(name)
		return err == nil && addr.Is4()
	}
	return !strings.ContainsAny(name, "<>^|[]")
}

// isNumberLabel reports whether label is all decimal digits or a 0x prefix
// with hexadecimal digits, the labels that a browser reads as an IPv4 number.
func isNumberLabel(label string) bool {
	if label == "" {
		return false
	}
	digits := label
	isDigit := func(c rune) bool { return '0' <= c && c <= '9' }
	if len(label) >= 2 && label[0] == '0' && (label[1] == 'x' || label[1] == 'X') {
		digits = label[2:]
		isDigit = func(c rune) bool { return '0' <= c && c <= '9' || 'a' <= c|0x20 && c|0x20 <= 'f' }
	}
	return strings.IndexFunc(digits, func(c rune) bool { return !isDigit(c) }) < 0
}

// plainHost reports whether host is printable ASCII with no escape, no
// backslash and no empty port, so the value carries what was configured.
func plainHost(host string) bool {
	if strings.HasSuffix(host, ":") {
		return false
	}
	for i := 0; i < len(host); i++ {
		if c := host[i]; c <= 0x20 || c >= 0x7f || c == '\\' || c == '%' || c == '@' {
			return false
		}
	}
	return true
}
