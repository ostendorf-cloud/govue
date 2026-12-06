// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package operator

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"path"
	"strings"
	"time"
)

// DefaultFile is the file [Operator.Inject] fills when no file is named.
const DefaultFile = "index.html"

// Inject returns build with the operator written in place of placeholder in
// each of files, or in DefaultFile when none is named. The page carries the
// placeholder as the content of a meta tag in double quotes, for example
// content="__MYSITE_OPERATOR__", and reads the JSON of [Operator.AttributeValue]
// back from the tag. The placeholder must sit inside a quoted attribute,
// because the escaping is for quoted attributes: in an unquoted one a space in
// a value would split the attribute. Inject replaces every occurrence and does
// not check where it sits.
//
// Inject refuses an invalid operator, an empty placeholder, a file that is
// missing and a file that does not carry the placeholder, because such a build
// would serve an imprint without an operator. An error names the file and
// never a value. The result serves the changed files from memory and every
// other name from build, and the directory listing of build keeps the old
// sizes. It is meant for the build handed to frontend.Config.Build.
func (o Operator) Inject(build fs.FS, placeholder string, files ...string) (fs.FS, error) {
	if placeholder == "" {
		return nil, errors.New("operator: the placeholder must not be empty")
	}
	if len(files) == 0 {
		files = []string{DefaultFile}
	}
	value, err := o.AttributeValue()
	if err != nil {
		return nil, err
	}
	replaced := make(map[string][]byte, len(files))
	for _, name := range files {
		raw, err := fs.ReadFile(build, name)
		if err != nil {
			return nil, fmt.Errorf("operator: read %s: %w", name, err)
		}
		if !bytes.Contains(raw, []byte(placeholder)) {
			return nil, fmt.Errorf("operator: %s does not carry the placeholder %s", name, placeholder)
		}
		replaced[name] = []byte(strings.ReplaceAll(string(raw), placeholder, value))
	}
	return withFiles(build, replaced), nil
}

// withFiles returns build with files served from memory. When build is
// already an overlay of this package, the result is one overlay over the same
// base with both sets of files, the newer content winning, so [Operator.Fill]
// and [Operator.Inject] on one file add no second layer.
func withFiles(build fs.FS, files map[string][]byte) fs.FS {
	prev, ok := build.(overlay)
	if !ok {
		return overlay{FS: build, files: files}
	}
	merged := maps.Clone(prev.files)
	maps.Copy(merged, files)
	return overlay{FS: prev.FS, files: merged}
}

// overlay serves fixed content for some names and the build for the rest.
type overlay struct {
	fs.FS

	files map[string][]byte
}

// Open answers a replaced file from memory and delegates every other name.
func (o overlay) Open(name string) (fs.File, error) {
	content, ok := o.files[name]
	if !ok {
		return o.FS.Open(name)
	}
	return &memFile{Reader: *bytes.NewReader(content), name: name}, nil
}

// memFile is a regular, read only file with fixed content. It is its own
// fs.FileInfo. bytes.Reader supplies Read and Size.
type memFile struct {
	bytes.Reader

	name string
}

// Stat returns the file itself as its info.
func (f *memFile) Stat() (fs.FileInfo, error) { return f, nil }

// Close does nothing, the content lives in memory.
func (f *memFile) Close() error { return nil }

// Name is the name of the file in the build.
func (f *memFile) Name() string { return path.Base(f.name) }

// Mode is a read only regular file.
func (f *memFile) Mode() fs.FileMode { return 0o444 }

// ModTime is the zero time, the content has no file of its own.
func (f *memFile) ModTime() time.Time { return time.Time{} }

// IsDir is false.
func (f *memFile) IsDir() bool { return false }

// Sys has no underlying data source.
func (f *memFile) Sys() any { return nil }
