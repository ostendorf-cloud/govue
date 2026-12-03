// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package oidc

import (
	"errors"
	"strings"

	"github.com/ostendorf-cloud/govue/envconf"
)

const (
	// EnvProviders is the variable that lists the provider names, separated by
	// commas. The environment cannot be enumerated, so the list is what says
	// which OIDC_<NAME>_ variables to read.
	EnvProviders = "OIDC_PROVIDERS"

	// EnvRedirectBase is the origin every provider's redirect URL is built
	// from, with [CallbackPath] of the provider added. A provider's own
	// OIDC_<NAME>_REDIRECT_URL takes precedence. It is a scheme, a host and
	// an optional path: a query, a fragment and userinfo are refused. It is
	// read only with OIDC_PROVIDERS, and a value with the single provider
	// variables or with no provider is an error.
	EnvRedirectBase = "OIDC_REDIRECT_BASE_URL"

	// LegacyName is the name of the one provider that the single provider
	// variables (OIDC_ISSUER and the others) describe.
	LegacyName = "default"
)

// errOnlyWithProviders is the cause of a redirect base with no provider list.
var errOnlyWithProviders = errors.New("it is read only together with " + EnvProviders)

// legacySettings are the variables of the single provider scheme. Any one of
// them selects it.
var legacySettings = []string{
	"OIDC_ISSUER",
	"OIDC_CLIENT_ID",
	"OIDC_CLIENT_SECRET",
	"OIDC_CLIENT_SECRET_FILE",
	"OIDC_REDIRECT_URL",
	"OIDC_NAME",
}

// EnvPrefix is the start of the variable names of the provider called name:
// OIDC_ and the name in upper case, with dashes written as underscores. The
// name "example-cloud" reads OIDC_EXAMPLE_CLOUD_ISSUER and the others.
func EnvPrefix(name string) string {
	return "OIDC_" + strings.ToUpper(strings.ReplaceAll(name, "-", "_"))
}

// LoadConfigs reads the providers from the environment. getenv is os.Getenv
// when nil.
//
// With OIDC_PROVIDERS set, each listed name needs OIDC_<NAME>_ISSUER,
// OIDC_<NAME>_CLIENT_ID and a client secret in OIDC_<NAME>_CLIENT_SECRET or in
// the file OIDC_<NAME>_CLIENT_SECRET_FILE, never both. The redirect URL is
// OIDC_<NAME>_REDIRECT_URL, or OIDC_REDIRECT_BASE_URL plus [CallbackPath]. The
// optional OIDC_<NAME>_NAME is the text of the button. OIDC_REDIRECT_BASE_URL
// has no query, no fragment and no userinfo.
//
// Without OIDC_PROVIDERS, the single provider variables OIDC_ISSUER,
// OIDC_CLIENT_ID, OIDC_CLIENT_SECRET or OIDC_CLIENT_SECRET_FILE,
// OIDC_REDIRECT_URL and OIDC_NAME describe one provider called [LegacyName].
// Both schemes together are refused. OIDC_REDIRECT_BASE_URL belongs to the
// list only: next to the single provider variables, or with no provider at
// all, a value is an error that names it. With no provider variable set the result is empty and
// not an error, so the application decides whether it needs a login.
//
// Every problem is returned at once, joined, and each one is a [*SetError].
// No error holds a value of the environment: a secret, a path, an issuer or a
// provider name that failed [ValidName] is never quoted.
func LoadConfigs(getenv func(string) string) ([]ProviderConfig, error) {
	if getenv == nil {
		getenv = func(string) string { return "" }
	}
	get := func(key string) string { return strings.TrimSpace(getenv(key)) }

	listed := envconf.New(getenv).List(EnvProviders)
	var legacy []string
	for _, key := range legacySettings {
		if get(key) != "" {
			legacy = append(legacy, key)
		}
	}

	base := get(EnvRedirectBase)

	switch {
	case len(listed) > 0 && len(legacy) > 0:
		var problems []error
		for _, key := range legacy {
			problems = append(problems, &SetError{Code: CodeConflict, Variable: key})
		}
		return nil, errors.Join(problems...)
	case len(listed) == 0 && len(legacy) == 0:
		if base != "" {
			// Nothing reads the base, so a value would be silently ignored.
			return nil, &SetError{Code: CodeInvalid, Variable: EnvRedirectBase, Err: errOnlyWithProviders}
		}
		return nil, nil
	case len(listed) == 0:
		cfg, problems := loadOne(getenv, LegacyName, "OIDC", 0, "")
		if base != "" {
			// The single provider has its own OIDC_REDIRECT_URL, and the base
			// would be ignored.
			problems = append(problems, &SetError{Code: CodeConflict, Variable: EnvRedirectBase})
		}
		if err := errors.Join(problems...); err != nil {
			return nil, err
		}
		return []ProviderConfig{cfg}, nil
	}

	if base != "" {
		// Checked here once, so a bad base is one problem and not one per
		// provider.
		if err := checkOrigin("redirect base url", base); err != nil {
			return nil, &SetError{Code: CodeInvalid, Variable: EnvRedirectBase, Err: err}
		}
		base = strings.TrimRight(base, "/")
	}

	var (
		configs  []ProviderConfig
		problems []error
		seen     = make(map[string]bool, len(listed))
	)
	for i, name := range listed {
		index := i + 1
		if !ValidName(name) {
			problems = append(problems, &SetError{Code: CodeName, Variable: EnvProviders, Index: index})
			continue
		}
		if seen[name] {
			problems = append(problems, &SetError{Code: CodeDuplicate, Variable: EnvProviders, Provider: name, Index: index})
			continue
		}
		seen[name] = true

		cfg, found := loadOne(getenv, name, EnvPrefix(name), index, base)
		configs = append(configs, cfg)
		problems = append(problems, found...)
	}
	if err := errors.Join(problems...); err != nil {
		return nil, err
	}
	return configs, nil
}

