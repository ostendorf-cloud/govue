// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package page

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"

	"github.com/ostendorf-cloud/govue/api"
	"github.com/ostendorf-cloud/govue/internal/bearer"
	"github.com/ostendorf-cloud/govue/oidc"
)

const (
	// defaultLanding is where the link flow returns to when
	// [OIDCConfig.Landing] is empty, the path of the account page of a site.
	defaultLanding = "/account"

	// linkDone and linkFailed are the values of the link query parameter the
	// landing page gets. The failed value says nothing about the cause.
	linkDone   = "done"
	linkFailed = "failed"

	messageLinkBearer = "a device token cannot link an identity"
)

// Errors of the link finish. They reach the log of the oidc handlers and never
// a client, and none of them holds an identity.
var (
	errLinkNoSubject = errors.New("page: the verified identity has no subject")
	errLinkNoSession = errors.New("page: no session to link the identity to")
	errLinkNotLink   = errors.New("page: the login is a sign in, not a link")
	errLinkTaken     = errors.New("page: the identity belongs to another account")
	errLinkNoIssuer  = errors.New("page: the verified identity has no issuer")
)

// linkState is what the OIDC link keeps. It is nil while the control is off.
// It serves one provider (provider and handlers) or a set (set and
// setHandlers), never both.
type linkState struct {
	provider *oidc.Provider
	set      *oidc.Set
	logins   oidc.LoginStore
	links    OIDCLinks

	// identities and changed are the optional list and unlink and the audit
	// callback of [OIDCConfig].
	identities OIDCIdentities
	changed    func(ctx context.Context, accountID string, change OIDCChange) error

	// done and failed are the landing addresses of the two outcomes.
	done   string
	failed string

	// handlers finish the link of a single provider, see
	// [Handlers.OIDCLinkHandlers]. setHandlers do it for a set, see
	// [Handlers.OIDCLinkSetHandlers].
	handlers    *oidc.Handlers
	setHandlers *oidc.SetHandlers
}

// landingURL returns landing with the link parameter set to result. The
// landing was checked by [New], so a parse error cannot happen, and the plain
// parameter is used if it did.
func landingURL(landing, result string) string {
	if landing == "" {
		landing = defaultLanding
	}

	u, err := url.Parse(landing)
	if err != nil {
		return defaultLanding + "?link=" + result
	}

	q := u.Query()
	q.Set("link", result)
	u.RawQuery = q.Encode()

	return u.String()
}

// newLinkState builds the link state and the handlers of its finish.
func newLinkState(h *Handlers, cfg *OIDCConfig) (*linkState, error) {
	l := &linkState{
		provider: cfg.Provider,
		set:      cfg.Providers,
		logins:   cfg.Logins,
		links:    cfg.Links,
		done:     landingURL(cfg.Landing, linkDone),
		failed:   landingURL(cfg.Landing, linkFailed),

		identities: cfg.Identities,
		changed:    cfg.Changed,
	}

	if cfg.Providers.Len() > 0 {
		handlers, err := oidc.NewSetHandlers(cfg.Providers, oidc.SetHandlerConfig{
			Logins:       cfg.Logins,
			StartSession: h.linkSession,
			Success:      l.done,
			NoNext:       true,
			OnError:      l.refuse,
		})
		if err != nil {
			return nil, fmt.Errorf("page: build the link handlers: %w", err)
		}

		l.setHandlers = handlers

		return l, nil
	}

	handlers, err := oidc.NewHandlers(oidc.HandlerConfig{
		Provider:     cfg.Provider,
		Logins:       cfg.Logins,
		StartSession: h.linkSession,
		Success:      l.done,
		NoNext:       true,
		OnError:      l.refuse,
	})
	if err != nil {
		return nil, fmt.Errorf("page: build the link handlers: %w", err)
	}

	l.handlers = handlers

	return l, nil
}

// refuse is the one answer of a failed link: a redirect to the landing page
// with link=failed. It takes no part of the error, so a taken identity, a
// missing session and a provider failure look the same.
func (l *linkState) refuse(w http.ResponseWriter, r *http.Request, _ error) {
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, l.failed, http.StatusSeeOther)
}

// OIDCLink answers POST with the address of the identity provider for a
// signed in account that wants to link an identity. The body is `{}`, the
// answer is `{"redirect": "<provider address>"}` and the login it starts is
// kept in the login cookie with [oidc.Login.Link] set. The cookie holds no
// account id: the finish takes the account from the session of its own
// request.
//
// A bearer client is refused with 403, whatever its token is worth, since a
// device token has no browser to send to the provider. It answers 401 without
// a session and 503 when the session store or the provider fails. Without
// [Config.OIDC] it answers 404.
func (h *Handlers) OIDCLink() http.Handler {
	if h.link == nil {
		return api.NotFoundHandler()
	}

	return h.route(http.MethodPost, h.serveOIDCLink)
}

