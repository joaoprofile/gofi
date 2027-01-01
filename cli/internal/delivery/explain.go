package delivery

import (
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/joaoprofile/gofi/cli/internal/config"
	"github.com/joaoprofile/gofi/cli/internal/i18n"
	"github.com/joaoprofile/gofi/cli/internal/layout"
	"github.com/joaoprofile/gofi/cli/internal/loop"
	"github.com/joaoprofile/gofi/cli/internal/role"
)

// Explain shows, without running anything, what a change's run would
// dispatch: its facts, and at each agent node of the flow the roles of its
// stage, whether each runs and why (0002, D18). A node past the sensors is
// read as the sensors left it green — the only way the flow reaches it.
func Explain(out io.Writer, root string, cfg *config.GofiConfig, change, flowName string) error {
	if _, err := sealedChange(root, change); err != nil {
		return err
	}
	f, err := loop.Load(root, flowName)
	if err != nil {
		return err
	}
	roles, problems := role.Load(layout.RoleDirs(root)...)
	if len(problems) > 0 {
		return errors.Join(problems...)
	}
	facts, err := changeFacts(cfg, root, change)
	if err != nil {
		return err
	}
	var held []string
	for k := range facts {
		held = append(held, k)
	}
	slices.Sort(held)
	fmt.Fprintf(out, "  %s %s\n", i18n.T("run.explain.facts", change), strings.Join(held, ", "))
	// The layers with work are the plan's, known once the run planned: with
	// a plan stage that dispatches, every layer may; with none, plan.none.
	planned := false
	for _, n := range f.Nodes {
		if n.Kind == loop.KindAgent && n.Stage == "plan" && len(role.Dispatch(roles, "plan", facts)) > 0 {
			planned = true
		}
	}
	for _, name := range f.Walk() {
		n := f.Nodes[name]
		if n.Kind != loop.KindAgent {
			continue
		}
		if n.Role != "" {
			fmt.Fprintf(out, "\n  %s — %s\n", name, i18n.T("run.explain.fixed", n.Role))
			continue
		}
		at := role.Facts{}
		for k, v := range facts {
			at[k] = v
		}
		at["sensor.green"] = true
		at["tests.due"] = true
		if planned {
			for _, l := range role.Layers {
				at["layer("+l+")"] = true
			}
		} else {
			at["plan.none"] = true
		}
		fmt.Fprintf(out, "\n  %s — %s %s\n", name, i18n.T("run.explain.stage"), n.Stage)
		if planned && n.Stage == "implement" {
			fmt.Fprintln(out, "    "+i18n.T("run.explain.layers"))
		}
		for _, line := range role.Explain(roles, n.Stage, at) {
			fmt.Fprintln(out, "    "+line)
		}
	}
	return nil
}
