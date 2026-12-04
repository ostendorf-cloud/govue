// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package page

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ostendorf-cloud/govue/mail"
)

// faults splits the error of New into one line per fault.
func faults(err error) []string {
	lines := strings.Split(strings.TrimPrefix(err.Error(), "page: invalid config: "), "\n")

	return lines
}

// apply runs each change on cfg in order.
func apply(cfg *Config, changes ...func(*Config)) {
	for _, change := range changes {
		change(cfg)
	}
}

// A refusal of New is a plain error, so the field it names is what the test
// pins: the text has to name the field and nothing more is asserted.
func TestNewRefusesAConfigThatLacksAField(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		setup func(t *testing.T, c *Config)
		want  []string
	}{
		{
			name:  "no accounts",
			setup: func(_ *testing.T, c *Config) { c.Accounts = nil },
			want:  []string{"Config.Accounts"},
		},
		{
			name:  "no store",
			setup: func(_ *testing.T, c *Config) { c.Store = nil },
			want:  []string{"Config.Store"},
		},
		{
			name:  "no current identity",
			setup: func(_ *testing.T, c *Config) { c.CurrentIdentity = nil },
			want:  []string{"Config.CurrentIdentity"},
		},
		{
			name: "every required field at once",
			setup: func(_ *testing.T, c *Config) {
				c.Accounts, c.Store, c.CurrentIdentity = nil, nil, nil
			},
			want: []string{"Config.Accounts", "Config.Store", "Config.CurrentIdentity"},
		},
		{
			name:  "negative body limit",
			setup: func(_ *testing.T, c *Config) { c.MaxBodyBytes = -1 },
			want:  []string{"Config.MaxBodyBytes"},
		},
		{
			name:  "origin with a path",
			setup: func(_ *testing.T, c *Config) { c.TrustedOrigins = []string{"https://app.example.test/path"} },
			want:  []string{"Config.TrustedOrigins"},
		},
		{
			name:  "sender without from",
			setup: func(_ *testing.T, c *Config) { c.Sender = fakeSender{} },
			want:  []string{"Config.From"},
		},
		{
			name:  "negative mail limit",
			setup: func(_ *testing.T, c *Config) { c.Limits = mail.Limits{AddressSends: -1} },
			want:  []string{"Config.Limits"},
		},
		{
			name:  "dial timeout above the send timeout",
			setup: func(_ *testing.T, c *Config) { c.Limits = mail.Limits{DialTimeout: time.Minute} },
			want:  []string{"Config.Limits"},
		},

		// Mail change: every field it needs, on its own and all together.
		{
			name:  "mail change with nothing else",
			setup: func(_ *testing.T, c *Config) { c.Pending = NewMemoryStore(0) },
			want: []string{
				"Config.Sender", "Config.From", "Config.ConfirmURL",
				"Config.Texts.Confirm", "Config.Texts.Taken", "Config.Texts.Notice",
			},
		},
		{
			name: "mail change without a sender",
			setup: func(t *testing.T, c *Config) {
				withMailChange(t)(c)
				c.Sender = nil
			},
			want: []string{"Config.Sender"},
		},
		{
			name: "mail change without a from",
			setup: func(t *testing.T, c *Config) {
				withMailChange(t)(c)
				c.From = ""
			},
			want: []string{"Config.From"},
		},
		{
			name: "mail change without a confirm url",
			setup: func(t *testing.T, c *Config) {
				withMailChange(t)(c)
				c.ConfirmURL = ""
			},
			want: []string{"Config.ConfirmURL"},
		},
		{
			name: "mail change without the confirm text",
			setup: func(t *testing.T, c *Config) {
				withMailChange(t)(c)
				c.Texts.Confirm = nil
			},
			want: []string{"Config.Texts.Confirm"},
		},
		{
			name: "mail change without the taken text",
			setup: func(t *testing.T, c *Config) {
				withMailChange(t)(c)
				c.Texts.Taken = nil
			},
			want: []string{"Config.Texts.Taken"},
		},
		{
			name: "mail change without the notice text",
			setup: func(t *testing.T, c *Config) {
				withMailChange(t)(c)
				c.Texts.Notice = nil
			},
			want: []string{"Config.Texts.Notice"},
		},

		// Deletion.
		{
			name: "deletion with nothing else",
			setup: func(_ *testing.T, c *Config) {
				c.DeleteData = func(context.Context, string) error { return nil }
			},
			want: []string{"Config.Sender", "Config.From", "Config.RevokeURL", "Config.Texts.Deletion"},
		},
		{
			name: "deletion without a sender",
			setup: func(t *testing.T, c *Config) {
				withDeletion(t)(c)
				c.Sender = nil
			},
			want: []string{"Config.Sender"},
		},
		{
			name: "deletion without a from",
			setup: func(t *testing.T, c *Config) {
				withDeletion(t)(c)
				c.From = ""
			},
			want: []string{"Config.From"},
		},
		{
			name: "deletion without a revoke url",
			setup: func(t *testing.T, c *Config) {
				withDeletion(t)(c)
				c.RevokeURL = ""
			},
			want: []string{"Config.RevokeURL"},
		},
		{
			name: "deletion without the deletion text",
			setup: func(t *testing.T, c *Config) {
				withDeletion(t)(c)
				c.Texts.Deletion = nil
			},
			want: []string{"Config.Texts.Deletion"},
		},
		{
			name: "negative grace",
			setup: func(t *testing.T, c *Config) {
				withDeletion(t)(c)
				c.DeleteGrace = -time.Hour
			},
			want: []string{"Config.DeleteGrace"},
		},
		{
			name: "grace below one hour",
			setup: func(t *testing.T, c *Config) {
				withDeletion(t)(c)
				c.DeleteGrace = time.Hour - time.Nanosecond
			},
			want: []string{"Config.DeleteGrace"},
		},

		// A field both mail controls need is named once, with the mail
		// change and the deletion missing it together.
		{
			name: "both mail controls without a sender",
			setup: func(t *testing.T, c *Config) {
				apply(c, withMailChange(t), withDeletion(t))
				c.Sender = nil
			},
			want: []string{"Config.Sender"},
		},

		// OIDC link.
		{
			name:  "link with an empty config",
			setup: func(_ *testing.T, c *Config) { c.OIDC = &OIDCConfig{} },
			want:  []string{"Config.OIDC.Provider", "Config.OIDC.Logins", "Config.OIDC.Links"},
		},
		{
			name: "link without a provider",
			setup: func(t *testing.T, c *Config) {
				withOIDC(t)(c)
				c.OIDC.Provider = nil
			},
			want: []string{"Config.OIDC.Provider"},
		},
		{
			name: "link without a login store",
			setup: func(t *testing.T, c *Config) {
				withOIDC(t)(c)
				c.OIDC.Logins = nil
			},
			want: []string{"Config.OIDC.Logins"},
		},
		{
			name: "link without a link store",
			setup: func(t *testing.T, c *Config) {
				withOIDC(t)(c)
				c.OIDC.Links = nil
			},
			want: []string{"Config.OIDC.Links"},
		},
		{
			name: "landing on another site",
			setup: func(t *testing.T, c *Config) {
				withOIDC(t)(c)
				c.OIDC.Landing = "https://other.example.test/account"
			},
			want: []string{"Config.OIDC.Landing"},
		},
		{
			name: "landing that is a scheme relative url",
			setup: func(t *testing.T, c *Config) {
				withOIDC(t)(c)
				c.OIDC.Landing = "//other.example.test/account"
			},
			want: []string{"Config.OIDC.Landing"},
		},
		{
			name: "landing with a backslash",
			setup: func(t *testing.T, c *Config) {
				withOIDC(t)(c)
				c.OIDC.Landing = `/\other.example.test`
			},
			want: []string{"Config.OIDC.Landing"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			cfg := baseConfig(t, session{})
			tt.setup(t, &cfg)

			h, err := New(cfg)
			if err == nil {
				t.Fatalf("New returned handlers %v, want an error", h)
			}
			if h != nil {
				t.Errorf("New returned handlers with an error: %v", err)
			}

			// One line per fault, led by the field it concerns, and no other.
			got := faults(err)
			if len(got) != len(tt.want) {
				t.Errorf("error names %d faults, want %d: %q", len(got), len(tt.want), err)
			}
			for _, field := range tt.want {
				if !slices.ContainsFunc(got, func(line string) bool { return strings.HasPrefix(line, field+" ") }) {
					t.Errorf("error %q does not name %s", err, field)
				}
			}
		})
	}
}

