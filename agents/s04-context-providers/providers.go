package main

// providers.go — two concrete context providers that satisfy ContextProvider.
//
//   FileContextProvider       @file       — read one file, fence its contents
//   CurrentDirContextProvider @currentDir — list the entries of a directory
//
// FileContextProvider is a faithful port of upstream's
// core/context/providers/FileContextProvider.ts: it treats the query as a
// filepath, reads it, and returns a single ContextItem whose Content is the
// file wrapped in a ```lang fenced block, with Name = basename and
// Description = a short relative path. We drop upstream's submenu / fuzzy-find
// (loadSubmenuItems) since s04 is about the getContextItems contract, not the
// picker UI.
//
// CurrentDirContextProvider stands in for upstream's FolderContextProvider —
// but where upstream's @folder runs an embed-and-rank retrieval (that's s05),
// our s04 version just lists the directory so the chapter stays
// network-free and dependency-free. The point both make: a provider can wrap
// any source behind the same one-method interface.

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// compile-time proof both providers implement the interface.
var (
	_ ContextProvider = (*FileContextProvider)(nil)
	_ ContextProvider = (*CurrentDirContextProvider)(nil)
)

// ---------------------------------------------------------------- @file

// FileContextProvider injects the contents of a single file. The query is the
// path to read. baseDir, when set, is prepended to relative queries so a demo
// or test can scope reads to a workspace root (upstream gets this from
// ide.getWorkspaceDirs()).
type FileContextProvider struct {
	baseDir string
}

// NewFileContextProvider builds an @file provider rooted at baseDir (use "" to
// resolve queries against the process working directory).
func NewFileContextProvider(baseDir string) *FileContextProvider {
	return &FileContextProvider{baseDir: baseDir}
}

func (p *FileContextProvider) Name() string        { return "file" }
func (p *FileContextProvider) Title() string       { return "Files" }
func (p *FileContextProvider) Description() string { return "Read a file and inject its contents" }

// GetContextItems reads the file named by query and returns it as one fenced
// ContextItem. Mirrors FileContextProvider.ts getContextItems: read the file,
// derive a basename + short path, and wrap the body in a code fence tagged
// with the relative path (which doubles as a language hint for renderers).
func (p *FileContextProvider) GetContextItems(_ context.Context, query string) ([]ContextItem, error) {
	rel := strings.TrimSpace(query)
	if rel == "" {
		return nil, fmt.Errorf("@file needs a path, e.g. @file path/to/x.go")
	}
	full := rel
	if p.baseDir != "" && !filepath.IsAbs(rel) {
		full = filepath.Join(p.baseDir, rel)
	}

	data, err := os.ReadFile(full)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", rel, err)
	}

	base := filepath.Base(rel)
	return []ContextItem{{
		Name:        base,
		Description: shortPath(rel),
		// ```<relpath>\n<content>\n``` — identical fencing to upstream so the
		// model sees a clearly-delimited, source-attributed block.
		Content: fmt.Sprintf("```%s\n%s\n```", rel, strings.TrimRight(string(data), "\n")),
		URI:     full,
	}}, nil
}

// ---------------------------------------------------------------- @currentDir

// CurrentDirContextProvider injects a listing of a directory's entries. The
// query is the directory to list; empty means baseDir (or ".").
type CurrentDirContextProvider struct {
	baseDir string
}

// NewCurrentDirContextProvider builds a @currentDir provider rooted at baseDir.
func NewCurrentDirContextProvider(baseDir string) *CurrentDirContextProvider {
	return &CurrentDirContextProvider{baseDir: baseDir}
}

func (p *CurrentDirContextProvider) Name() string        { return "currentDir" }
func (p *CurrentDirContextProvider) Title() string       { return "Current Directory" }
func (p *CurrentDirContextProvider) Description() string { return "List the files in a directory" }

// GetContextItems lists dir (query, or baseDir, or ".") and returns one
// ContextItem naming each entry, directories suffixed with "/". This is the
// no-index cousin of upstream's @folder: same interface, simpler body.
func (p *CurrentDirContextProvider) GetContextItems(_ context.Context, query string) ([]ContextItem, error) {
	dir := strings.TrimSpace(query)
	if dir == "" {
		dir = p.baseDir
	}
	if dir == "" {
		dir = "."
	}
	full := dir
	if p.baseDir != "" && !filepath.IsAbs(dir) && dir != p.baseDir {
		full = filepath.Join(p.baseDir, dir)
	}

	entries, err := os.ReadDir(full)
	if err != nil {
		return nil, fmt.Errorf("list %s: %w", dir, err)
	}

	names := make([]string, 0, len(entries))
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() {
			name += "/"
		}
		names = append(names, name)
	}
	sort.Strings(names)

	body := strings.Join(names, "\n")
	if body == "" {
		body = "(empty directory)"
	}
	return []ContextItem{{
		Name:        filepath.Base(strings.TrimRight(full, string(filepath.Separator))),
		Description: fmt.Sprintf("%d entries in %s", len(names), dir),
		Content:     fmt.Sprintf("Files in %s:\n%s", dir, body),
		URI:         full,
	}}, nil
}

// shortPath returns at most the last two path segments — a compact subtitle
// like "context/main.go" (upstream's getUriDescription last2Parts).
func shortPath(p string) string {
	p = filepath.ToSlash(p)
	parts := strings.Split(p, "/")
	if len(parts) <= 2 {
		return p
	}
	return strings.Join(parts[len(parts)-2:], "/")
}
