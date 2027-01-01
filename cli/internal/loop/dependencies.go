package loop

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/joaoprofile/gofi/cli/internal/intake"
)

// StageDependencies is the stage a refused dependency, or one that did not
// install, fails: no command of the project runs under it.
const StageDependencies = "dependencies"

// What the person says to a dependency the run added. The refusal is the
// first option: it is what a question left unsaid is taken as.
const (
	depRefuse  = "recusar"
	depInstall = "instalar"
)

// The states of a dependency the run added, once the person was asked.
const (
	DepApproved  = "aprovada"
	DepInstalled = "instalada"
	DepRefused   = "recusada"
)

// Dependency is a package the run's work added to a manifest — or asked for
// in another version — that the project did not have.
type Dependency struct {
	// Manifest is the file that declares it, relative to the project root.
	Manifest string `json:"manifest"`
	Name     string `json:"name"`
	Spec     string `json:"spec"`
	// Layer is the plan's layer that owns the manifest, when one does: who
	// does without it, refused.
	Layer string `json:"layer,omitempty"`
	State string `json:"state,omitempty"`
}

// Dependencies says what a run's work asks to be installed, and installs it.
// Installing runs the package manager on packages an agent chose: the run
// never does it before the person says so (0004, Fase 2).
type Dependencies interface {
	// Added are the dependencies the tree declares and the commit the run
	// started from does not.
	Added(ctx context.Context) []Dependency
	// Install installs what a manifest declares; a failure is a finding of
	// StageDependencies.
	Install(ctx context.Context, manifest string) SensorResult
}

func (d Dependency) same(o Dependency) bool {
	return d.Manifest == o.Manifest && d.Name == o.Name && d.Spec == o.Spec
}

// String is the dependency as the person reads it. An agent wrote it: what
// does not print is shown escaped, never sent to the terminal.
func (d Dependency) String() string {
	q := strconv.Quote(d.Name + "@" + d.Spec)
	return q[1 : len(q)-1]
}

// dependencies settles what the run's work added before anything is sensed:
// unasked, the person is asked; approved, it is installed and no agent runs
// again; refused, it fails its stage, for who added it to do without.
// Unanswered, the run stops where it is, to be resumed: no turn is paid to
// guess what the person would say.
func (r *Runner) dependencies(ctx context.Context, node string, s *State) (SensorResult, error) {
	var res SensorResult
	if r.Dependencies == nil {
		return res, nil
	}
	added := r.Dependencies.Added(ctx)
	if err := r.askDependencies(ctx, node, s, added); err != nil {
		return res, err
	}
	var install []string
	for _, d := range added {
		switch s.Dependencies[s.dependency(d)].State {
		case DepRefused:
			res.Findings = append(res.Findings, SensorFinding{Stage: StageDependencies, File: d.Manifest, Severity: "blocker",
				Message: fmt.Sprintf("a pessoa recusou a dependência %s: tire-a do manifesto e faça sem ela", d)})
		case DepApproved:
			if !slices.Contains(install, d.Manifest) {
				install = append(install, d.Manifest)
			}
		}
	}
	if len(res.Findings) > 0 {
		res.Failed = []string{StageDependencies}
		return res, nil
	}
	for _, m := range install {
		one := r.Dependencies.Install(ctx, m)
		if err := ctx.Err(); err != nil {
			return res, err
		}
		res.Timings = append(res.Timings, one.Timings...)
		if len(one.Failed) > 0 {
			one.Timings = res.Timings
			return one, nil
		}
		for i := range s.Dependencies {
			if d := &s.Dependencies[i]; d.Manifest == m && d.State == DepApproved {
				d.State = DepInstalled
			}
		}
		r.emit(s, Event{Ev: "dependencies", Node: node, Why: "instaladas — " + m})
	}
	return res, nil
}

// askDependencies asks the person about the dependencies not asked yet, one
// question for each manifest, and keeps what they said in the state.
func (r *Runner) askDependencies(ctx context.Context, node string, s *State, added []Dependency) error {
	var manifests []string
	asked := map[string][]Dependency{}
	for _, d := range added {
		if s.dependency(d) >= 0 {
			continue
		}
		if asked[d.Manifest] == nil {
			manifests = append(manifests, d.Manifest)
		}
		asked[d.Manifest] = append(asked[d.Manifest], d)
	}
	if len(manifests) == 0 {
		return nil
	}
	where := "no projeto"
	if r.work() != r.Root {
		where = "na worktree da execução"
	}
	var questions []intake.ElicitQuest
	var all []string
	for i, m := range manifests {
		var names []string
		for _, d := range asked[m] {
			names = append(names, d.String())
		}
		all = append(all, names...)
		questions = append(questions, intake.ElicitQuest{
			ID:      fmt.Sprintf("dep%d", i+1),
			Text:    fmt.Sprintf("A execução acrescentou a %s: %s. Instalar %s, com os scripts de instalação desligados?", m, strings.Join(names, ", "), where),
			Options: []string{depRefuse, depInstall},
		})
	}
	r.emit(s, Event{Ev: "gate.open", Node: node, Why: "dependência nova: gofi answer " + s.Run})
	answers, ok := r.Gate.Ask(ctx, Question{Run: s.Run, Node: node, Agent: node, Questions: questions})
	if err := ctx.Err(); err != nil {
		return err
	}
	if !ok {
		r.emit(s, Event{Ev: "gate.unanswered", Node: node})
		return fmt.Errorf("dependência nova sem resposta: %s — gofi run --resume %s pergunta de novo", strings.Join(all, ", "), s.Run)
	}
	for i, m := range manifests {
		for _, d := range asked[m] {
			d.State = DepRefused
			if answers[questions[i].ID] == depInstall {
				d.State = DepApproved
			}
			s.Dependencies = append(s.Dependencies, d)
		}
	}
	r.emit(s, Event{Ev: "gate.answered", Node: node})
	// On disk before anything is installed: a run cut there does not ask
	// again what was answered.
	return r.save(s)
}

// dependency is where the state keeps a dependency, -1 when nobody was asked
// about it. Another version is another dependency.
func (s *State) dependency(d Dependency) int {
	return slices.IndexFunc(s.Dependencies, d.same)
}

// manifestLayer is the layer that owns a manifest the run added to; empty
// when none does.
func (s *State) manifestLayer(manifest string) string {
	for _, d := range s.Dependencies {
		if d.Manifest == manifest {
			return d.Layer
		}
	}
	return ""
}