func TestNewRefusesALinkBaseThatCannotTakeAToken(t *testing.T) {
	t.Parallel()

	bad := []struct {
		name string
		url  string
	}{
		{"relative path", "/account/confirm"},
		{"no scheme", "app.example.test/account/confirm"},
		{"other scheme", "ftp://app.example.test/account/confirm"},
		{"has a query", "https://app.example.test/account/confirm?next=1"},
		{"has an empty query", "https://app.example.test/account/confirm?"},
		{"has a fragment", "https://app.example.test/account/confirm#top"},
		{"has an empty fragment", "https://app.example.test/account/confirm#"},
		{"has credentials", "https://user:pass@app.example.test/account/confirm"},
		{"no host", "https:///account/confirm"},
	}

	for _, tt := range bad {
		t.Run("confirm url "+tt.name, func(t *testing.T) {
			t.Parallel()

			cfg := baseConfig(t, session{})
			withMailChange(t)(&cfg)
			cfg.ConfirmURL = tt.url

			_, err := New(cfg)
			if err == nil || !strings.Contains(err.Error(), "Config.ConfirmURL") {
				t.Errorf("New error = %v, want one that names Config.ConfirmURL", err)
			}
		})

		t.Run("revoke url "+tt.name, func(t *testing.T) {
			t.Parallel()

			cfg := baseConfig(t, session{})
			withDeletion(t)(&cfg)
			cfg.RevokeURL = tt.url

			_, err := New(cfg)
			if err == nil || !strings.Contains(err.Error(), "Config.RevokeURL") {
				t.Errorf("New error = %v, want one that names Config.RevokeURL", err)
			}
		})
	}
}

