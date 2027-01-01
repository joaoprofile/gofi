package role

import (
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/joaoprofile/gofi/cli/internal/config"
)

// The roles gofi ships parse, and every surface a change can touch has the
// one role that implements it — a surface with none would leave its changes
// with nobody to dispatch.
func TestTheShippedRolesCoverEverySurface(t *testing.T) {
	roles, problems := Load(filepath.Join("..", "..", "..", "ai", "skills"))
	for _, p := range problems {
		t.Error(p)
	}
	for _, surface := range predicates["change.surface"] {
		// A run with no plan: one role implements the whole surface.
		got := Dispatch(roles, "implement", Facts{"change.surface(" + surface + ")": true, "plan.none": true})
		if len(got) != 1 {
			t.Errorf("surface %s dispatches %+v, want exactly one role", surface, got)
		}
	}
	// A backend change is not planned unless the project asks: one role does
	// every layer in one turn, instead of a plan and a turn per layer. Asked
	// (loop.plan: layers), each layer of the plan has exactly the one role
	// that implements it; the tests have their own.
	backend := Facts{"change.surface(backend)": true}
	if got := Dispatch(roles, "plan", backend); len(got) != 0 {
		t.Errorf("a backend change was planned without loop.plan: %+v", got)
	}
	layered := Facts{"change.surface(backend)": true, "loop.plan(layers)": true}
	if got := Dispatch(roles, "plan", layered); len(got) != 1 || got[0].Role != "gofi-plan" {
		t.Errorf("plan dispatches %+v", got)
	}
	for _, layer := range Layers {
		// The screens are a layer of the plan too, of the surface they are.
		surface := "backend"
		if layer == LayerUI {
			surface = "web"
		}
		got := Dispatch(roles, "implement", Facts{"change.surface(" + surface + ")": true, "layer(" + layer + ")": true})
		if len(got) != 1 {
			t.Errorf("layer %s dispatches %+v, want exactly one role", layer, got)
		}
	}
	if got := Dispatch(roles, "test", Facts{"change.surface(backend)": true, "tests.due": true}); len(got) != 1 || got[0].Role != "gofi-test" {
		t.Errorf("test dispatches %+v", got)
	}
	// A domain change is audited by the general lens, conformance and tests;
	// data and the API bring their own lenses; a screen, the UI's.
	audit := func(f Facts) string {
		var out []string
		for _, c := range Dispatch(roles, "audit", f) {
			out = append(out, c.Role)
		}
		sort.Strings(out)
		return strings.Join(out, " ")
	}
	if got := audit(Facts{"sensor.green": true, "change.surface(backend)": true, "layer(domain)": true}); got != "gofi-qa gofi-qa-conformance gofi-qa-tests" {
		t.Errorf("a domain change is audited by %s", got)
	}
	if got := audit(Facts{"sensor.green": true, "change.surface(backend)": true, "layer(data)": true, "layer(api)": true}); got != "gofi-qa gofi-qa-conformance gofi-qa-data gofi-qa-security gofi-qa-tests" {
		t.Errorf("a data and API change is audited by %s", got)
	}
	// A retry that only reworks the domain is still audited for the data
	// layer the change touched before: the graph says it did.
	if got := audit(Facts{"sensor.green": true, "change.surface(backend)": true, "layer(domain)": true, "diff.touches(data)": true}); got != "gofi-qa gofi-qa-conformance gofi-qa-data gofi-qa-tests" {
		t.Errorf("a change that touched the data is audited by %s", got)
	}
	// With no plan, the data and security lenses run when the graph says the
	// change touched their layers — not on every backend change, as they did
	// on plan.none — and, with no graph diff to say, by caution.
	if got := audit(Facts{"sensor.green": true, "change.surface(backend)": true, "plan.none": true, "diff.touches(domain)": true}); got != "gofi-qa gofi-qa-conformance gofi-qa-tests" {
		t.Errorf("an unplanned change that touched the domain is audited by %s", got)
	}
	if got := audit(Facts{"sensor.green": true, "change.surface(backend)": true, "plan.none": true, "diff.none": true}); got != "gofi-qa gofi-qa-conformance gofi-qa-data gofi-qa-security gofi-qa-tests" {
		t.Errorf("an unplanned change with no diff is audited by %s", got)
	}
	if got := audit(Facts{"sensor.green": true, "change.surface(web)": true}); got != "gofi-qa gofi-qa-conformance gofi-qa-tests gofi-qa-ui" {
		t.Errorf("a screen is audited by %s", got)
	}
	for _, r := range roles {
		if r.Contract.Stage == "audit" && (slices.Contains(r.Contract.Tools, "edit") || slices.Contains(r.Contract.Tools, "write")) {
			t.Errorf("the lens %s may write: it would not run beside the others", r.Name)
		}
	}
	for _, r := range roles {
		if r.Contract.Stage == "implement" && !r.Contract.Internal() {
			t.Errorf("%s implements and is still a slash command", r.Name)
		}
	}
}

// The config refuses a loop.plan by a list of its own: held here to what the
// loop.plan fact takes.
func TestTheConfigNamesThePlansARoleCanBeTriggeredBy(t *testing.T) {
	if !slices.Equal(config.LoopPlans, predicates["loop.plan"]) {
		t.Errorf("loop.plan: the config takes %v, a trigger %v", config.LoopPlans, predicates["loop.plan"])
	}
}
