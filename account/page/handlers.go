// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package page

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/ostendorf-cloud/govue/account"
	"github.com/ostendorf-cloud/govue/api"
	"github.com/ostendorf-cloud/govue/mail"
	"github.com/ostendorf-cloud/govue/ratelimit"
)

// Handlers are the JSON handlers of the account page, one method per route.
// Build them with [New]. They are safe for concurrent use.
type Handlers struct {
	accounts *account.Service
	current  func(r *http.Request) (account.Identity, bool, error)
	cross    *http.CrossOriginProtection

	// limiter is the wrong password budget, shared or private to the page.
	limiter *ratelimit.Limiter

	logger       *slog.Logger
	maxBodyBytes int64
	normalize    func(login string) string

	// now is the clock of the token life and the notice. Tests replace it.
	now func() time.Time

	// The mail change.
	store          Store
	sender         mail.Sender
	from           string
	confirmURL     string
	texts          Texts
	pending        PendingStore
	mailLimiter    *ratelimit.Limiter
	mailboxLimiter *ratelimit.Limiter
	// sendTimeout bounds one mail after the answer, [mail.Limits.SendTimeout].
	sendTimeout time.Duration
	changed     func(ctx context.Context, accountID, newLogin string) error

	// The deletion.
	allowDelete func(r *http.Request, accountID string) error
	revokeURL   string
	grace       time.Duration

	// inflight counts the mails and callbacks that run after an answer.
	inflight sync.WaitGroup

	// The controls that are on.
	password bool
	email    bool
	deletion bool
	link     *linkState
}

// New validates cfg and returns the handlers. It names every problem at once,
// each with the field it concerns, and never turns a control off to get past
// one. A nil [Config.AccountLimiter] gets [DefaultAccountLimiter], a nil
// [Config.MailLimiter] gets [DefaultMailLimiter] and a nil
// [Config.MailboxLimiter] gets [DefaultMailboxLimiter]. New logs a warning
// when the password form or the mail change is on and the wrong password
// limiter is private to the page, since the password change then spends no
// part of its budget.
func New(cfg Config) (*Handlers, error) {
	list := cfg.validate()

	cross := http.NewCrossOriginProtection()
	for i, origin := range cfg.TrustedOrigins {
		// A refused origin is not shown, and the error of AddTrustedOrigin,
		// which quotes it, is not wrapped: it may hold a credential.
		if cross.AddTrustedOrigin(origin) != nil {
			list = append(list, fmt.Sprintf("Config.TrustedOrigins entry %d must be scheme://host[:port] "+
				"without a path, a query or a fragment (the value is not shown)", i+1))
		}
	}

	if len(list) > 0 {
		errs := make([]error, len(list))
		for i, text := range list {
			errs[i] = errors.New(text)
		}

		return nil, fmt.Errorf("page: invalid config: %w", errors.Join(errs...))
	}

	logger := cfg.Logger
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}

	limiter := cfg.AccountLimiter
	if limiter == nil {
		limiter = DefaultAccountLimiter()

		if cfg.Password || cfg.Pending != nil {
			logger.Warn("page: the wrong password budget is private to the page, " +
				"pass one limiter to Config.AccountLimiter and account.HandlerConfig.AccountLimiter to share it")
		}
	}

	maxBody := cfg.MaxBodyBytes
	if maxBody == 0 {
		maxBody = account.DefaultMaxBodyBytes
	}

	normalize := cfg.Normalize
	if normalize == nil {
		normalize = func(login string) string { return login }
	}

	limits := cfg.Limits.WithDefaults()

	mailLimiter := cfg.MailLimiter
	if mailLimiter == nil {
		mailLimiter = ratelimit.New(limits.ProcessSendsPerHour, mailLimiterPer, 1)
	}

	mailboxLimiter := cfg.MailboxLimiter
	if mailboxLimiter == nil {
		mailboxLimiter = ratelimit.New(limits.AddressSends, mailLimiterPer, mailboxLimiterKeys)
	}

	grace := cfg.DeleteGrace
	if grace == 0 {
		grace = DefaultDeleteGrace
	}

	h := &Handlers{
		accounts:       cfg.Accounts,
		current:        cfg.CurrentIdentity,
		cross:          cross,
		limiter:        limiter,
		logger:         logger,
		maxBodyBytes:   maxBody,
		normalize:      normalize,
		now:            time.Now,
		store:          cfg.Store,
		sender:         cfg.Sender,
		from:           cfg.From,
		confirmURL:     cfg.ConfirmURL,
		texts:          cfg.Texts,
		pending:        cfg.Pending,
		mailLimiter:    mailLimiter,
		mailboxLimiter: mailboxLimiter,
		sendTimeout:    limits.SendTimeout,
		changed:        cfg.Changed,
		password:       cfg.Password,
		email:          cfg.Pending != nil,
		deletion:       cfg.DeleteData != nil,
		allowDelete:    cfg.AllowDelete,
		revokeURL:      cfg.RevokeURL,
		grace:          grace,
	}
	if cfg.OIDC != nil {
		link, err := newLinkState(h, cfg.OIDC)
		if err != nil {
			return nil, err
		}

		h.link = link
	}

	return h, nil
}

