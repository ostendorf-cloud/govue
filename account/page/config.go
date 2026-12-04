// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package page

import (
	"context"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/ostendorf-cloud/govue/account"
	"github.com/ostendorf-cloud/govue/mail"
	"github.com/ostendorf-cloud/govue/oidc"
	"github.com/ostendorf-cloud/govue/ratelimit"
)

const (
	// DefaultDeleteGrace is the wait between the request of a deletion and its
	// due time, when [Config.DeleteGrace] is zero.
	DefaultDeleteGrace = 7 * 24 * time.Hour

	// minDeleteGrace is the shortest grace a site may set. A shorter one
	// leaves the person no time to read the notice.
	minDeleteGrace = time.Hour

	// DefaultDeleteLease is how long a claimed account stays hidden from other
	// runs, when [JobConfig.Lease] is zero.
	DefaultDeleteLease = 15 * time.Minute

	// minDeleteLease is the shortest lease a run may set. A shorter one lets a
	// second run claim an account while the first still works on it.
	minDeleteLease = time.Minute
)

// Config configures [New]. A control is on when its marker field is set:
// Password, Pending, DeleteData or OIDC. A control that is on and lacks a
// field it needs is an error from New, never a silent off.
type Config struct {
	// Accounts, Store and CurrentIdentity are required by every control.
	Accounts        *account.Service
	Store           Store
	CurrentIdentity func(r *http.Request) (account.Identity, bool, error)

	// AccountLimiter is the wrong password budget. Nil: [DefaultAccountLimiter],
	// private to the page. Sharing the budget with the password change needs
	// the site to pass one value to this field and to
	// [account.HandlerConfig.AccountLimiter].
	AccountLimiter *ratelimit.Limiter

	// Logger receives the failures the handlers log by type. Nil: a logger
	// that discards.
	Logger *slog.Logger

	// TrustedOrigins are the cross origin callers every route accepts. Nil:
	// the same origin only, as [account.HandlerConfig].
	TrustedOrigins []string

	// MaxBodyBytes limits a request body. Zero: [account.DefaultMaxBodyBytes].
	MaxBodyBytes int64

	// Normalize runs before every login lookup and write. Nil: the login as
	// given.
	Normalize func(login string) string

	// Password turns the password form on. Off, info says password false.
	Password bool

	// Sender and From are shared by the mail change and the deletion. From is
	// required with Sender.
	Sender mail.Sender
	From   string

	// Pending turns the mail change on.
	Pending PendingStore

	// ConfirmURL is the site's confirm page. The package appends ?token=.
	ConfirmURL string

	// Limits is the shared set of mail limits. A zero field takes its
	// default, see [mail.DefaultLimits]. It sets MailLimiter (ProcessSendsPerHour),
	// MailboxLimiter (AddressSends per hour) and the timeout of one send
	// (SendTimeout). A value out of range is an error from [New]. The per
	// client request limit stays in the site's chain.
	Limits mail.Limits

	// MailLimiter is the global ceiling of the mail change, never refunded.
	// It counts under one key, [mail.CeilingKey], so its size is one. Nil:
	// [DefaultMailLimiter], 50 per hour, or Limits.ProcessSendsPerHour, a
	// ceiling of the page alone. To share one ceiling with the other flows
	// that send mail, pass the limiter of [mail.NewCeiling] here and to each
	// of them.
	MailLimiter *ratelimit.Limiter

	// MailboxLimiter counts per mailbox key, see [mail.MailboxKey]. Nil:
	// [DefaultMailboxLimiter], 3 per hour, or Limits.AddressSends.
	MailboxLimiter *ratelimit.Limiter

	// Changed runs after a mail change stands. Nil: none.
	Changed func(ctx context.Context, accountID, newLogin string) error

	// DeleteData turns the deletion on. It is the site's removal of its own
	// data.
	DeleteData func(ctx context.Context, accountID string) error

	// AllowDelete refuses a deletion. Nil: allow.
	AllowDelete func(r *http.Request, accountID string) error

	// RevokeURL is the site's revoke page. The package appends ?token=.
	RevokeURL string

	// DeleteGrace is the wait before a queued deletion is due. Zero:
	// [DefaultDeleteGrace]. Below one hour or negative: refused.
	DeleteGrace time.Duration

	// Texts are the mails. Each is required by the control that sends it.
	Texts Texts

	// OIDC turns the OIDC link on. Nil: no link control.
	OIDC *OIDCConfig
}