// loadOne reads one provider under prefix. A problem names the variable, never
// its value.
func loadOne(getenv func(string) string, name, prefix string, index int, base string) (ProviderConfig, []error) {
	get := func(key string) string { return strings.TrimSpace(getenv(key)) }

	var problems []error
	missing := func(variable string) {
		problems = append(problems, &SetError{Code: CodeMissing, Provider: name, Variable: variable, Index: index})
	}

	cfg := ProviderConfig{Name: name, Label: get(prefix + "_NAME")}
	cfg.Config.Issuer = get(prefix + "_ISSUER")
	if cfg.Config.Issuer == "" {
		missing(prefix + "_ISSUER")
	}
	cfg.Config.ClientID = get(prefix + "_CLIENT_ID")
	if cfg.Config.ClientID == "" {
		missing(prefix + "_CLIENT_ID")
	}

	secretKey := prefix + "_CLIENT_SECRET"
	direct, file := get(secretKey), get(secretKey+"_FILE")
	switch {
	case direct != "" && file != "":
		problems = append(problems, &SetError{Code: CodeConflict, Provider: name, Variable: secretKey, Index: index})
	case direct == "" && file == "":
		missing(secretKey)
	default:
		loader := envconf.New(getenv)
		secret := loader.SecretOrFile(secretKey)
		if err := loader.Err(); err != nil {
			// The loader names the variable and the kind of failure and never
			// the path, and it wraps fs.ErrNotExist or fs.ErrPermission.
			problems = append(problems, &SetError{Code: CodeInvalid, Provider: name, Variable: secretKey + "_FILE", Index: index, Err: err})
		}
		cfg.Config.ClientSecret = secret
	}

	cfg.Config.RedirectURL = get(prefix + "_REDIRECT_URL")
	if cfg.Config.RedirectURL == "" && base != "" {
		cfg.Config.RedirectURL = base + CallbackPath(name)
	}
	if cfg.Config.RedirectURL == "" {
		missing(prefix + "_REDIRECT_URL")
	}

	return cfg, problems
}

// LoadSet is [LoadConfigs] followed by [NewSet]. A configuration without a
// provider gives an empty set and no error.
func LoadSet(getenv func(string) string) (*Set, error) {
	configs, err := LoadConfigs(getenv)
	if err != nil {
		return nil, err
	}
	if len(configs) == 0 {
		return &Set{}, nil
	}
	return NewSet(configs...)
}
