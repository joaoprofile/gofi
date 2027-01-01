package stage

import (
	"errors"
	"fmt"
	"os"
	"path"
	"strconv"

	"github.com/joaoprofile/gofi/cli/internal/config"
	"github.com/joaoprofile/gofi/cli/internal/contract"
	"github.com/joaoprofile/gofi/cli/internal/i18n"
	"github.com/joaoprofile/gofi/cli/internal/loop"
	"github.com/joaoprofile/gofi/cli/internal/pack"
	"github.com/joaoprofile/gofi/cli/internal/surface"
	"github.com/joaoprofile/gofi/cli/internal/trace"
)

// TraceCommand is gofi's own stage too (0002, D10, S5): every requirement
// the change adds or modifies has the code that implements it, every
// scenario its test — a gap is a finding at the scenario, in SARIF.
func TraceCommand(change, run string) pack.Command {
	exe, err := os.Executable()
	if err != nil {
		return pack.Command{}
	}
	report := path.Join(loop.RunsDir, run, "trace.sarif")
	return pack.Command{Run: fmt.Sprintf("%s trace %s --report %s", strconv.Quote(exe), change, report), Format: pack.FormatSARIF, Report: report}
}

// Trace is the trace matrix of a change or a context.
func Trace(root string, cfg *config.GofiConfig, ref string) ([]trace.Row, error) {
	all, err := contract.Docs(root)
	if err != nil {
		return nil, err
	}
	sources, err := traceSources(all, ref)
	if err != nil {
		return nil, err
	}
	marks, err := surface.Marks(root, cfg)
	if err != nil {
		return nil, err
	}
	return trace.Matrix(sources, marks), nil
}

// traceSources are what a reference traces: the requirements a change adds
// or modifies, by context, or a context's living spec.
func traceSources(all []contract.Doc, ref string) ([]trace.Source, error) {
	var out []trace.Source
	for _, d := range all {
		if d.Kind != contract.KindDelta || d.Change != ref {
			continue
		}
		src := trace.Source{Context: d.Context, Doc: d.Path}
		for _, s := range contract.DeltaSections(d) {
			if s.Op == contract.OpAdded || s.Op == contract.OpModified {
				src.Requirements = append(src.Requirements, s.Requirements...)
			}
		}
		out = append(out, src)
	}
	if len(out) > 0 {
		return out, nil
	}
	for _, d := range all {
		if d.Kind == contract.KindSpec && d.Change == "" && d.Context == ref {
			out = append(out, trace.Source{Context: d.Context, Doc: d.Path, Requirements: contract.Requirements(d)})
		}
	}
	if len(out) == 0 {
		return nil, errors.New(i18n.T("trace.unknown", ref))
	}
	return out, nil
}

// Gaps are the gaps of a trace as the trace stage refuses them: each
// at the scenario, or the requirement, nothing answers for.
func Gaps(gaps []trace.Row) []Refusal {
	var out []Refusal
	for _, g := range gaps {
		out = append(out, Refusal{Rule: "gofi:" + g.Need() + " " + g.Context + "/" + g.ID, URI: g.Doc, Line: g.Line, Message: gapMessage(g)})
	}
	return out
}

func gapMessage(r trace.Row) string {
	if r.Scenario {
		return fmt.Sprintf("o cenário %s/%s (%s) não tem teste: escreva-o com gofi:tests %s num arquivo de teste", r.Context, r.ID, r.Title, r.ID)
	}
	return fmt.Sprintf("o requisito %s/%s (%s) não tem quem o implemente: marque o símbolo que o realiza com gofi:implements %s", r.Context, r.ID, r.Title, r.ID)
}
