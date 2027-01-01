package delivery

import (
	"context"
	"encoding/json"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/joaoprofile/gofi/cli/internal/config"
	"github.com/joaoprofile/gofi/cli/internal/loop"
	"github.com/joaoprofile/gofi/cli/internal/pack"
	"github.com/joaoprofile/gofi/cli/internal/sensor"
	"github.com/joaoprofile/gofi/cli/internal/surface"
	"github.com/joaoprofile/gofi/cli/internal/worktree"
)

// nodeDependencies are the dependencies a run adds to the project's
// package.json files.
type nodeDependencies struct {
	work      string
	manifests []surface.Manifest
	// links are the node_modules the run's worktree links to the project's.
	links []string
}

// MissingPackages are the packages a tree's manifests ask for, new since its
// commit, that no node_modules has.
func MissingPackages(ctx context.Context, work string, cfg *config.GofiConfig) []string {
	return nodeDependencies{work: work, manifests: surface.Manifests(cfg)}.missing(ctx)
}

// declared are the packages a package.json asks for, by name.
func declared(data []byte) map[string]string {
	var pkg struct {
		Dependencies         map[string]string `json:"dependencies"`
		DevDependencies      map[string]string `json:"devDependencies"`
		OptionalDependencies map[string]string `json:"optionalDependencies"`
		PeerDependencies     map[string]string `json:"peerDependencies"`
	}
	// One that does not parse asks for nothing: the sensors refuse it.
	if json.Unmarshal(data, &pkg) != nil {
		return nil
	}
	out := map[string]string{}
	for _, group := range []map[string]string{pkg.PeerDependencies, pkg.OptionalDependencies, pkg.DevDependencies, pkg.Dependencies} {
		for name, spec := range group {
			out[name] = spec
		}
	}
	return out
}

func (n nodeDependencies) Added(ctx context.Context) []loop.Dependency {
	var out []loop.Dependency
	for _, m := range n.manifests {
		data, err := os.ReadFile(filepath.Join(n.work, filepath.FromSlash(m.Path)))
		if err != nil {
			continue
		}
		base, ok := worktree.Committed(ctx, n.work, m.Path)
		if !ok {
			return nil // no commit to say what the project already had
		}
		had := declared(base)
		now := declared(data)
		names := make([]string, 0, len(now))
		for name, spec := range now {
			if was, ok := had[name]; !ok || was != spec {
				names = append(names, name)
			}
		}
		slices.Sort(names)
		for _, name := range names {
			out = append(out, loop.Dependency{Manifest: m.Path, Name: name, Spec: now[name], Layer: m.Layer})
		}
	}
	return out
}

// missing are the added dependencies with no folder in node_modules yet.
func (n nodeDependencies) missing(ctx context.Context) []string {
	var out []string
	for _, d := range n.Added(ctx) {
		if !hasPackage(n.work, d) {
			out = append(out, d.String())
		}
	}
	return out
}

// Install runs the project's package manager where the manifest is, with the
// packages' install scripts off. In a worktree the node_modules under it are
// links to the project's own: they are taken away first, so the install
// writes the run's folder and never the person's, and put back where the
// install left nothing.
func (n nodeDependencies) Install(ctx context.Context, manifest string) loop.SensorResult {
	dir := path.Dir(manifest)
	command, root := n.installer(dir)
	type link struct{ path, target string }
	var unlinked []link
	for _, l := range n.links {
		if root != "." && !strings.HasPrefix(l, root+"/") {
			continue
		}
		p := filepath.Join(n.work, filepath.FromSlash(l))
		if target, err := os.Readlink(p); err == nil && os.Remove(p) == nil {
			unlinked = append(unlinked, link{p, target})
		}
	}
	res := sensor.Runner{Root: n.work, Commands: map[string]pack.Command{
		loop.StageDependencies: {Run: "cd " + dir + " && " + command, Format: pack.FormatExit},
	}}.Run(ctx, []string{loop.StageDependencies})
	failed := len(res.Failed) > 0 || ctx.Err() != nil
	for _, l := range unlinked {
		if failed {
			_ = os.RemoveAll(l.path)
		}
		if _, err := os.Lstat(l.path); os.IsNotExist(err) {
			_ = os.Symlink(l.target, l.path)
		}
	}
	for i := range res.Findings {
		res.Findings[i].File = manifest
	}
	return res
}

// installer is the install command of a folder's package manager, and the
// folder its lockfile is in — the folder itself, or the workspace above it.
// The lockfile is brought up to date with the manifest, never made where the
// project keeps none.
func (n nodeDependencies) installer(dir string) (command, root string) {
	pm := ""
	for root = dir; ; root = path.Dir(root) {
		if pm = surface.LockOf(filepath.Join(n.work, filepath.FromSlash(root))); pm != "" || root == "." {
			break
		}
	}
	switch pm {
	case "yarn":
		if fileExists(filepath.Join(n.work, filepath.FromSlash(root), ".yarnrc.yml")) {
			return "yarn install --no-immutable --mode=skip-build", root
		}
		return "yarn install --ignore-scripts --non-interactive", root
	case "pnpm":
		return "pnpm install --ignore-scripts --no-frozen-lockfile", root
	case "npm":
		return "npm install --ignore-scripts --no-audit --no-fund", root
	}
	return "npm install --ignore-scripts --no-audit --no-fund --no-package-lock", dir
}
