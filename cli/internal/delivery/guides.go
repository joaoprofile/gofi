package delivery

import (
	"os"
	"path/filepath"
	"slices"

	"github.com/joaoprofile/gofi/cli/internal/layout"
	"github.com/joaoprofile/gofi/cli/internal/pack"
	"github.com/joaoprofile/gofi/cli/internal/role"
)

// layerGuides are the SDK's summaries of the language's layers — its
// knowledge/layer-<name>.md, the layers as the language's pack names them —
// that the project has, by the plan's layer each is part of and in the order
// a plan takes them. A role that implements starts from the ones of its
// layer: the skills named them by the plan's layer, a name no file has
// (0004, O2).
func layerGuides(work string, p *pack.Pack, lang string) map[string][]string {
	if p == nil || lang == "" {
		return nil
	}
	out := map[string][]string{}
	for _, l := range p.Layers {
		if !slices.Contains(role.Layers, l.Plan) {
			continue
		}
		rel := layout.SDK().Path(lang, "knowledge", "layer-"+l.Name+".md")
		if _, err := os.Stat(filepath.Join(work, filepath.FromSlash(rel))); err != nil {
			continue
		}
		if !slices.Contains(out[l.Plan], rel) {
			out[l.Plan] = append(out[l.Plan], rel)
		}
	}
	return out
}
