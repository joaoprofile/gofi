package surface

import (
	"path/filepath"
	"strings"

	"github.com/joaoprofile/gofi/cli/internal/config"
	"github.com/joaoprofile/gofi/cli/internal/contract"
	"github.com/joaoprofile/gofi/cli/internal/docs"
	"github.com/joaoprofile/gofi/cli/internal/i18n"
)

// EnvSide limits what the verify tool senses to one side of a change,
// while the other is being written in another tree: backend, or ui.
const EnvSide = "GOFI_VERIFY_SIDE"

// Side are the surfaces of a change one side of it senses; all of them with
// no side.
func Side(surfaces []string, side string) []string {
	if side == "" {
		return surfaces
	}
	var out []string
	for _, s := range surfaces {
		if (s == Backend) == (side == Backend) {
			out = append(out, s)
		}
	}
	if len(out) == 0 {
		return surfaces
	}
	return out
}

// Touched are the surfaces a change touches, as its proposal declares; a
// proposal that declares none touches the project's first surface.
func Touched(cfg *config.GofiConfig, root, change string) ([]string, error) {
	all, err := contract.Docs(root)
	if err != nil {
		return nil, err
	}
	var surfaces []string
	for _, c := range contract.Changes(all) {
		if c.ID == change {
			surfaces = c.Surfaces
		}
	}
	if len(surfaces) == 0 {
		if project := Names(cfg); len(project) > 0 {
			surfaces = project[:1]
		}
	}
	return surfaces, nil
}

// Findings are what the project's surfaces ask of a change, beyond the
// contract's own rules (0004, O5). In a project with a screen and another
// surface that holds code, a change says which it touches: saying nothing,
// it was delivered as a change of the first — the backend —, and its screen
// was never implemented. And a change that touches a screen says, in its
// design, what the screen is: the section Interface. Both are errors, so the
// change is not approved without them; on a change already sealed they are
// warnings — it was approved before the rule, and still runs.
func Findings(cfg *config.GofiConfig, all, picked []contract.Doc) []docs.Finding {
	project := Names(cfg)
	var out []docs.Finding
	for _, d := range picked {
		if d.Kind != contract.KindChange {
			continue
		}
		state, _ := contract.SealOf(d)
		blocks := state != contract.Sealed
		touches := d.Front.List(contract.FieldSurfaces)
		if len(touches) == 0 {
			if len(project) >= 2 {
				// What is refused is the silence that loses a screen: code
				// in a backend and a screen, or in two screens. A backend
				// with its pipeline alone is warned about, as it was.
				out = append(out, docs.Finding{Path: d.Path, Error: blocks && ambiguousScreens(project), Message: i18n.T("spec.check.surfaces", contract.FieldSurfaces, strings.Join(project, ", "))})
			}
			if len(project) > 0 {
				touches = project[:1]
			}
		}
		var screens []string
		for _, s := range touches {
			if s == Web || s == Mobile {
				screens = append(screens, s)
			}
		}
		if len(screens) == 0 {
			continue
		}
		for _, design := range all {
			if design.Kind == contract.KindDesign && design.Change == d.Change && !hasSection(design.Body, interfaceSection) {
				out = append(out, docs.Finding{Path: design.Path, Error: blocks, Message: i18n.T("spec.check.interface", strings.Join(screens, ", "), interfaceSection)})
			}
		}
	}
	return out
}

// Blocking are the surface findings that keep the documents of a
// change from being approved, read against the project at root; none for a
// tree with no .gofi.yaml to say what surfaces it has.
func Blocking(root string, all, picked []contract.Doc) []docs.Finding {
	cfg, err := config.Load(filepath.Join(root, config.FileName))
	if err != nil || cfg == nil {
		return nil
	}
	var out []docs.Finding
	for _, f := range Findings(cfg, all, picked) {
		if f.Error {
			out = append(out, f)
		}
	}
	return out
}

// ambiguousScreens reports whether a project's surfaces leave a change that
// names none between a screen and something else: a screen, and at least one
// other surface that holds code.
func ambiguousScreens(project []string) bool {
	code, screens := 0, 0
	for _, s := range project {
		switch s {
		case Web, Mobile:
			screens++
			code++
		case Backend:
			code++
		}
	}
	return screens > 0 && code >= 2
}

// interfaceSection is where a change's design says what its screens are.
const interfaceSection = "## Interface"

// hasSection reports whether a document's body has a heading, outside a
// code fence.
func hasSection(body []string, heading string) bool {
	fenced := false
	for _, ln := range body {
		if strings.HasPrefix(strings.TrimSpace(ln), "```") {
			fenced = !fenced
		}
		if !fenced && strings.TrimSpace(ln) == heading {
			return true
		}
	}
	return false
}
