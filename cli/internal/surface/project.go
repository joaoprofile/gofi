package surface

import (
	"slices"

	"github.com/joaoprofile/gofi/cli/internal/config"
	"github.com/joaoprofile/gofi/cli/internal/pack"
	"github.com/joaoprofile/gofi/cli/internal/trace"
)

// BackendPack is the backend language's pack, bound to the project's
// module: where its context's code is, in a language whose folders follow
// its packages.
func BackendPack(cfg *config.GofiConfig) (*pack.Pack, error) {
	p, err := pack.Load(BackendLanguage(cfg))
	if err != nil || p == nil || cfg.Backend == nil {
		return p, err
	}
	return p.Bind(cfg.Backend.Module), nil
}

// Names are the surfaces a project has, backend first: what a change can
// touch.
func Names(cfg *config.GofiConfig) []string {
	var out []string
	if cfg.Backend != nil {
		out = append(out, Backend)
	}
	for _, s := range cfg.UISurfaces() {
		out = append(out, Kind(s.Name))
	}
	if cfg.Ops != nil {
		out = append(out, "infra")
	}
	return out
}

// backendPath is the backend's folder; empty for a project with none.
func backendPath(cfg *config.GofiConfig) string {
	if cfg == nil || cfg.Backend == nil {
		return ""
	}
	return cfg.Backend.Path
}

// BackendLanguage returns the project's backend language, or "" for a
// front-only project.
func BackendLanguage(cfg *config.GofiConfig) string {
	// A nil config is not just "no backend": it is what a .gofi.yaml that
	// fails to validate loads as, and every caller that shrugs off that error
	// lands here.
	if cfg == nil || cfg.Backend == nil {
		return ""
	}
	return cfg.Backend.Language
}

// HasGraph reports whether this project keeps a code graph. One with no
// backend still does when it declares a UI surface: an Angular repository is
// a code base like any other.
func HasGraph(cfg *config.GofiConfig) bool {
	if cfg == nil || !cfg.Graph.On() {
		return false
	}
	return BackendLanguage(cfg) != "" || slices.ContainsFunc(cfg.UISurfaces(), func(s config.NamedSurface) bool { return s.Surface.Path != "" })
}

// TreeOf is the project by its surfaces: the backend, read by its
// language's pack, and each UI surface of .gofi.yaml, by the UI's. What is
// source and what is a test of a file is said by the surface it is in.
func TreeOf(cfg *config.GofiConfig) (Tree, error) {
	var t Tree
	if cfg == nil {
		return t, nil
	}
	if cfg.Backend != nil {
		lp, err := BackendPack(cfg)
		if err != nil {
			return nil, err
		}
		if lp != nil {
			t = append(t, Part{Name: Backend, Kind: Backend, Dir: cfg.Backend.Path, Pack: lp})
		}
	}
	for _, s := range cfg.UISurfaces() {
		t = append(t, Part{Name: s.Name, Kind: Kind(s.Name), Dir: s.Surface.Path, Pack: UI})
	}
	return t, nil
}

// Kind is what a change says to touch a UI surface of that name: the
// mobile block is mobile, every other one a web surface.
func Kind(name string) string {
	if name == "mobile" {
		return Mobile
	}
	return Web
}

// Marks are the trace directives of every surface of the project.
func Marks(root string, cfg *config.GofiConfig) ([]trace.Mark, error) {
	tree, err := TreeOf(cfg)
	if err != nil {
		return nil, err
	}
	var out []trace.Mark
	for _, p := range tree {
		marks, err := trace.Scan(root, p.Dir, p.Pack)
		if err != nil {
			return nil, err
		}
		out = append(out, marks...)
	}
	return out, nil
}
