package loop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/joaoprofile/gofi/cli/internal/intake"
	"github.com/joaoprofile/gofi/cli/internal/role"
)

// The backend and the screens of one change are written at the same time
// (0004, O8): each side compiles on its own, and what they share — the
// contract the screen consumes — is in the approved design. Each writes in a
// tree of its own, so neither's verify compiles the other's half-written
// code. Within a side the roles go one after another: a handler does not
// compile before the service it calls.

// Forks makes the second tree.
type Forks interface {
	// Fork is a tree that starts from the run's as it is now.
	Fork(ctx context.Context, run string) (Fork, error)
}

// Fork is the tree of the screens' side.
type Fork interface {
	Dir() string
	// Join brings what was written in the fork to the run's tree, but the
	// files foreign names, which are the other side's. clashed are the files
	// both sides changed on the same lines: the run's tree keeps its own.
	Join(ctx context.Context, foreign func(file string) bool) (brought, clashed []string, err error)
	Discard()
}

// The sides of a change, by what a role implements.
const (
	sideBackend = "backend"
	sideUI      = role.LayerUI
)

// sideOf is the side a role writes: the screens, the backend, or neither —
// the infrastructure, which may read what both wrote and goes after them.
func sideOf(rl role.Role) string {
	switch rl.Contract.Layer {
	case "":
		return ""
	case role.LayerUI:
		return sideUI
	}
	return sideBackend
}

// fileSide is the side a source file belongs to; empty when it is no
// surface's source.
func (r *Runner) fileSide(file string) string {
	if r.Surface == nil {
		return ""
	}
	switch r.Surface(file) {
	case "":
		return ""
	case sideBackend:
		return sideBackend
	}
	return sideUI
}

// beside splits the roles of an implementation into the two sides that may
// run at once and those that go after them. ok is false when there are not
// two sides, or nothing says the screens can be written before the backend
// is there: the plan has one side wait for the other, or the design does not
// say what the screens consume.
func (r *Runner) beside(roles []role.Role, s *State) (backend, ui, after []role.Role, ok bool) {
	if r.Forks == nil || r.Serial {
		return nil, nil, nil, false
	}
	for _, rl := range roles {
		if rl.Contract.Stage != "implement" {
			return nil, nil, nil, false
		}
		switch sideOf(rl) {
		case sideBackend:
			backend = append(backend, rl)
		case sideUI:
			ui = append(ui, rl)
		default:
			after = append(after, rl)
		}
	}
	if len(backend) == 0 || len(ui) == 0 || s.Plan.crosses() || !saysInterface(r.work(), s.ChangeDir) {
		return nil, nil, nil, false
	}
	return backend, ui, after, true
}

// crosses reports whether a task of one side waits for one of the other.
func (p *Plan) crosses() bool {
	if p == nil {
		return false
	}
	ui := map[string]bool{}
	for _, t := range p.Tasks {
		ui[t.ID] = t.Layer == role.LayerUI
		for _, d := range t.Depends {
			if ui[d] != ui[t.ID] {
				return true
			}
		}
	}
	return false
}

// placeholder is a {…} of a template nobody filled.
var placeholder = regexp.MustCompile(`\{[^}]*\}`)

// saysInterface reports whether the change's design has its §Interface
// filled: a table with at least one screen, its last column — the API it
// consumes — said, be it that it consumes none.
func saysInterface(work, dir string) bool {
	if dir == "" {
		return false
	}
	b, err := os.ReadFile(filepath.Join(work, filepath.FromSlash(dir), "design.md"))
	if err != nil {
		return false
	}
	for _, sec := range sections(withoutFrontmatter(string(b)), "## ") {
		head, body, _ := strings.Cut(sec, "\n")
		if strings.TrimSpace(head) != "## Interface" {
			continue
		}
		rows := 0
		for _, line := range strings.Split(body, "\n") {
			line = strings.TrimSpace(line)
			if !strings.HasPrefix(line, "|") {
				continue
			}
			rows++
			if rows <= 2 { // the header and its rule
				continue
			}
			cells := strings.Split(strings.Trim(line, "|"), "|")
			if len(cells) < 5 || strings.TrimSpace(placeholder.ReplaceAllString(cells[len(cells)-1], "")) == "" {
				return false
			}
		}
		return rows > 2
	}
	return false
}

