// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

// Package overlay serves fixed content for some names of a file system and the
// rest from the file system itself. It is what frontend.InjectMeta returns.
// operator.Inject keeps its own copy, because operator imports envconf only.
// It is internal: the shape is shared, not a contract.
package overlay

import (
	"bytes"
	"io/fs"
	"path"
	"time"
)

// New returns base with the files in place of the names they are keyed by.
// The map is not copied, the caller hands it over. The directory listing of
// base keeps the old sizes.
func New(base fs.FS, files map[string][]byte) fs.FS {
	return overlay{FS: base, files: files}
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