// OIDCLinkHandlers are the handlers of the link finish: the callback that the
// site mounts for a login whose cookie has [oidc.Login.Link] set. They are nil
// without [Config.OIDC].
//
// The site's callback route reads the login cookie and sends a login with
// Link set to the Callback of these handlers and any other login to its own
// sign in handlers. The finish links the identity to the account of the
// current session, starts no session and answers with a redirect to
// [OIDCConfig.Landing] with link=done or link=failed. Only Callback is meant
// to be mounted: Login would start a sign in.
//
// The finish reads the session on the provider's redirect back, which is a
// cross site navigation. A site that sets session.Config.SameSiteStrict with
// a provider on another site gets no session cookie there, and every link ends
// in link=failed. The link needs a Lax session cookie, the default, or a
// provider on the same site.
func (h *Handlers) OIDCLinkHandlers() *oidc.Handlers {
	if h.link == nil {
		return nil
	}

	return h.link.handlers
}

// OIDCLinkSetHandlers are the handlers of the link finish of a site with
// [OIDCConfig.Providers]: one callback per provider name. They are nil without
// [Config.OIDC] and with a single [OIDCConfig.Provider].
//
// The site's callback route of the provider called name reads the login
// cookie and sends a login with Link set to Callback(name) of these handlers.
// The callback of a provider refuses the login that another provider started,
// so a link started at one provider never finishes at the callback of another.
// Everything else is as for [Handlers.OIDCLinkHandlers].
func (h *Handlers) OIDCLinkSetHandlers() *oidc.SetHandlers {
	if h.link == nil {
		return nil
	}

	return h.link.setHandlers
}

// linkRequest is the body of the link start. Provider is the name of a
// provider of [OIDCConfig.Providers], and may be left out when the set holds
// exactly one. A site with a single [OIDCConfig.Provider] sends `{}`.
type linkRequest struct {
	Provider string `json:"provider"`
}

// resolve picks the provider a link start is for. A name that is no provider
// is a 400, and so is a missing name when the set holds several: the page must
// say which one it means.
func (l *linkState) resolve(name string) (*oidc.Provider, string, error) {
	if l.set.Len() == 0 {
		if name != "" {
			return nil, "", api.Invalid("provider is not a provider of this site")
		}

		return l.provider, "", nil
	}

	if name == "" {
		if l.set.Len() != 1 {
			return nil, "", api.Invalid("provider is required")
		}

		name = l.set.Names()[0]
	}

	p, ok := l.set.Provider(name)
	if !ok {
		return nil, "", api.Invalid("provider is not a provider of this site")
	}

	return p, name, nil
}

type linkResponse struct {
	Redirect string `json:"redirect"`
}

func (h *Handlers) serveOIDCLink(w http.ResponseWriter, r *http.Request) error {
	if kind, _ := bearer.Classify(r.Header); kind != bearer.None {
		return api.PermissionDenied(messageLinkBearer)
	}

	var req linkRequest
	if err := h.decode(r, &req); err != nil {
		return err
	}

	_, ok, err := h.current(r)
	if err != nil {
		return api.Unavailable("session store is unavailable").WithCause(err)
	}

	if !ok {
		return api.Unauthenticated("log in first")
	}

	provider, name, err := h.link.resolve(req.Provider)
	if err != nil {
		return err
	}

	login, err := oidc.NewLogin("")
	if err != nil {
		return api.Internal(fmt.Errorf("page: generate the link login: %w", err))
	}

	login.Link = true
	// The name binds the login to the callback of this provider alone.
	login.Provider = name

	target, err := provider.AuthCodeURL(r.Context(), login)
	if err != nil {
		// AuthCodeURL has already written the cause to the log.
		return api.Unavailable("the identity provider is unavailable")
	}

	if err := h.link.logins.SetLoginCookie(w, login); err != nil {
		return api.Internal(fmt.Errorf("page: store the link login: %w", err))
	}

	w.Header().Set("Cache-Control", "no-store")

	return api.Write(w, http.StatusOK, linkResponse{Redirect: target})
}

// linkSession is the StartSession of the link handlers. It links the verified
// identity to the account of the current session and starts no session of its
// own. Its errors go to the log of the oidc handlers, so none of them holds a
// subject, an issuer or a text of the site's store.
func (h *Handlers) linkSession(ctx context.Context, w http.ResponseWriter, r *http.Request, id oidc.Identity) error {
	if id.Subject == "" {
		return errLinkNoSubject
	}

	// The issuer is the one of the provider that verified the token, so a set
	// needs no closure per provider here. A single provider falls back to its
	// own for an identity built without one.
	issuer := id.Issuer
	if issuer == "" && h.link.provider != nil {
		issuer = h.link.provider.Issuer()
	}

	if issuer == "" {
		return errLinkNoIssuer
	}

	// The callback has read the login and cleared its cookie. A request that
	// carried a sign in login must not link: the mode is the login's own.
	var login oidc.Login
	if err := h.link.logins.ReadLoginCookie(w, r, &login); err != nil {
		return typeCause("read the link login", err)
	}

	if !login.Link {
		return errLinkNotLink
	}

	// The account comes from the session of this request and from nowhere
	// else.
	current, ok, err := h.current(r)
	if err != nil {
		return typeCause("read the session", err)
	}

	if !ok {
		return errLinkNoSession
	}

	linked, err := h.link.links.Link(ctx, current.ID, issuer, id.Subject)
	if err != nil {
		return typeCause("link the identity", err)
	}

	if !linked {
		return errLinkTaken
	}

	h.notifyOIDC(ctx, current.ID, OIDCLinked)

	return nil
}