// besideBrief tells the screens' turn where the API is: in the contract, not
// yet in the code. Left out, the turn looks for it, and finds nothing.
const besideBrief = "**O backend desta mudança é implementado agora, em outra árvore.** O contrato que a tela consome é o da §Interface do design: não procure a API no código nem a implemente.\n\n"

// runRoles runs the roles of a node one after another. left are the ones
// still to run when it stopped midway — on a decision, on an error —, the
// one that stopped first.
func (r *Runner) runRoles(ctx context.Context, name string, roles []role.Role, s *State) (left []string, err error) {
	for i, rl := range roles {
		if err := r.runAgent(ctx, name, rl, s); err != nil {
			return roleNames(roles[i:]), err
		}
		if s.Blocked {
			return roleNames(roles[i:]), nil // the person answers before the next role builds on it
		}
	}
	return nil, nil
}

func roleNames(roles []role.Role) []string {
	var out []string
	for _, rl := range roles {
		out = append(out, rl.Name)
	}
	return out
}

// takeLeft narrows the roles of a node to those its last pass left to run:
// who finished is not paid again because who came after it stopped.
func takeLeft(name string, roles []role.Role, s *State) []role.Role {
	node, left := s.LeftAt, s.Left
	s.LeftAt, s.Left = "", nil
	if node != name {
		return roles
	}
	out := slices.DeleteFunc(slices.Clone(roles), func(rl role.Role) bool { return !slices.Contains(left, rl.Name) })
	if len(out) == 0 {
		return roles
	}
	return out
}

// implement runs the roles of an agent node: the two sides of a full-stack
// change at once when they can, every other node's roles one after another.
func (r *Runner) implement(ctx context.Context, name string, roles []role.Role, s *State) error {
	roles = takeLeft(name, roles, s)
	backend, ui, after, ok := r.beside(roles, s)
	var fork Fork
	if ok {
		var err error
		if fork, err = r.Forks.Fork(ctx, s.Run); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			r.emit(s, Event{Ev: "fork.skipped", Node: name, Why: "um papel depois do outro: " + err.Error()})
			ok = false
		}
	}
	var left []string
	var err error
	if !ok {
		left, err = r.runRoles(ctx, name, roles, s)
	} else if left, err = r.runBeside(ctx, name, fork, backend, ui, s); len(left) > 0 || err != nil {
		left = append(left, roleNames(after)...)
	} else {
		left, err = r.runRoles(ctx, name, after, s)
	}
	if len(left) > 0 {
		s.LeftAt, s.Left = name, left
	}
	return err
}

// joinTimeout bounds bringing the fork's work back. It is done even for a
// run that was cancelled: what was written is paid for.
const joinTimeout = 2 * time.Minute

// runBeside runs the backend's roles in the run's tree and the screens' in a
// fork of it, at the same time, and joins both: the files first, then what
// each side left in the state, in that order whichever ended first.
func (r *Runner) runBeside(ctx context.Context, name string, fork Fork, backend, ui []role.Role, s *State) ([]string, error) {
	defer fork.Discard()
	r.emit(s, Event{Ev: "fork", Node: name, Why: strings.Join(roleNames(ui), ", ") + " em árvore própria, ao lado de " + strings.Join(roleNames(backend), ", ")})

	// The turns of both sides open on the same words: the first writes them
	// to the cache, and the other waits for it and reads them.
	warm := make(chan struct{})
	var once sync.Once
	release := func() { once.Do(func() { close(warm) }) }

	type half struct {
		r    *Runner
		s    *State
		left []string
		err  error
	}
	side := func(of, work string, iter int) *half {
		sub := *r
		sub.parent, sub.Work, sub.side = r, work, of
		st := s.clone()
		st.Iter = iter
		return &half{r: &sub, s: st}
	}
	a := side(sideBackend, r.work(), s.Iter)
	b := side(sideUI, fork.Dir(), s.Iter+len(backend))
	a.r.warmed = release
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		defer release()
		a.left, a.err = a.r.runRoles(ctx, name, backend, a.s)
	}()
	go func() {
		defer wg.Done()
		if r.LensWarm > 0 {
			select {
			case <-warm:
			case <-time.After(r.LensWarm):
			case <-ctx.Done():
			}
		}
		b.left, b.err = b.r.runRoles(ctx, name, ui, b.s)
	}()
	wg.Wait()

	jctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), joinTimeout)
	defer cancel()
	brought, clashed, jerr := fork.Join(jctx, func(f string) bool { return r.fileSide(f) == sideBackend })
	if jerr != nil {
		jerr = fmt.Errorf("trazer o trabalho de %s para a árvore da execução: %w", strings.Join(roleNames(ui), ", "), jerr)
		b.left = roleNames(ui) // not in the tree: it is to be done again
	} else {
		why := fmt.Sprintf("%d arquivos de %s", len(brought), strings.Join(roleNames(ui), ", "))
		if len(clashed) > 0 {
			why += " — os dois lados mudaram, ficou o do backend: " + joinFiles(clashed)
		}
		r.emit(s, Event{Ev: "join", Node: name, Why: why})
	}

	spent, worked := s.CostUSD, len(s.Worked)
	s.CostUSD = a.s.CostUSD + b.s.CostUSD - spent
	s.Worked = append(a.s.Worked, b.s.Worked[worked:]...)
	s.Iter, s.Agent, s.Lenses = max(a.s.Iter, b.s.Iter), name, nil
	// A side that stopped before its turn took the answers still has them
	// to take.
	if s.Answered = a.s.Answered || b.s.Answered; !s.Answered {
		s.Answers = nil
	}
	if err := r.joinQuestions(s, a.s, b.s, fork.Dir()); err != nil {
		jerr = errors.Join(jerr, err)
	}
	return append(a.left, b.left...), errors.Join(a.err, b.err, jerr)
}

