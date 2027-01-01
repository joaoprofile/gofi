// Package surface is what a project is made of, by where its code is: the
// backend and each UI surface, each with the pack that says what in it is
// source and what is a test (decision 0004, O5 to O7). The trace, the
// integrity stage and the guard of a turn read the whole project through
// it; read through the backend's pack alone, a screen had no test gofi knew
// of and no requirement it could be traced to.
package surface

import (
	"path"
	"strings"

	"github.com/joaoprofile/gofi/cli/internal/pack"
)

// The kinds of surface, as a change's proposal names what it touches.
const (
	Backend = "backend"
	Web     = "web"
	Mobile  = "mobile"
)

// UI is the pack of a UI surface. Every framework a surface may declare is
// TypeScript or JavaScript underneath, so one pack reads them all; a
// context's screens live in a folder of its name, under the roots the UI
// role writes to.
var UI = &pack.Pack{
	Schema:   pack.Schema,
	Language: "ui",
	Tests: []string{"*.test.ts", "*.test.tsx", "*.test.js", "*.test.jsx",
		"*.spec.ts", "*.spec.tsx", "*.spec.js", "*.spec.jsx"},
	Sources: []string{"*.ts", "*.tsx", "*.js", "*.jsx", "*.vue", "*.svelte", "*.astro"},
	Skips: []string{"it.skip(", "test.skip(", "describe.skip(", "xit(", "xtest(", "xdescribe(",
		"it.todo(", "test.todo("},
	Asserts:  []string{"expect("},
	Contexts: pack.Patterns{"src/features/{context}/", "src/pages/{context}/", "features/{context}/", "pages/{context}/"},
}

// Part is one surface of a project.
type Part struct {
	// Name is the surface as .gofi.yaml names it: backend, frontend, mobile,
	// or an extra surface's own name.
	Name string
	// Kind is what a change says to touch it: backend, web or mobile.
	Kind string
	// Dir is its folder, slash-separated from the project root; empty, the
	// root.
	Dir  string
	Pack *pack.Pack
}

// Tree is a project's surfaces.
type Tree []Part

// Of is the surface a file of the project is in — the one with the deepest
// folder that holds it — and the file's path within it; nil when none does.
func (t Tree) Of(file string) (*Part, string) {
	file = clean(file)
	var best *Part
	rel := ""
	for i := range t {
		dir := clean(t[i].Dir)
		in := file
		if dir != "" {
			if !strings.HasPrefix(file, dir+"/") {
				continue
			}
			in = strings.TrimPrefix(file, dir+"/")
		}
		if best == nil || len(dir) > len(clean(best.Dir)) {
			best, rel = &t[i], in
		}
	}
	return best, rel
}

// IsSource reports whether a file is code or test of the surface it is in.
func (t Tree) IsSource(file string) bool {
	p, rel := t.Of(file)
	return p != nil && p.Pack.IsSource(rel)
}

// IsTest reports whether a file is a test of the surface it is in.
func (t Tree) IsTest(file string) bool {
	p, rel := t.Of(file)
	return p != nil && p.Pack.IsTest(rel)
}

// IsTestOf reports whether a file is a test of a surface of that kind.
func (t Tree) IsTestOf(kind string) func(file string) bool {
	return func(file string) bool {
		p, rel := t.Of(file)
		return p != nil && p.Kind == kind && p.Pack.IsTest(rel)
	}
}

// PackOf is the pack of the surface a file is in; nil when none holds it.
func (t Tree) PackOf(file string) *pack.Pack {
	if p, _ := t.Of(file); p != nil {
		return p.Pack
	}
	return nil
}

// KindOf is the kind of the surface a source file is in; empty for a file
// that is no surface's source.
func (t Tree) KindOf(file string) string {
	if p, rel := t.Of(file); p != nil && p.Pack.IsSource(rel) {
		return p.Kind
	}
	return ""
}

// Forkable reports whether the backend and the screens can be told apart by
// folder: two surfaces in the same one cannot be written in two trees and
// joined.
func (t Tree) Forkable() bool {
	backend, ui := false, false
	dirs := map[string]bool{}
	for _, p := range t {
		dir := clean(p.Dir)
		if dirs[dir] {
			return false
		}
		dirs[dir] = true
		if p.Kind == Backend {
			backend = true
		} else {
			ui = true
		}
	}
	return backend && ui
}

func clean(p string) string {
	p = path.Clean(strings.ReplaceAll(p, "\\", "/"))
	p = strings.TrimPrefix(p, "./")
	if p == "." {
		return ""
	}
	return strings.Trim(p, "/")
}