// JobConfig configures [RunDeletions], the removal job of an external cron. It
// takes the store and the site's removal of its data and nothing of the
// handlers, so the small program that runs the job needs no
// [account.Service] and no session.
type JobConfig struct {
	// Store and DeleteData are required. RunDeletions returns an error for a
	// nil one.
	Store      Store
	DeleteData func(ctx context.Context, accountID string) error

	// Lease is how long a claimed account stays hidden from other runs. Zero:
	// [DefaultDeleteLease]. Below one minute or negative: refused. Keep it
	// below the interval of the cron, or an account that failed waits for a
	// second run.
	Lease time.Duration

	// Logger receives the failures of a run, by type. Nil: a logger that
	// discards.
	Logger *slog.Logger
}

// validate checks the job config. It never quotes a value.
func (cfg *JobConfig) validate() []string {
	var p problems

	p.require("RunDeletions", "JobConfig.Store", cfg.Store != nil)
	p.require("RunDeletions", "JobConfig.DeleteData", cfg.DeleteData != nil)

	if cfg.Lease < 0 || (cfg.Lease > 0 && cfg.Lease < minDeleteLease) {
		p.add("JobConfig.Lease must be zero or at least one minute")
	}

	return p.list()
}

// OIDCConfig is what the OIDC link needs.
type OIDCConfig struct {
	// Provider is the one identity provider of a site with a single provider.
	// Providers is the set of a site that offers several. Exactly one of the
	// two is required, and both together are refused. With Providers the link
	// start takes a provider name, [Handlers.Info] lists the providers and
	// [Handlers.OIDCLinkSetHandlers] is the finish.
	Provider  *oidc.Provider
	Providers *oidc.Set

	// Logins and Links are required.
	Logins oidc.LoginStore
	Links  OIDCLinks

	// Identities turns the identity list and the unlink on: [Handlers.Info]
	// returns the identities of the account and [Handlers.OIDCUnlink] removes
	// one. It is usually the same value as Links. Nil: no list and no unlink,
	// and the unlink route answers 404.
	Identities OIDCIdentities

	// Changed runs after an identity was linked or unlinked and the change
	// stands, for an audit log. It gets the account id and what happened, never
	// an issuer, a subject or a label. It runs under a deadline, a panic is
	// recovered and a failure is logged by type only, so neither undoes the
	// change. The link finish cannot tell a new link from one the account held
	// already, so it calls Changed for both. Nil: none. The mail change and the
	// deletion keep [Config.Changed] and have no part in this.
	Changed func(ctx context.Context, accountID string, change OIDCChange) error

	// Landing is a path on the site that the link flow returns to, with the
	// query parameter link set to done or failed. It may carry a query of its
	// own. Empty: /account.
	Landing string
}

// Texts are the four mails. Each returns the message for the address it gets.
// The package appends ?token= and the token to [Config.ConfirmURL] or
// [Config.RevokeURL] and hands the link over. A function that no enabled
// control sends may be nil.
type Texts struct {
	Confirm  func(to, link string) mail.Message
	Taken    func(to string) mail.Message
	Notice   func(to, newLogin string, at time.Time) mail.Message
	Deletion func(to, link string, due time.Time) mail.Message
}

// problems collects the faults of a [Config] so that [New] names every one.
// A field that two controls need is named once, with both controls.
type problems struct {
	order  []string
	fields map[string][]string
	other  []string
}

// require records that control needs field and that ok says it is set.
func (p *problems) require(control, field string, ok bool) {
	if ok {
		return
	}

	if p.fields == nil {
		p.fields = map[string][]string{}
	}
	if _, seen := p.fields[field]; !seen {
		p.order = append(p.order, field)
	}
	p.fields[field] = append(p.fields[field], control)
}

// add records a fault that is not a missing field.
func (p *problems) add(text string) {
	p.other = append(p.other, text)
}

// list returns one text per fault, missing fields first.
func (p *problems) list() []string {
	out := make([]string, 0, len(p.order)+len(p.other))
	for _, field := range p.order {
		out = append(out, field+" is required by "+strings.Join(p.fields[field], " and "))
	}

	return append(out, p.other...)
}