// A value of the config may hold a credential, so no error quotes one.
func TestNewKeepsAValueOutOfTheError(t *testing.T) {
	t.Parallel()

	const marker = "fakecredential"

	tests := []struct {
		name  string
		setup func(t *testing.T, c *Config)
	}{
		{"trusted origin", func(_ *testing.T, c *Config) {
			c.TrustedOrigins = []string{"https://" + marker + "@app.example.test/x"}
		}},
		{"confirm url", func(t *testing.T, c *Config) {
			withMailChange(t)(c)
			c.ConfirmURL = "https://user:" + marker + "@app.example.test/confirm"
		}},
		{"revoke url", func(t *testing.T, c *Config) {
			withDeletion(t)(c)
			c.RevokeURL = "https://app.example.test/revoke?key=" + marker
		}},
		{"landing", func(t *testing.T, c *Config) {
			withOIDC(t)(c)
			c.OIDC.Landing = "https://" + marker + ".example.test/"
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			cfg := baseConfig(t, session{})
			tt.setup(t, &cfg)

			_, err := New(cfg)
			if err == nil {
				t.Fatal("New returned no error")
			}
			if strings.Contains(err.Error(), marker) {
				t.Errorf("error %q quotes a value of the config", err)
			}
		})
	}
}

func TestNewAcceptsAValidConfig(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		setup func(t *testing.T, c *Config)
	}{
		{"required fields only", func(*testing.T, *Config) {}},
		{"grace of exactly one hour", func(t *testing.T, c *Config) {
			withDeletion(t)(c)
			c.DeleteGrace = time.Hour
		}},
		{"grace of zero is the default", func(t *testing.T, c *Config) {
			withDeletion(t)(c)
			c.DeleteGrace = 0
		}},
		{"a grace is not checked while the deletion is off", func(_ *testing.T, c *Config) {
			c.DeleteGrace = time.Minute
		}},
		{"sender with from and no control", func(_ *testing.T, c *Config) {
			c.Sender = fakeSender{}
			c.From = fixFrom
		}},
		{"link url on http for a local site", func(t *testing.T, c *Config) {
			withMailChange(t)(c)
			c.ConfirmURL = "http://localhost:5173/account/confirm"
		}},
		{"landing that is a path", func(t *testing.T, c *Config) {
			withOIDC(t)(c)
			c.OIDC.Landing = "/account"
		}},
		{"trusted origin", func(_ *testing.T, c *Config) {
			c.TrustedOrigins = []string{"https://app.example.test"}
		}},
		{"mail change texts the deletion does not send", func(t *testing.T, c *Config) {
			apply(c, withDeletion(t))
			c.Texts.Confirm, c.Texts.Taken, c.Texts.Notice = nil, nil, nil
		}},
		{"deletion text the mail change does not send", func(t *testing.T, c *Config) {
			apply(c, withMailChange(t))
			c.Texts.Deletion = nil
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			cfg := baseConfig(t, session{})
			tt.setup(t, &cfg)

			h, err := New(cfg)
			if err != nil {
				t.Fatalf("New: %v", err)
			}
			if h == nil {
				t.Fatal("New returned nil handlers without an error")
			}
		})
	}
}
