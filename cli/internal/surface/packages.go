package surface

import (
	"path"
	"path/filepath"
	"slices"

	"github.com/joaoprofile/gofi/cli/internal/config"
	"github.com/joaoprofile/gofi/cli/internal/role"
)

// Manifest is a package.json of the project, and the plan's layer that owns
// it: a screen's, its own; a Node backend's is every layer's.
type Manifest struct{ Path, Layer string }

// Manifests are the package.json of each UI surface and of a Node backend.
func Manifests(cfg *config.GofiConfig) []Manifest {
	var out []Manifest
	add := func(dir, layer string) {
		p := path.Join(filepath.ToSlash(dir), "package.json")
		if !slices.ContainsFunc(out, func(m Manifest) bool { return m.Path == p }) {
			out = append(out, Manifest{p, layer})
		}
	}
	for _, s := range cfg.UISurfaces() {
		add(s.Surface.Path, role.LayerUI)
	}
	if cfg.Backend != nil && cfg.Backend.Language == config.LanguageNodeJS {
		add(cfg.Backend.Path, "")
	}
	return out
}

// DependencyDirs are the dependency folders a worktree links to the
// project's: each UI surface's node_modules, and a Node backend's.
func DependencyDirs(cfg *config.GofiConfig, root string) []string {
	var dirs []string
	for _, m := range Manifests(cfg) {
		rel := path.Join(path.Dir(m.Path), "node_modules")
		if fileExists(filepath.Join(root, filepath.FromSlash(rel))) {
			dirs = append(dirs, rel)
		}
	}
	return dirs
}

// LockOf is the package manager whose lockfile a folder holds; empty when it
// holds none.
func LockOf(dir string) string {
	for _, l := range []struct{ file, pm string }{{"yarn.lock", "yarn"}, {"pnpm-lock.yaml", "pnpm"}, {"package-lock.json", "npm"}} {
		if fileExists(filepath.Join(dir, l.file)) {
			return l.pm
		}
	}
	return ""
}