// route wraps fn so that it answers for method only, after the origin check.
// A safe method passes the origin check, so a GET route is open to any caller
// that the session and CORS layers of the site let through.
func (h *Handlers) route(method string, fn api.HandlerFunc) http.Handler {
	return api.Handle(func(w http.ResponseWriter, r *http.Request) error {
		if r.Method != method {
			w.Header().Set("Allow", method)

			return api.New(http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed")
		}
		if err := h.cross.Check(r); err != nil {
			return api.PermissionDenied("cross origin request refused").WithCause(err)
		}

		return fn(w, r)
	})
}

// oidcInfo is the OIDC part of [Handlers.Info].
type oidcInfo struct {
	Enabled bool `json:"enabled"`
	Linked  bool `json:"linked"`

	// Providers names the configured providers, in the order of the set, so a
	// page can show one button per provider. It is left out for a site with a
	// single [OIDCConfig.Provider].
	Providers []oidcProviderInfo `json:"providers,omitempty"`

	// Unlink is true when the site turned the identity list and the unlink on
	// with [OIDCConfig.Identities]. Identities are the links of the account
	// then, with a handle, the provider name and its label and nothing else.
	Unlink     bool           `json:"unlink"`
	Identities []identityInfo `json:"identities,omitempty"`
}

// oidcProviderInfo is one provider of [oidcInfo]: the name the link start
// takes and the text of its button.
type oidcProviderInfo struct {
	Name  string `json:"name"`
	Label string `json:"label"`
}

// infoResponse is the body of [Handlers.Info].
type infoResponse struct {
	Login       string   `json:"login"`
	Password    bool     `json:"password"`
	HasPassword bool     `json:"has_password"`
	Email       bool     `json:"email"`
	Delete      bool     `json:"delete"`
	OIDC        oidcInfo `json:"oidc"`
}

// Info answers GET with what the account page offers the signed in account:
// the login, which controls the site turned on (password, email, delete, oidc),
// whether the account has a password hash and whether it has a linked OIDC
// identity. It answers 401 without a session. The answer holds no secret and
// is never cached.
//
// A control that is off reports false, and an account without a password hash
// reports has_password false, so the page shows no control that needs one.
//
// With [OIDCConfig.Identities] the oidc part also says unlink true and lists
// the identities of the account: a handle, the provider name and the label of
// the provider. It holds no issuer, no subject and no address, so the answer
// shows nothing the page does not show already. linked is true when the list
// is not empty.
func (h *Handlers) Info() http.Handler {
	return h.route(http.MethodGet, func(w http.ResponseWriter, r *http.Request) error {
		id, ok, err := h.current(r)
		if err != nil {
			return api.Unavailable("session store is unavailable").WithCause(err)
		}
		if !ok {
			return api.Unauthenticated("log in first")
		}

		has, err := h.accounts.HasPassword(r.Context(), id)
		if err != nil {
			return api.Internal(fmt.Errorf("page: check for a password: %w", err))
		}

		out := infoResponse{
			Login:       id.Login,
			Password:    h.password,
			HasPassword: has,
			Email:       h.email,
			Delete:      h.deletion,
			OIDC:        oidcInfo{Enabled: h.link != nil},
		}
		if h.link != nil {
			for _, name := range h.link.set.Names() {
				out.OIDC.Providers = append(out.OIDC.Providers, oidcProviderInfo{Name: name, Label: h.link.set.Label(name)})
			}

			if h.link.identities != nil {
				out.OIDC.Identities, err = h.identitiesOf(r.Context(), id)
				if err != nil {
					return api.Internal(err)
				}

				out.OIDC.Unlink = true
				out.OIDC.Linked = len(out.OIDC.Identities) > 0
			} else {
				out.OIDC.Linked, err = h.link.links.Linked(r.Context(), id.ID)
				if err != nil {
					return api.Internal(typeCause("check for a linked identity", err))
				}
			}
		}

		return api.Write(w, http.StatusOK, out)
	})
}