// joinQuestions makes one question of what the sides stopped on: both may,
// and the person answers once.
func (r *Runner) joinQuestions(s, a, b *State, dir string) error {
	s.Blocked = a.Blocked || b.Blocked
	switch {
	case !s.Blocked:
		return nil
	case !b.Blocked:
		s.Elicit, s.BlockedBy = a.Elicit, a.BlockedBy
		return nil
	}
	e, err := intake.ReadElicitation(dir, b.Elicit)
	if err != nil || e == nil {
		return errors.Join(err, errors.New("a pergunta da tela se perdeu: "+b.Elicit))
	}
	s.Elicit, s.BlockedBy = b.Elicit, b.BlockedBy
	if a.Blocked {
		first, err := intake.ReadElicitation(r.work(), a.Elicit)
		if err != nil || first == nil {
			return errors.Join(err, errors.New("a pergunta do backend se perdeu: "+a.Elicit))
		}
		for _, q := range e.Questions {
			q.ID = "ui-" + q.ID
			first.Questions = append(first.Questions, q)
		}
		first.Derived = append(first.Derived, e.Derived...)
		e = first
		s.Elicit, s.BlockedBy = a.Elicit, a.BlockedBy+blockers+b.BlockedBy
	}
	e.Schema = intake.ElicitSchema
	p := filepath.Join(r.work(), filepath.FromSlash(s.Elicit))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	return writeJSON(p, e)
}

// blockers separates the agents of State.BlockedBy, when two stopped at once.
const blockers = ", "

// clone is a copy of the state that shares nothing with it.
func (s *State) clone() *State {
	var out State
	b, _ := json.Marshal(s)
	_ = json.Unmarshal(b, &out)
	if out.Taken == nil {
		out.Taken = map[string]int{}
	}
	return &out
}

// bySide narrows the roles that go back to work, in a run with no plan, to
// the sides what was refused is in: a failing test of the backend does not
// pay a turn of the screens. Anything that cannot be placed keeps them all.
func (r *Runner) bySide(roles []role.Role, s *State) []role.Role {
	if s.Plan != nil || r.Surface == nil {
		return roles
	}
	sides := map[string]bool{}
	place := func(file string) bool {
		side := ""
		if file != "" {
			side = r.fileSide(file)
		}
		sides[side] = true
		return side != ""
	}
	if s.Sensor != nil && len(s.Sensor.Failed) > 0 {
		if len(s.Sensor.Findings) == 0 {
			return roles
		}
		for _, f := range s.Sensor.Findings {
			switch {
			case TraceGap(f) == traceTests:
				continue // the test role's
			case TraceGap(f) == traceImplements:
				return roles
			case f.Stage == StageDependencies && s.manifestLayer(f.File) == role.LayerUI:
				sides[sideUI] = true
			case !place(f.File):
				return roles
			}
		}
	} else {
		for _, f := range s.Open {
			if !place(f.File) {
				return roles
			}
		}
	}
	if len(sides) == 0 {
		return roles
	}
	out := slices.DeleteFunc(slices.Clone(roles), func(rl role.Role) bool {
		side := sideOf(rl)
		return side != "" && !sides[side]
	})
	if len(out) == 0 {
		return roles
	}
	return out
}
