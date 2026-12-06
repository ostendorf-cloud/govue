// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package account

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"io"
	"strings"
	"testing"
)

func TestNormaliseRecoveryCode(t *testing.T) {
	t.Parallel()

	const code = "ABCDEFGHIJKLMN23"

	tests := []struct {
		name   string
		input  string
		want   string
		wantOK bool
	}{
		{"normalised", code, code, true},
		{"grouped", "ABCD-EFGH-IJKL-MN23", code, true},
		{"lower case", "abcd-efgh-ijkl-mn23", code, true},
		{"spaces", " ABCD EFGH IJKL MN23 ", code, true},
		{"64 bytes", code + strings.Repeat("-", 64-len(code)), code, true},
		{"65 bytes", code + strings.Repeat("-", 65-len(code)), "", false},
		{"15 characters", code[:15], "", false},
		{"17 characters", code + "A", "", false},
		{"empty", "", "", false},
		{"only separators", "- -", "", false},
		{"zero", "0" + code[1:], "", false},
		{"one", "1" + code[1:], "", false},
		{"eight", "8" + code[1:], "", false},
		{"nine", "9" + code[1:], "", false},
		{"padding", code[:15] + "=", "", false},
		{"tab", code[:8] + "\t" + code[8:], "", false},
		{"underscore", code[:8] + "_" + code[8:], "", false},
		{"non-breaking space", code[:8] + " " + code[8:], "", false},
		{"non-ASCII letter", "Ä" + code[1:], "", false},
		{"fullwidth letter", "Ａ" + code[1:], "", false},
		{"NUL", code + "\x00", "", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, ok := normaliseRecoveryCode(tt.input)
			if got != tt.want || ok != tt.wantOK {
				t.Errorf("normaliseRecoveryCode(%q) = %q, %v, want %q, %v", tt.input, got, ok, tt.want, tt.wantOK)
			}
		})
	}
}

func TestRecoveryCodeHash(t *testing.T) {
	t.Parallel()

	// The layout written out by hand: domain, a zero byte, the id length as
	// four bytes big endian, the id and the code.
	var b bytes.Buffer
	b.WriteString("govue/account/recovery-code/v1")
	b.WriteByte(0)
	b.Write([]byte{0, 0, 0, 5})
	b.WriteString("acc-1")
	b.WriteString("ABCDEFGHIJKLMN23")
	want := sha256.Sum256(b.Bytes())

	if got := recoveryCodeHash("acc-1", "ABCDEFGHIJKLMN23"); got != want {
		t.Errorf("recoveryCodeHash = %x, want %x", got, want)
	}

	// The length keeps an id apart from the code that follows it.
	if recoveryCodeHash("acc-1A", "BCDEFGHIJKLMN23") == recoveryCodeHash("acc-1", "ABCDEFGHIJKLMN23") {
		t.Error("two splits of the same bytes into id and code hash the same")
	}
	if recoveryCodeHash("acc-2", "ABCDEFGHIJKLMN23") == want {
		t.Error("the same code hashes the same for two accounts")
	}
}

func TestNewRecoveryCodes(t *testing.T) {
	t.Parallel()

	t.Run("crypto/rand", func(t *testing.T) {
		t.Parallel()

		codes, err := newRecoveryCodes(rand.Reader)
		if err != nil {
			t.Fatalf("newRecoveryCodes: %v", err)
		}
		if len(codes) != RecoveryCodeCount {
			t.Fatalf("%d codes, want %d", len(codes), RecoveryCodeCount)
		}
		for _, c := range codes {
			if got, ok := normaliseRecoveryCode(c); !ok || got != c {
				t.Errorf("code %q is not in normalised form", c)
			}
		}
	})

	t.Run("encoding", func(t *testing.T) {
		t.Parallel()

		// Ten zero bytes, then ten 0xff bytes, and so on.
		raw := bytes.Repeat(append(make([]byte, 10), bytes.Repeat([]byte{0xff}, 10)...), RecoveryCodeCount/2)
		codes, err := newRecoveryCodes(bytes.NewReader(raw))
		if err != nil {
			t.Fatalf("newRecoveryCodes: %v", err)
		}
		if codes[0] != "AAAAAAAAAAAAAAAA" || codes[1] != "7777777777777777" {
			t.Errorf("codes = %q, %q, want sixteen A and sixteen 7", codes[0], codes[1])
		}
	})

	errRead := errors.New("fake read failure")

	tests := []struct {
		name string
		r    io.Reader
		want error
	}{
		{"read error", io.MultiReader(bytes.NewReader(make([]byte, 25)), errReader{errRead}), errRead},
		{"short read", bytes.NewReader(make([]byte, RecoveryCodeCount*10-1)), io.ErrUnexpectedEOF},
		{"empty", bytes.NewReader(nil), io.EOF},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			codes, err := newRecoveryCodes(tt.r)
			if !errors.Is(err, tt.want) || codes != nil {
				t.Errorf("newRecoveryCodes = %q, %v, want no codes and %v", codes, err, tt.want)
			}
		})
	}
}

// errReader fails every read with err.
type errReader struct{ err error }

func (r errReader) Read([]byte) (int, error) { return 0, r.err }

func TestGroupRecoveryCode(t *testing.T) {
	t.Parallel()

	if got := groupRecoveryCode("ABCDEFGHIJKLMN23"); got != "ABCD-EFGH-IJKL-MN23" {
		t.Errorf("groupRecoveryCode = %q, want ABCD-EFGH-IJKL-MN23", got)
	}
}
