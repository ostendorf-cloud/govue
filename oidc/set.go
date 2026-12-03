// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package oidc

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"unicode"
	"unicode/utf8"
)

const (
	// maxNameLen is the longest provider name. A name is a route segment, a
	// part of an environment variable name and a field of the login cookie.
	maxNameLen = 32

	// maxLabelLen is the longest display name, in runes.
	maxLabelLen = 64

	// reservedName would collide with the legacy callback route of the route
	// shape, "/login/callback", see [CallbackPath].
	reservedName = "callback"
)

// errLoginProvider is the logged cause of a callback that got the login of
// another provider. The browser sees ErrLogin only.
var errLoginProvider = errors.New("the login was started at another provider than this callback serves")

// namePattern is a lowercase letter, then lowercase letters and digits, with
// single dashes between them. It is a strict subset of what a URL path segment,
// an environment variable name and a cookie value all accept, so a name needs
// no escaping anywhere it is used.
var namePattern = regexp.MustCompile(`^[a-z][a-z0-9]*(-[a-z0-9]+)*$`)

// ValidName reports whether name is a provider name: 1 to 32 lowercase letters,
// digits and single dashes, starting with a letter. The name "callback" is
// reserved because "/login/callback" is the callback of a single provider
// deployment.
func ValidName(name string) bool {
	return len(name) <= maxNameLen && name != reservedName && namePattern.MatchString(name)
}

// LoginPath is the route that starts a login at the provider called name, the
// shape every site that mounts a [Set] shares.
func LoginPath(name string) string { return "/login/" + name }

// CallbackPath is the route the provider called name redirects back to. A
// redirect URL registered at the provider is the site's origin plus this path.
func CallbackPath(name string) string { return "/login/" + name + "/callback" }

// SetCode says what is wrong with a [Set] or its environment. It is the value
// to assert on, never the text of the error.
type SetCode string

const (
	// CodeMissing is a required setting that is not there.
	CodeMissing SetCode = "missing"
	// CodeConflict is two settings that exclude each other, a secret and its
	// file twin, or the provider list and the single provider variables.
	CodeConflict SetCode = "conflict"
	// CodeInvalid is a setting whose value does not pass, or a provider that
	// [New] refuses.
	CodeInvalid SetCode = "invalid"
	// CodeName is a provider name that is not a [ValidName].
	CodeName SetCode = "name"
	// CodeDuplicate is a provider name that is used twice.
	CodeDuplicate SetCode = "duplicate"
	// CodeEmpty is a set without a provider.
	CodeEmpty SetCode = "empty"
)

// SetError is one problem of a [Set] or of the environment it is loaded from.
// [NewSet] and [LoadConfigs] return every problem at once, joined, and each
// one is a *SetError.
//
// The text names the variable or the provider and the kind of problem. It never
// holds a value, not even a provider name that failed [ValidName]: such an
// entry is named by its position in the list.
type SetError struct {
	// Code is the kind of problem.
	Code SetCode
	// Provider is the name of the provider the problem belongs to. Empty when
	// it belongs to no provider, or when the name is not a valid one.
	Provider string
	// Variable is the environment variable the problem is about, empty for a
	// problem found in code.
	Variable string
	// Index is the 1 based position of the entry in a list, or 0.
	Index int
	// Err is the cause, from [New] or from the secret file read. It never holds
	// a value.
	Err error
}

func (e *SetError) Error() string {
	var subject string
	switch {
	case e.Variable != "":
		subject = e.Variable
	case e.Provider != "":
		subject = fmt.Sprintf("provider %q", e.Provider)
	case e.Index > 0:
		subject = fmt.Sprintf("provider entry %d", e.Index)
	default:
		subject = "provider set"
	}

	var what string
	switch e.Code {
	case CodeMissing:
		what = "is required"
	case CodeConflict:
		what = "conflicts with another setting, set only one of them"
	case CodeInvalid:
		what = "is not valid"
	case CodeName:
		what = "is not a valid provider name, want lowercase letters, digits and single dashes (the value is not shown)"
	case CodeDuplicate:
		what = "is used twice"
	case CodeEmpty:
		what = "has no provider"
	default:
		what = "has a problem"
	}

	text := "oidc: " + subject + " " + what
	if e.Err != nil {
		text += ": " + e.Err.Error()
	}
	return text
}

func (e *SetError) Unwrap() error { return e.Err }

// ProviderConfig is one provider of a [Set]: its name, the text a button shows
// and its client registration.
type ProviderConfig struct {
	// Name identifies the provider in routes, in the login cookie and in the
	// environment. It must pass [ValidName].
	Name string

	// Label is the text a person sees, such as "Example Cloud". Empty is the
	// name. It is at most 64 characters and holds no control character.
	Label string

	// Config is the client registration. [New] checks it.
	Config Config
}

// member is one provider of a set.
type member struct {
	label    string
	provider *Provider
}

// Set is several providers by name, in the order they were configured. It is
// immutable once built and safe for concurrent use. The zero value and a nil
// *Set are an empty set.
//
// A set keeps the providers apart and nothing more. The login of each one is
// bound to its name ([Login.Provider]), so a callback of one provider never
// finishes the login of another, see [NewSetHandlers].
type Set struct {
	names   []string
	members map[string]member
}

