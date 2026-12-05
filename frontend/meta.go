// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package frontend

import (
	"errors"
	"fmt"
	"html"
	"io/fs"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/ostendorf-cloud/govue/internal/htmlhead"
	"github.com/ostendorf-cloud/govue/internal/overlay"
)

// maxMetaNameLength is the longest name InjectMeta accepts.
const maxMetaNameLength = 64

// The refusals of InjectMeta. Each error wraps one of them and names the
// file or the rule, never the value.
var (
	errMetaName      = errors.New("the meta name must be 1 to 64 ASCII letters, digits, dots, dashes or underscores")
	errMetaValue     = errors.New("the meta value must be valid UTF-8 without control characters")
	errMetaNoHead    = errors.New("the file has no head element")
	errMetaDuplicate = errors.New("the file already carries the meta tag")
)

// InjectMeta returns build with one configured value written into each of
// files as a meta tag, or into index.html when none is named:
//
//	<meta name="name" content="value">
//
// The tag sits right after the opening head tag. The value is escaped for a
// double quoted attribute, so a quote, an ampersand or a bracket in it can
// not break the page. A script reads it back with the Vue function
// readMeta(name), exported from the web package, or with
// document.querySelector. The value is public: it is part of every page
// served, so it never holds a secret.
//
// An empty value injects nothing and returns build as it is, the files are
// not read. That makes an optional deployment value, such as an analytics
// website id, a plain call. The name is checked either way, since a wrong
// name is a mistake of the code and not of the deployment.
//
// InjectMeta refuses a name outside 1 to 64 ASCII letters,
// digits, dots, dashes and underscores, a value that is not valid UTF-8 or
// holds a control character, a file that is missing, a file without a head
// element, and a file that already carries a tag this function wrote for the
// same name. It does not look for a tag a person wrote by hand, with another
// attribute order or case. A second call for another name is fine and
// writes a second tag. An error names the file and never the value.
//
// The result serves the changed files from memory and every other name from
// build, and the directory listing of build keeps the old sizes. It reads
// the files once, so a changed value reaches the pages with the next start.
// A site that serves index.html for every route sets AppConfig.NoStore so no
// cache keeps the old one. It is meant for the build handed to Config.Build.
func InjectMeta(build fs.FS, name, value string, files ...string) (fs.FS, error) {
	if !validMetaName(name) {
		return nil, fmt.Errorf("frontend: inject meta: %w", errMetaName)
	}
	if value == "" {
		return build, nil
	}
	if !utf8.ValidString(value) || strings.ContainsFunc(value, unicode.IsControl) {
		return nil, fmt.Errorf("frontend: inject meta %s: %w", name, errMetaValue)
	}
	if len(files) == 0 {
		files = []string{indexFile}
	}
	opening := `<meta name="` + name + `" content="`
	tag := opening + html.EscapeString(value) + `">`
	replaced := make(map[string][]byte, len(files))
	for _, file := range files {
		raw, err := fs.ReadFile(build, file)
		if err != nil {
			return nil, fmt.Errorf("frontend: inject meta %s: read %s: %w", name, file, err)
		}
		page := string(raw)
		if strings.Contains(page, opening) {
			return nil, fmt.Errorf("frontend: inject meta %s: %s: %w", name, file, errMetaDuplicate)
		}
		at := htmlhead.AfterHeadTag(page)
		if at < 0 {
			return nil, fmt.Errorf("frontend: inject meta %s: %s: %w", name, file, errMetaNoHead)
		}
		replaced[file] = []byte(page[:at] + tag + page[at:])
	}
	return overlay.New(build, replaced), nil
}

// validMetaName reports whether name is a safe, plain meta name.
func validMetaName(name string) bool {
	if name == "" || len(name) > maxMetaNameLength {
		return false
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		case c == '.', c == '-', c == '_':
		default:
			return false
		}
	}
	return true
}
