// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package oidc_test

import (
	"crypto/rand"
	"encoding/json"
	"testing"
	"time"

	"github.com/ostendorf-cloud/govue/oidc"
	"github.com/ostendorf-cloud/govue/session"
)

// TestLoginSurvivesASignedCookie is the one place the two packages meet. oidc
// imports nothing from session, so what holds them together is that a Login is
// a plain value a session.Codec can sign, and that is what this checks.
func TestLoginSurvivesASignedCookie(t *testing.T) {
	key := make([]byte, session.MinKeyBytes)
	if _, err := rand.Read(key); err != nil {
		t.Fatal(err)
	}
	codec, err := session.NewCodec(session.CodecConfig{Key: key})
	if err != nil {
		t.Fatal(err)
	}

	login, err := oidc.NewLogin("/lists/7")
	if err != nil {
		t.Fatal(err)
	}
	value, err := codec.Encode(login, 10*time.Minute)
	if err != nil {
		t.Fatalf("a login does not fit in a signed cookie: %v", err)
	}
	// A browser keeps about 4 KiB per cookie, which is what the codec's own
	// limit is set from. A login has to be nowhere near it.
	if len(value) > session.MaxEncodedBytes/2 {
		t.Errorf("the signed login is %d bytes, which leaves a cookie no room", len(value))
	}

	var back oidc.Login
	if err := codec.Decode(value, &back); err != nil {
		t.Fatalf("Decode: %v", err)
	}
	if back != login {
		t.Errorf("the login came back as %+v, want %+v", back, login)
	}
	if !back.MatchesState(login.State) {
		t.Error("the state did not survive the cookie")
	}
}

// TestATamperedLoginCookieIsRefused is the property the whole redirect depends
// on: the state, the nonce and the PKCE verifier come back from the browser,
// so nothing but the signature stops the browser from choosing them.
func TestATamperedLoginCookieIsRefused(t *testing.T) {
	key := make([]byte, session.MinKeyBytes)
	if _, err := rand.Read(key); err != nil {
		t.Fatal(err)
	}
	codec, err := session.NewCodec(session.CodecConfig{Key: key})
	if err != nil {
		t.Fatal(err)
	}

	login, err := oidc.NewLogin("")
	if err != nil {
		t.Fatal(err)
	}
	value, err := codec.Encode(login, 10*time.Minute)
	if err != nil {
		t.Fatal(err)
	}

	// One character of the signed payload changed, which is as little as a
	// browser can do to it.
	tampered := []byte(value)
	if tampered[5] == 'A' {
		tampered[5] = 'B'
	} else {
		tampered[5] = 'A'
	}

	var back oidc.Login
	if err := codec.Decode(string(tampered), &back); err == nil {
		t.Error("an edited login cookie was accepted")
	}
}

// legacyLogin is the Login of a release before the Link field. A cookie it
// wrote is still in a browser when a site upgrades, and must keep working.
type legacyLogin struct {
	State    string `json:"st"`
	Nonce    string `json:"no"`
	Verifier string `json:"cv"`
	Next     string `json:"nx,omitempty"`
}

func TestLoginLink(t *testing.T) {
	t.Parallel()

	key := make([]byte, session.MinKeyBytes)
	if _, err := rand.Read(key); err != nil {
		t.Fatal(err)
	}
	codec, err := session.NewCodec(session.CodecConfig{Key: key})
	if err != nil {
		t.Fatal(err)
	}

	t.Run("a cookie written before the field is a sign in", func(t *testing.T) {
		t.Parallel()

		old := legacyLogin{State: "fake-state", Nonce: "fake-nonce", Verifier: "fake-verifier", Next: "/lists/7"}
		value, err := codec.Encode(old, 10*time.Minute)
		if err != nil {
			t.Fatalf("Encode: %v", err)
		}

		var back oidc.Login
		if err := codec.Decode(value, &back); err != nil {
			t.Fatalf("Decode: %v", err)
		}
		if back.Link {
			t.Error("a cookie without lk reads as a link")
		}
		want := oidc.Login{State: old.State, Nonce: old.Nonce, Verifier: old.Verifier, Next: old.Next}
		if back != want {
			t.Errorf("the login came back as %+v, want %+v", back, want)
		}
		if !back.MatchesState(old.State) {
			t.Error("the state of an old cookie does not match")
		}
	})

	t.Run("a sign in writes no lk", func(t *testing.T) {
		t.Parallel()

		login, err := oidc.NewLogin("/lists/7")
		if err != nil {
			t.Fatal(err)
		}
		if login.Link {
			t.Fatal("NewLogin returned a link")
		}

		raw, err := json.Marshal(login)
		if err != nil {
			t.Fatal(err)
		}
		var fields map[string]any
		if err := json.Unmarshal(raw, &fields); err != nil {
			t.Fatal(err)
		}
		if _, has := fields["lk"]; has {
			t.Errorf("a sign in carries lk: %s", raw)
		}
	})

	t.Run("a link survives the signed cookie", func(t *testing.T) {
		t.Parallel()

		login, err := oidc.NewLogin("/account")
		if err != nil {
			t.Fatal(err)
		}
		login.Link = true

		raw, err := json.Marshal(login)
		if err != nil {
			t.Fatal(err)
		}
		var fields map[string]any
		if err := json.Unmarshal(raw, &fields); err != nil {
			t.Fatal(err)
		}
		if fields["lk"] != true {
			t.Errorf("a link is written as %s, want lk true", raw)
		}

		value, err := codec.Encode(login, 10*time.Minute)
		if err != nil {
			t.Fatalf("Encode: %v", err)
		}
		var back oidc.Login
		if err := codec.Decode(value, &back); err != nil {
			t.Fatalf("Decode: %v", err)
		}
		if back != login || !back.Link {
			t.Errorf("the link came back as %+v, want %+v", back, login)
		}
	})
}
