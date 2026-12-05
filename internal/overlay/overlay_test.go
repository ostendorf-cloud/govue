// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package overlay_test

import (
	"errors"
	"io/fs"
	"testing"
	"testing/fstest"

	"github.com/ostendorf-cloud/govue/internal/overlay"
)

func TestNew(t *testing.T) {
	t.Parallel()

	base := fstest.MapFS{
		"index.html":    {Data: []byte("old")},
		"assets/app.js": {Data: []byte("console.log(1)")},
	}
	got := overlay.New(base, map[string][]byte{"index.html": []byte("new content")})

	raw, err := fs.ReadFile(got, "index.html")
	if err != nil || string(raw) != "new content" {
		t.Fatalf("index.html = %q, %v", raw, err)
	}
	info, err := fs.Stat(got, "index.html")
	if err != nil {
		t.Fatalf("Stat: %v", err)
	}
	if info.Name() != "index.html" || info.Size() != int64(len("new content")) || info.IsDir() || !info.Mode().IsRegular() {
		t.Errorf("info = %v", info)
	}
	nested := overlay.New(base, map[string][]byte{"assets/app.js": []byte("x")})
	if info, err := fs.Stat(nested, "assets/app.js"); err != nil || info.Name() != "app.js" {
		t.Errorf("nested stat = %v, %v", info, err)
	}
	if asset, err := fs.ReadFile(got, "assets/app.js"); err != nil || string(asset) != "console.log(1)" {
		t.Errorf("asset = %q, %v", asset, err)
	}
	if _, err := fs.ReadFile(got, "missing.html"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("err = %v, want fs.ErrNotExist", err)
	}
	if orig, _ := fs.ReadFile(base, "index.html"); string(orig) != "old" {
		t.Errorf("the base changed")
	}
}
