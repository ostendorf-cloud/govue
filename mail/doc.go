// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

// Package mail submits plain text mail over SMTP and builds the message so a
// visitor's input can never become a header.
//
// Build and SMTP.Send refuse a message instead of repairing it. CR, LF, NUL
// and every other control character in any header value or address is an
// error that wraps ErrInvalid and names the field, never the value. An
// address must be one plain ASCII mailbox: no list, no group (also not a
// group of one member), no quoted local part, a local part of at most
// MaxLocalPartBytes. Unicode format characters (bidi controls, tags, the soft
// hyphen, the BOM) are refused in names, the subject and extra headers, and
// the error names the field. The zero width non joiner and joiner (U+200C,
// U+200D) are allowed, because Persian, Indic and emoji sequences need them. An encoded word in a display name is
// decoded first and the result is checked. Non ASCII subjects, display names
// and extra header values become RFC 2047 words folded so that no line passes
// 78 bytes where the header name allows it and never 998. A literal "=?" in
// a subject, name or header value is encoded too, so a sender cannot present
// a forged encoded word. The body is UTF-8 in quoted-printable. Message-ID
// is random and on the sender's domain, Date is UTC. Sizes are limited, see
// MaxSubjectBytes and MaxBodyBytes, and non ASCII text grows to about three
// times its size once encoded. A visitor's address goes in Message.ReplyTo,
// never in From.
//
// MailboxKey folds the spellings of one mailbox into one key, to recognise a
// second sign up with a variant of an address. The key is for comparing and
// counting only: a message goes to the address as given, and Build never
// folds. The key is the address in lower case. For the domains below, a "+tag"
// at the end of the local part and every dot of the local part are removed as
// well. Every other domain keeps its local part, because the same spelling can
// be two mailboxes at another provider. The list and its sources:
//
//   - gmail.com, dots: Gmail Help article 7436150,
//     https://support.google.com/mail/answer/7436150, "Emails sent to any
//     dotted version of your address will only go to you".
//   - gmail.com, plus tags: Gmail Help article 12096, section "Use Gmail
//     aliases", https://support.google.com/mail/answer/12096.
//
// googlemail.com is not on the list, and neither is a Google Workspace domain
// on its own name, where dots change the address. No other provider is
// covered either: Outlook, Yahoo, iCloud, Fastmail and every domain with its
// own mail server keep dots and "+tag" as typed, so their variants count as
// separate mailboxes. For them the bound per inbox is the process ceiling, and
// it is one bound for every flow only when the flows share one ceiling, see
// NewCeiling. A provider joins the list with a source for each rule it folds.
//
// Limits is the one set of limits and timeouts of every flow that sends mail
// (the packages contact, optin and account/page). A zero field is the
// default, a value out of range is refused, and the limits are per process,
// so several replicas multiply the budgets. LoadLimits reads one environment
// variable per limit:
//
//	Limit                 Variable                      Default  Range
//	AddressSends          MAIL_ADDRESS_SENDS            3        1 to 100
//	ProcessSendsPerHour   MAIL_PROCESS_SENDS_PER_HOUR   50       1 to 100000
//	ClientRequests        MAIL_CLIENT_REQUESTS          5        1 to 1000
//	ClientWindow          MAIL_CLIENT_WINDOW            10m      1s to 24h
//	DialTimeout           MAIL_DIAL_TIMEOUT             5s       1s to 1m
//	SendTimeout           MAIL_SEND_TIMEOUT             10s      1s to 5m
//
// AddressSends counts per MailboxKey, over the period of the flow: the
// waitlist counts over the pending period, the mail change of the account
// page per hour. ClientRequests and ClientWindow are the per client budget of
// a request that starts a mail. DialTimeout may not exceed SendTimeout. LoadLimits
// returns every refused variable at once, by name and never with its value.
//
// An app adopts the set in five steps. Call LoadLimits once at startup. Pass
// the result as Limits to contact.Config, optin.Config and account/page.Config.
// Call NewCeiling once with it and pass the one limiter it returns as
// MailLimiter to each of those configs. Call Config.WithLimits on the SMTP
// config before NewSMTP, so the dial and send timeouts apply to the transport.
// An explicit limiter or timeout field of a flow still wins over Limits, so an
// app can move one flow at a time. LoadConfig does not read the MAIL_
// variables.
//
// ProcessSendsPerHour is the size of the process ceiling. A Limits is a value
// and holds no counter, so the counter is the limiter NewCeiling makes, and
// the flows that take that one limiter spend one budget. Every flow counts
// under CeilingKey, the one key of that limiter. A flow built without it
// counts a ceiling of its own of the same size, so three flows then allow
// three times the limit.
//
// SMTP connects to one submission server. By default it requires STARTTLS
// (port 587) and refuses a server without it before any credential leaves.
// ImplicitTLS (port 465) is an option, Plain is for a local test sink and
// takes no credentials. TLS is at least 1.2 and the certificate must name
// Config.Host, which is a bare host name or IPv4 address: no port, path, white
// space or colon, so an IPv6 literal is refused.
// AUTH PLAIN or LOGIN is used only inside TLS. Config.Timeout and the
// context end one deadline that covers the dial and the whole conversation,
// also for a custom DialContext, so a Send never takes longer than the
// timeout. A context error is always in the chain of the error, so
// errors.Is(err, context.DeadlineExceeded) and context.Canceled hold. There
// are no retries, so a message is never sent twice by this package. An
// *Error carries the server's reply for the operator's log, with the
// password and its base64 forms removed. It never goes to a client.
//
// What a consumer's privacy text can quote:
//
//   - The package stores nothing, sets no cookie and keeps no connection
//     between sends.
//   - The only network destination is the configured SMTP server.
//   - The message holds what the consumer puts in it, and nothing about the
//     visitor is added: no client IP, no user agent, no X-Mailer.
//   - EHLO sends Config.HeloName, "localhost" by default, never the host
//     name of the machine.
//   - No log line is written. Error text carries a stage and a reply code,
//     never an address, a name, the body or the password.
//
// The package imports envconf of this module and the standard library only.
package mail
