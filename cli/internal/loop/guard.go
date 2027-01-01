package loop

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/joaoprofile/gofi/cli/internal/role"
)

// skipDirs are folders no source of the project lives in.
var skipDirs = map[string]bool{".git": true, ".gofi": true, ".claude": true, "node_modules": true, "vendor": true}

// guard is what a role must not change among the source files of a tree.
type guard struct {
	keep func(string) bool
	// adds lets a file the turn made among them stay. The test role's
	// fixtures and fakes are code by their name, and the tests it wrote do
	// not compile without them: undone, the run paid for tests no repair
	// could fix (0004, §2.5). What it may not is change or remove the code
	// that was there.
	adds bool
}

// guarded are the source files of a tree that a role must not change: the
// tests, for a role that implements; the code, for the role that writes the
// tests; all of them, for a role that writes no code — the plan, the triage,
// the delivery. Who writes the code never writes the test that judges it
// (0002, D12, D17). Nil when the role's stage guards nothing or the pack
// says nothing of the language's files.
func (r *Runner) guarded(rl role.Role, s *State) *guard {
	if r.IsTest == nil || r.IsSource == nil {
		return nil
	}
	isTest := r.isTest(s)
	switch rl.Contract.Stage {
	case "implement":
		// The repair is not guarded: it fixes a test that does not compile,
		// without changing what it proves.
		keep := isTest
		if r.side != "" {
			// Beside another, a role writes its own side alone: the other's
			// is being written now, in another tree.
			keep = func(p string) bool {
				side := r.fileSide(p)
				return isTest(p) || side != "" && side != r.side
			}
		}
		return &guard{keep: keep}
	case "test":
		return &guard{keep: func(p string) bool { return r.IsSource(p) && !isTest(p) }, adds: true}
	case "plan", "triage", "deliver", "learn":
		return &guard{keep: r.IsSource}
	}
	return nil
}

// isTest says a file is a test of this run: one by the language's naming, or
// one the test role made in support of its tests — the implementation does
// not change it, and what is found in it is the test role's to fix. Nil when
// the pack says nothing of the language's tests.
func (r *Runner) isTest(s *State) func(string) bool {
	if r.IsTest == nil {
		return nil
	}
	return func(f string) bool {
		return r.IsTest(f) || slices.Contains(s.TestSupport, strings.TrimPrefix(filepath.ToSlash(f), "./"))
	}
}

// snapshot reads the files of a tree that keep says are guarded.
func snapshot(dir string, keep func(string) bool) map[string][]byte {
	out := map[string][]byte{}
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if p != dir && skipDirs[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		rel, _ := filepath.Rel(dir, p)
		rel = filepath.ToSlash(rel)
		if keep(rel) {
			if b, err := os.ReadFile(p); err == nil {
				out[rel] = b
			}
		}
		return nil
	})
	return out
}

// restore puts back what a turn changed among the guarded files — content
// as it was, files it made removed — and reports which. A guard that lets
// the turn add leaves the files it made, and reports them apart.
func restore(dir string, before map[string][]byte, g *guard) (changed, added []string) {
	after := snapshot(dir, g.keep)
	for rel, b := range after {
		old, was := before[rel]
		switch {
		case !was && g.adds:
			added = append(added, rel)
		case !was || !bytes.Equal(old, b):
			changed = append(changed, rel)
		}
	}
	for rel := range before {
		if _, ok := after[rel]; !ok {
			changed = append(changed, rel)
		}
	}
	sort.Strings(changed)
	for _, rel := range changed {
		abs := filepath.Join(dir, filepath.FromSlash(rel))
		if old, ok := before[rel]; ok {
			_ = os.MkdirAll(filepath.Dir(abs), 0o755)
			_ = os.WriteFile(abs, old, 0o644)
		} else {
			_ = os.Remove(abs)
		}
	}
	sort.Strings(added)
	return changed, added
}

func joinFiles(files []string) string { return strings.Join(files, ", ") }