// validate checks cfg against "Config by control". It never quotes a value of
// cfg, since a URL or an origin may hold a credential.
func (cfg *Config) validate() []string {
	var p problems

	// Required by every control, and by info, which needs the first and the
	// last to name the account.
	p.require("every control", "Config.Accounts", cfg.Accounts != nil)
	p.require("every control", "Config.Store", cfg.Store != nil)
	p.require("every control", "Config.CurrentIdentity", cfg.CurrentIdentity != nil)

	if cfg.MaxBodyBytes < 0 {
		p.add("Config.MaxBodyBytes is negative")
	}
	if cfg.Sender != nil {
		p.require("Config.Sender", "Config.From", cfg.From != "")
	}
	if err := cfg.Limits.Validate(); err != nil {
		p.add("Config.Limits is invalid: " + strings.TrimPrefix(err.Error(), "mail: limits: "))
	}

	if cfg.Pending != nil {
		p.require("Config.Pending", "Config.Sender", cfg.Sender != nil)
		p.require("Config.Pending", "Config.From", cfg.From != "")
		p.require("Config.Pending", "Config.ConfirmURL", cfg.ConfirmURL != "")
		p.require("Config.Pending", "Config.Texts.Confirm", cfg.Texts.Confirm != nil)
		p.require("Config.Pending", "Config.Texts.Taken", cfg.Texts.Taken != nil)
		p.require("Config.Pending", "Config.Texts.Notice", cfg.Texts.Notice != nil)
	}

	if cfg.DeleteData != nil {
		p.require("Config.DeleteData", "Config.Sender", cfg.Sender != nil)
		p.require("Config.DeleteData", "Config.From", cfg.From != "")
		p.require("Config.DeleteData", "Config.RevokeURL", cfg.RevokeURL != "")
		p.require("Config.DeleteData", "Config.Texts.Deletion", cfg.Texts.Deletion != nil)

		if cfg.DeleteGrace < 0 || (cfg.DeleteGrace > 0 && cfg.DeleteGrace < minDeleteGrace) {
			p.add("Config.DeleteGrace must be zero or at least one hour")
		}
	}

	// A link goes into a mail and gets ?token= appended, so it must be
	// absolute and carry no query or fragment of its own.
	if cfg.ConfirmURL != "" && !mailLinkBase(cfg.ConfirmURL) {
		p.add("Config.ConfirmURL must be an absolute http or https URL without a query or a fragment")
	}
	if cfg.RevokeURL != "" && !mailLinkBase(cfg.RevokeURL) {
		p.add("Config.RevokeURL must be an absolute http or https URL without a query or a fragment")
	}

	if o := cfg.OIDC; o != nil {
		p.require("Config.OIDC", "Config.OIDC.Provider or Config.OIDC.Providers", o.Provider != nil || o.Providers.Len() > 0)
		if o.Provider != nil && o.Providers != nil {
			p.add("Config.OIDC.Provider and Config.OIDC.Providers are both set, set only one")
		}
		p.require("Config.OIDC", "Config.OIDC.Logins", o.Logins != nil)
		p.require("Config.OIDC", "Config.OIDC.Links", o.Links != nil)

		if o.Landing != "" && !sitePath(o.Landing) {
			p.add("Config.OIDC.Landing must be a path on the site that starts with a single slash")
		}
	}

	return p.list()
}

// mailLinkBase reports whether s can take ?token= and stand in a mail. A hash
// character is refused anywhere, since url.Parse reports an empty fragment as
// none and a token appended after it would land in the fragment.
func mailLinkBase(s string) bool {
	if strings.Contains(s, "#") {
		return false
	}

	u, err := url.Parse(s)
	if err != nil {
		return false
	}

	return (u.Scheme == "http" || u.Scheme == "https") && u.Host != "" &&
		u.RawQuery == "" && !u.ForceQuery && u.Fragment == "" && u.User == nil
}

// sitePath reports whether s is a path on the site and not a URL that leaves
// it: one leading slash, no second slash or backslash after it, no scheme.
func sitePath(s string) bool {
	if !strings.HasPrefix(s, "/") || strings.HasPrefix(s, "//") || strings.HasPrefix(s, `/\`) {
		return false
	}

	u, err := url.Parse(s)

	return err == nil && u.Scheme == "" && u.Host == ""
}