// NewSet builds the providers with [New] and refuses a name that is not a
// [ValidName] or that is used twice. Like [New] it names every problem at once,
// as joined [*SetError]s, and a set without a provider is refused too.
func NewSet(configs ...ProviderConfig) (*Set, error) {
	var problems []error
	set := &Set{members: make(map[string]member, len(configs))}

	for i, cfg := range configs {
		index := i + 1
		if !ValidName(cfg.Name) {
			problems = append(problems, &SetError{Code: CodeName, Index: index})
			continue
		}
		if _, dup := set.members[cfg.Name]; dup {
			problems = append(problems, &SetError{Code: CodeDuplicate, Provider: cfg.Name, Index: index})
			continue
		}
		if err := checkLabel(cfg.Label); err != nil {
			problems = append(problems, &SetError{Code: CodeInvalid, Provider: cfg.Name, Index: index, Err: err})
			continue
		}
		p, err := New(cfg.Config)
		if err != nil {
			problems = append(problems, &SetError{Code: CodeInvalid, Provider: cfg.Name, Index: index, Err: err})
			continue
		}

		label := cfg.Label
		if label == "" {
			label = cfg.Name
		}
		set.names = append(set.names, cfg.Name)
		set.members[cfg.Name] = member{label: label, provider: p}
	}

	if len(configs) == 0 {
		problems = append(problems, &SetError{Code: CodeEmpty})
	}
	if err := errors.Join(problems...); err != nil {
		return nil, fmt.Errorf("oidc provider set: %w", err)
	}
	return set, nil
}

// checkLabel refuses a label that is too long or holds a control character. The
// label is shown to a person and sent as JSON, so nothing that breaks a line or
// a layout belongs in it. The value is never in the error.
func checkLabel(label string) error {
	if utf8.RuneCountInString(label) > maxLabelLen {
		return errors.New("label is longer than 64 characters (the value is not shown)")
	}
	for _, r := range label {
		if unicode.IsControl(r) {
			return errors.New("label holds a control character (the value is not shown)")
		}
	}
	if !utf8.ValidString(label) {
		return errors.New("label is not valid UTF-8 (the value is not shown)")
	}
	return nil
}

// Len is the number of providers.
func (s *Set) Len() int {
	if s == nil {
		return 0
	}
	return len(s.names)
}

// Names are the provider names in the order they were configured. The slice is
// a copy.
func (s *Set) Names() []string {
	if s == nil {
		return nil
	}
	return slices.Clone(s.names)
}

// Provider is the provider called name.
func (s *Set) Provider(name string) (*Provider, bool) {
	if s == nil {
		return nil, false
	}
	m, ok := s.members[name]
	return m.provider, ok
}

// Label is the display name of the provider called name, empty when there is
// none.
func (s *Set) Label(name string) string {
	if s == nil {
		return ""
	}
	return s.members[name].label
}

// SetHandlerConfig configures [NewSetHandlers]. It is [HandlerConfig] without
// the provider and the name, which the set supplies. Logins and StartSession
// are required.
type SetHandlerConfig struct {
	// Logins keeps the login in flight, see [HandlerConfig.Logins]. All
	// providers share one store and one cookie, and the name inside the login
	// keeps them apart.
	Logins LoginStore

	// StartSession turns a verified identity into a session, see
	// [HandlerConfig.StartSession]. [Identity.Issuer] says which provider it
	// came from. The session account is keyed on the issuer plus the subject,
	// never on [Identity.Subject] alone: a subject is unique per issuer only.
	StartSession func(ctx context.Context, w http.ResponseWriter, r *http.Request, id Identity) error

	// Success, NextParam, NoNext and OnError are the fields of the same name
	// in [HandlerConfig].
	Success   string
	NextParam string
	NoNext    bool
	OnError   func(w http.ResponseWriter, r *http.Request, err error)
}

// SetHandlers are the login and callback handlers of every provider of a
// [Set], each bound to its name.
type SetHandlers struct {
	byName map[string]*Handlers
}

// NewSetHandlers builds one [Handlers] per provider, with [HandlerConfig.Name]
// set to the provider's name.
func NewSetHandlers(set *Set, cfg SetHandlerConfig) (*SetHandlers, error) {
	if set.Len() == 0 {
		return nil, fmt.Errorf("oidc handlers: %w", errors.New("provider set is required"))
	}

	out := &SetHandlers{byName: make(map[string]*Handlers, set.Len())}
	for _, name := range set.names {
		h, err := NewHandlers(HandlerConfig{
			Provider:     set.members[name].provider,
			Name:         name,
			Logins:       cfg.Logins,
			StartSession: cfg.StartSession,
			Success:      cfg.Success,
			NextParam:    cfg.NextParam,
			NoNext:       cfg.NoNext,
			OnError:      cfg.OnError,
		})
		if err != nil {
			return nil, err
		}
		out.byName[name] = h
	}
	return out, nil
}

// Handlers is the pair of handlers of the provider called name.
func (h *SetHandlers) Handlers(name string) (*Handlers, bool) {
	if h == nil {
		return nil, false
	}
	found, ok := h.byName[name]
	return found, ok
}

// Login starts a login at the provider called name, see [Handlers.Login]. An
// unknown name is a 404.
func (h *SetHandlers) Login(name string) http.Handler {
	if found, ok := h.Handlers(name); ok {
		return found.Login()
	}
	return http.NotFoundHandler()
}

// Callback finishes a login at the provider called name, see
// [Handlers.Callback]. It refuses the login of any other provider. An unknown
// name is a 404.
func (h *SetHandlers) Callback(name string) http.Handler {
	if found, ok := h.Handlers(name); ok {
		return found.Callback()
	}
	return http.NotFoundHandler()
}
