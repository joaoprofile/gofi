package loop

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/joaoprofile/gofi/cli/internal/contract"
	"github.com/joaoprofile/gofi/cli/internal/host"
	"github.com/joaoprofile/gofi/cli/internal/intake"
	"github.com/joaoprofile/gofi/cli/internal/role"
	"github.com/joaoprofile/gofi/cli/internal/runs"
	"github.com/joaoprofile/gofi/cli/internal/verdict"
)

// StateSchema names the format of a run's state file.
const StateSchema = "gofi-run-state/v1"

// RunsDir is where runs keep their state and events, under the project root:
// beside the run records, one folder per run.
const RunsDir = runs.Dir

// The ports the runtime reaches the world through. The runtime decides; they
// only do — and a test gives fakes.
type (
	// Agent runs one turn of a role in a session of its own.
	Agent interface {
		Run(ctx context.Context, t Turn) (TurnResult, error)
	}
	// Sensors runs the deterministic checks of a sensor node.
	Sensors interface {
		Run(ctx context.Context, stages []string) SensorResult
	}
	// Verdicts reads the audit's last verdict of a context — or one lens's
	// of it — and writes the one merged from the lenses.
	Verdicts interface {
		Read(ctx string) (*verdict.Verdict, error)
		ReadLens(ctx, lens string) (*verdict.Verdict, error)
		Write(v *verdict.Verdict) error
	}
	// Gate asks the person a decision an agent stopped on. ok is false when
	// nobody answered in time: the run cannot go on on its own.
	Gate interface {
		Ask(ctx context.Context, q Question) (answers map[string]string, ok bool)
	}
)

// Turn is what an agent node sends.
type Turn struct {
	Node, Role string
	// Agent is the agent's id, where its transcript goes.
	Agent string
	// Tier is the role's, for the engine to pick its model; Tools what its
	// contract grants, nil for the engine's defaults.
	Tier   host.Tier
	Tools  []string
	Iter   int
	Prompt string
	// Shared is the part of Prompt every turn of the run opens with — the
	// change. An engine whose sessions share a cache only before the first
	// message takes it apart (Unshared); Prompt holds it for any other.
	Shared string
	// Warmed, when set, is called once the engine first answers: what the
	// turn opens with is in the cache from then on.
	Warmed func()
	// ElicitFile is where the agent writes a decision it cannot find, relative
	// to the project root.
	ElicitFile string
	// Dir is the tree the turn works in; Side, when two turns implement at
	// once, the one of them it is: backend or ui.
	Dir  string
	Side string
	// Raised says the role runs above its own tier, because it did not
	// progress: a model chosen for the role yields to the tier then.
	Raised bool
	// BudgetUSD is what the turn may spend, 0 for no limit: what is left of
	// the run's budget, or the policy's per-turn limit when lower.
	BudgetUSD float64
}

// TurnResult is what the turn cost.
type TurnResult struct {
	CostUSD float64
	Seconds float64
	// Usage is what the engine said the turn read and wrote, when it says.
	Usage *Usage
	// Model is the model that answered, as the engine names it, when it
	// says: what tells a dearer run from one that ran on another model
	// (0004, O1).
	Model string
}

// Usage is what a turn cost in tokens and tool calls: what the report adds
// up, to tell a cheaper run from a dearer one by more than its price.
type Usage struct {
	Input      int `json:"input"`
	Output     int `json:"output"`
	CacheRead  int `json:"cache_read,omitempty"`
	CacheWrite int `json:"cache_write,omitempty"`
	Tools      int `json:"tools,omitempty"`
}

// SensorResult is one sensor run: the stages that failed, and what they said.
type SensorResult struct {
	Failed []string `json:"failed,omitempty"`
	Output string   `json:"output,omitempty"`
	// Stages are the stages the run asked for, set by the runtime.
	Stages []string `json:"stages,omitempty"`
	// Findings are the failure read into places — file, line, what is wrong
	// — from the tool's own report: what the next turn is given instead of
	// the raw output (0002, D6).
	Findings []SensorFinding `json:"findings,omitempty"`
	// Timings are the stages the run went through, in order: how long each
	// took, or that it was green on the same tree and did not run (0004, O1).
	Timings []StageTime `json:"timings,omitempty"`
}

// StageTime is one stage of one sensor run.
type StageTime struct {
	Stage   string  `json:"stage"`
	Seconds float64 `json:"seconds,omitempty"`
	// Cached says the stage did not run: it had passed on this same tree.
	Cached bool `json:"cached,omitempty"`
}

// StageTotal is what a sensor stage cost a run so far: the times it ran, the
// times the cache spared it, and the seconds it took in all.
type StageTotal struct {
	Runs    int     `json:"runs,omitempty"`
	Cached  int     `json:"cached,omitempty"`
	Seconds float64 `json:"seconds,omitempty"`
}

// SensorFinding is one thing a sensor found.
type SensorFinding struct {
	Stage string `json:"stage"`
	File  string `json:"file,omitempty"`
	Line  int    `json:"line,omitempty"`
	// Symbol is the code graph's symbol the finding is at, when the tool
	// names one.
	Symbol   string `json:"symbol,omitempty"`
	Rule     string `json:"rule,omitempty"`
	Severity string `json:"severity"` // blocker | major
	Message  string `json:"message"`
}

// Finding is the part of a verdict's finding the policy keeps.
type Finding struct {
	Fingerprint string `json:"fingerprint"`
	Severity    string `json:"severity"`
	Owner       string `json:"owner"`
	Rule        string `json:"rule"`
	File        string `json:"file,omitempty"`
	Message     string `json:"message"`
}

// State is a run, as the runtime leaves it after each node: enough to resume
// from the node it points at, and nothing a model wrote.
type State struct {
	Schema string `json:"schema"`
	Run    string `json:"run"`
	Flow   string `json:"flow"`
	Change string `json:"mudanca"`
	// ChangeDir is the change's folder: under the context that owns it, or
	// the context's folder itself for its genesis.
	ChangeDir string `json:"mudanca_dir,omitempty"`
	Context   string `json:"contexto"`
	// Node is the next node to run; empty once the run has ended.
	Node    string `json:"node"`
	Outcome string `json:"outcome,omitempty"`
	Why     string `json:"why,omitempty"`
	// Taken counts how many times each edge was taken ("from>to").
	Taken map[string]int `json:"taken"`
	Iter  int            `json:"iter"`
	// Agent is the last agent node run: where a resume goes back to when its
	// turn did not leave what the node after it reads.
	Agent string `json:"agent,omitempty"`

	Sensor   *SensorResult `json:"sensor,omitempty"`
	Verdict  string        `json:"verdict,omitempty"` // clean | caveats | rejected
	Open     []Finding     `json:"open,omitempty"`
	Score    *int          `json:"score,omitempty"`
	Previous *int          `json:"previous,omitempty"`
	Resolved []string      `json:"resolved,omitempty"`
	// Rounds is how many times the work went back after a sensor or the
	// audit refused it; Stalled and SensorStalled the audit's and the
	// sensors' judgments in a row without progress, SensorMark how far the
	// last failing sensor run got. Raised is how many tiers each role runs
	// above its own, Worked the turns the next audit judges, and Stuck that
	// nothing progresses and no tier is left to raise (0002, D8).
	Rounds        int            `json:"rounds,omitempty"`
	Stalled       int            `json:"stalled,omitempty"`
	SensorStalled int            `json:"sensor_stalled,omitempty"`
	SensorMark    *int           `json:"sensor_mark,omitempty"`
	Raised        map[string]int `json:"raised,omitempty"`
	Worked        []Ran          `json:"worked,omitempty"`
	// Audited is what the last audit found clean, for the next to spare.
	Audited *AuditMark `json:"audited,omitempty"`
	Stuck   bool       `json:"stuck,omitempty"`
	// Plan is what the plan stage decomposed the change into; Tested that
	// the tests were written by the test stage once.
	Plan   *Plan `json:"plan,omitempty"`
	Tested bool  `json:"tested,omitempty"`
	// TestSupport are the files the test role made that are not tests by
	// their name — fixtures, fakes —: the run's tests all the same, kept
	// from the implementation and fixed by who wrote them (0004, §2.5).
	TestSupport []string `json:"test_support,omitempty"`
	// Dependencies are the packages the run's work added to a manifest, and
	// what the person said of each.
	Dependencies []Dependency `json:"dependencies,omitempty"`
	// Seen is every finding the audit raised in the run, as first raised, and
	// SensorFailures how many times each sensor stage refused the work:
	// what the run had to fix, for the lessons proposed of it (0002, §7).
	Seen []Finding `json:"seen,omitempty"`
	// Notes are the minors of the contract the last audit raised: kept for
	// the person, they stop nothing.
	Notes          []Finding      `json:"notes,omitempty"`
	SensorFailures map[string]int `json:"sensor_failures,omitempty"`
	// Sensed is what each sensor stage cost the run: where its time went
	// besides the agents (0004, O1).
	Sensed map[string]StageTotal `json:"sensed,omitempty"`
	// Diff is what the graph stage last said the change did to the code;
	// Reach the contexts besides the change's own that depend on what it
	// touches — or, before any code, on what its plan writes (0002, D11).
	Diff  *GraphDiff `json:"diff,omitempty"`
	Reach []string   `json:"reach,omitempty"`
	// Lenses are the roles auditing this iteration as lenses; Ambiguous the
	// findings whose owner they disagreed on.
	Lenses    []string `json:"lenses,omitempty"`
	Ambiguous []string `json:"ambiguous,omitempty"`
	// Proposal is the amendment the run proposes when it cannot go on — the
	// contract is wrong, or the work is stuck — relative to the root (D9).
	Proposal string `json:"proposal,omitempty"`
	Blocked  bool   `json:"blocked,omitempty"`
	Answered bool   `json:"answered,omitempty"`
	// Left are the roles of the node LeftAt its last pass stopped before
	// running, or on: what the node runs when the run comes back to it.
	LeftAt string   `json:"left_at,omitempty"`
	Left   []string `json:"left,omitempty"`
	// Elicit is the file the last blocked agent wrote its decisions to,
	// BlockedBy that agent, and Answers what the person answered at the gate.
	Elicit    string            `json:"elicit,omitempty"`
	BlockedBy string            `json:"blocked_by,omitempty"`
	Answers   map[string]string `json:"answers,omitempty"`
	// Worktree, Branch and Base say where a run in a worktree works and
	// lands — Base alone, the branch a run in the project's tree commits on;
	// Landing is how that went: landed, waiting, conflict.
	Worktree string `json:"worktree,omitempty"`
	Branch   string `json:"branch,omitempty"`
	Base     string `json:"base,omitempty"`
	Landing  string `json:"landing,omitempty"`
	// Recheck are the surfaces a base that moved may have broken: built and
	// tested again on the rebased branch before it lands.
	Recheck []string `json:"recheck,omitempty"`
	// Kept is the branch the work of a run not accepted in the project's tree
	// was kept on, the tree put back where it started.
	Kept string `json:"kept,omitempty"`
	// Digest names the change as the run started on it — its proposal,
	// deltas and design —, and From the run whose kept work this one took up
	// instead of starting from nothing: only the work of the same contract
	// is taken up (0004, §2.5).
	Digest  string    `json:"digest,omitempty"`
	From    string    `json:"from,omitempty"`
	CostUSD float64   `json:"cost_usd"`
	Updated time.Time `json:"updated"`
}

// Event is one line of a run's log.
type Event struct {
	Seq  int       `json:"seq"`
	T    time.Time `json:"t"`
	Ev   string    `json:"ev"`
	Node string    `json:"node,omitempty"`
	To   string    `json:"to,omitempty"`
	Why  string    `json:"why,omitempty"`
	// CostUSD is what the run had spent when the event happened: what a
	// batch of runs side by side adds up as they go.
	CostUSD float64 `json:"cost_usd,omitempty"`
	// Run is the run the event is of: what a chat following a delivery of
	// several changes answers a gate of, or stops.
	Run string `json:"run,omitempty"`
}

// Runner carries out a flow over one change.
type Runner struct {
	// LensWarm is how long the lenses of an audit wait for the first of them
	// to be answered, so they read from the cache what it wrote; 0 starts
	// them all at once.
	LensWarm time.Duration
	// Root is the project root, where the run's state, events and agents are
	// kept for gofi ps and gofi watch; Work is where the agents work — the
	// run's worktree, or the root when it has none.
	Root     string
	Work     string
	Flow     *Flow
	Agent    Agent
	Sensors  Sensors
	Verdicts Verdicts
	Gate     Gate
	// Dependencies are what the work adds to the project's manifests, asked
	// of the person before it is installed; nil when there is none to watch.
	Dependencies Dependencies
	// Brief writes the prompt of a role's turn from the state.
	Brief func(rl role.Role, s *State, elicitFile string) string
	// Roles are the installed roles a stage dispatches from; Facts what
	// holds about the change, computed when the run starts.
	Roles []role.Role
	Facts role.Facts
	// Policy is the project's convergence policy: budget, iterations,
	// acceptance, escalation.
	Policy Policy
	// Reach is the contexts that depend on the code of some files, from the
	// graph the run started from; nil when the project has no graph.
	Reach func(files []string) []string
	// IsTest says a file is a test of the project's language, IsSource that
	// it is code or test, from the language's pack.
	IsTest   func(file string) bool
	IsSource func(file string) bool
	// Guides are the SDK's summaries of the language's layers the project
	// has, by the plan's layer each is part of: where a role that implements
	// starts reading (0004, O2).
	Guides map[string][]string
	// Surface is the kind of surface — backend, web, mobile — a source file
	// belongs to, empty for a file that is none's.
	Surface func(file string) string
	// Forks makes the second tree the backend and the screens of a change
	// are written in at once; nil, or Serial, one goes after the other.
	Forks  Forks
	Serial bool
	// Now is the clock; tests fix it.
	Now func() time.Time
	// OnEvent sees every event as it is written, for a live view.
	OnEvent func(Event)

	seq int
	// A side of an implementation that runs beside another (beside.go) is a
	// runner of its own: parent keeps the run's log, side is what it writes,
	// warmed hears its first turn answered.
	parent *Runner
	side   string
	warmed func()
	mu     *sync.Mutex
}

// SaveState writes a run's state as the runtime does after each node: for
// what happens to a run past its terminal node — archived, landed.
func SaveState(root string, s *State) error {
	return (&Runner{Root: root}).save(s)
}

// Dir is where a run keeps its files.
func Dir(root, run string) string { return filepath.Join(root, filepath.FromSlash(RunsDir), run) }

// Start begins a run of the flow over a change.
func (r *Runner) Start(ctx context.Context, run, change, context string) (*State, error) {
	return r.StartIn(ctx, run, change, context, nil)
}

// StartIn is Start with setup filling the state before it is first saved:
// where a run in a worktree works is on record from its first node.
func (r *Runner) StartIn(ctx context.Context, run, change, context string, setup func(*State)) (*State, error) {
	s := &State{Schema: StateSchema, Run: run, Flow: r.Flow.Name, Change: change, Context: context,
		Node: r.Flow.Start, Taken: map[string]int{}}
	if dir, ok := contract.FindChange(r.work(), change); ok {
		s.ChangeDir = dir
		s.Digest = ChangeDigest(r.work(), dir)
	}
	if setup != nil {
		setup(s)
	}
	if _, ok := r.Flow.Nodes[s.Node]; !ok {
		return nil, fmt.Errorf("node %q is not in flow %s", s.Node, r.Flow.Name)
	}
	if err := os.MkdirAll(Dir(r.Root, run), 0o755); err != nil {
		return nil, err
	}
	r.saveFlow(run)
	why := "mudança " + change
	if s.From != "" {
		why += " — parte do trabalho que a execução " + s.From + " guardou"
	}
	r.emit(s, Event{Ev: "run.start", Node: s.Node, Why: why})
	if err := r.save(s); err != nil {
		return nil, err
	}
	return r.Continue(ctx, s)
}

// Resume reads a run's state and carries on from the node it points at.
func (r *Runner) Resume(ctx context.Context, run string) (*State, error) {
	s, err := LoadState(r.Root, run)
	if err != nil {
		return nil, err
	}
	if s.Node == "" {
		return s, fmt.Errorf("run %s ended (%s)", run, s.Outcome)
	}
	r.seq = countEvents(r.Root, run)
	if n := r.Flow.Nodes[s.Node]; n.Kind == KindPolicy && s.Agent != "" {
		// Stopped for a verdict the audit never wrote: reading it again finds
		// nothing, so the audit runs again.
		if v, _ := r.Verdicts.Read(s.Context); v == nil || v.Run != s.Run || v.Iter != s.Iter {
			r.emit(s, Event{Ev: "run.resume", Node: s.Agent, Why: "sem veredicto desta iteração: " + s.Agent + " roda de novo"})
			s.Node = s.Agent
			return r.Continue(ctx, s)
		}
	}
	r.emit(s, Event{Ev: "run.resume", Node: s.Node})
	return r.Continue(ctx, s)
}

// Continue runs nodes from s.Node until a terminal, checkpointing after each.
func (r *Runner) Continue(ctx context.Context, s *State) (*State, error) {
	if r.mu == nil {
		r.mu = &sync.Mutex{}
	}
	for s.Node != "" {
		if err := ctx.Err(); err != nil {
			r.emit(s, Event{Ev: "run.cancelled", Node: s.Node})
			_ = r.save(s)
			return s, err
		}
		name := s.Node
		n, ok := r.Flow.Nodes[name]
		if !ok {
			return s, fmt.Errorf("node %q is not in flow %s", name, r.Flow.Name)
		}
		r.emit(s, Event{Ev: "node.start", Node: name})
		if n.Kind == KindTerminal {
			s.Node, s.Outcome = "", n.Outcome
			r.emit(s, Event{Ev: "run.end", Node: name, Why: n.Outcome})
			return s, r.save(s)
		}
		// A spent budget runs no agent again: the run ends where a spent
		// limit ends it.
		if why, spent := r.spent(s); spent && n.Kind == KindAgent {
			to := r.Flow.OnLimit
			r.emit(s, Event{Ev: "edge", Node: name, To: to, Why: why})
			s.Why = why
			if to == "" {
				s.Node, s.Outcome = "", "exhausted"
				r.emit(s, Event{Ev: "run.end", Node: name, Why: s.Outcome})
				return s, r.save(s)
			}
			s.Node = to
			if err := r.save(s); err != nil {
				return s, err
			}
			continue
		}
		if err := r.runNode(ctx, name, n, s); err != nil {
			r.emit(s, Event{Ev: "node.failed", Node: name, Why: err.Error()})
			_ = r.save(s)
			return s, err
		}
		to, why := r.next(name, s)
		r.emit(s, Event{Ev: "edge", Node: name, To: to, Why: why})
		s.Node = to
		if err := r.save(s); err != nil {
			return s, err
		}
	}
	return s, nil
}

func (r *Runner) runNode(ctx context.Context, name string, n Node, s *State) error {
	switch n.Kind {
	case KindAgent:
		roles, err := r.dispatch(name, n, s)
		if err != nil {
			return err
		}
		if lensable(n, roles) {
			return r.runLenses(ctx, name, roles, s)
		}
		return r.implement(ctx, name, roles, s)
	case KindSensor:
		// What the work asks to be installed comes first: nothing that needs
		// it is green before.
		res, err := r.dependencies(ctx, name, s)
		if err != nil {
			return err
		}
		if len(res.Failed) == 0 {
			installed := res.Timings
			res = r.Sensors.Run(ctx, n.Stages)
			// Cut short, a stage fails for no fault of the code: resumed, the
			// run senses again instead of paying a turn to repair it.
			if err := ctx.Err(); err != nil {
				return err
			}
			res.Timings = append(installed, res.Timings...)
		}
		res.Stages = slices.Clone(n.Stages)
		s.Sensor = &res
		for _, st := range res.Failed {
			if s.SensorFailures == nil {
				s.SensorFailures = map[string]int{}
			}
			s.SensorFailures[st]++
		}
		for _, t := range res.Timings {
			if s.Sensed == nil {
				s.Sensed = map[string]StageTotal{}
			}
			total := s.Sensed[t.Stage]
			if t.Cached {
				total.Cached++
			} else {
				total.Runs++
				total.Seconds += t.Seconds
			}
			s.Sensed[t.Stage] = total
		}
		r.weighSensors(s, n.Stages)
		r.readDiff(s, n.Stages)
	case KindPolicy:
		v, err := r.Verdicts.Read(s.Context)
		if err != nil {
			return err
		}
		// Only the verdict of this run's audit counts: one left by an earlier
		// run, or none, is never read as this audit's.
		if v == nil || v.Run != s.Run || v.Iter != s.Iter {
			return fmt.Errorf("a auditoria não gravou o veredicto desta execução (gofi verdict write %s --run %s --iter %d)", s.Context, s.Run, s.Iter)
		}
		r.judge(s, v)
		r.weighVerdict(s)
	case KindGate:
		e, err := intake.ReadElicitation(r.work(), s.Elicit)
		if err != nil || e == nil {
			s.Answered = false
			break
		}
		r.emit(s, Event{Ev: "gate.open", Node: name, Why: s.BlockedBy + ": gofi answer " + s.Run})
		answers, ok := r.Gate.Ask(ctx, Question{Run: s.Run, Node: name, Agent: s.BlockedBy, Questions: e.Questions})
		s.Answered = ok
		if ok {
			s.Answers = answers
			r.emit(s, Event{Ev: "gate.answered", Node: name})
			r.unblock(s)
		} else {
			r.emit(s, Event{Ev: "gate.unanswered", Node: name})
		}
		s.Blocked = false
	}
	return nil
}

// unblock marks the agent that stopped as done once its decisions are
// answered: what it left is now the next agent's to carry on.
func (r *Runner) unblock(s *State) {
	if s.BlockedBy == "" {
		return
	}
	agents, _ := Agents(r.Root, s.Run)
	for _, a := range agents {
		if slices.Contains(strings.Split(s.BlockedBy, blockers), a.ID) && a.Status == AgentBlocked {
			a.Status = AgentDone
			_ = saveAgent(r.Root, s.Run, &a)
		}
	}
	s.BlockedBy = ""
}

// dispatch is the roles an agent node runs: the one it names, or those of
// its stage whose triggers hold on the run's facts (0002, D18) — recorded,
// with why, in the run's log. A stage nobody answers stops the run: a change
// nobody can implement is not accepted by skipping it.
func (r *Runner) dispatch(name string, n Node, s *State) ([]role.Role, error) {
	if n.Role != "" {
		for _, rl := range r.Roles {
			if rl.Name == n.Role {
				return []role.Role{rl}, nil
			}
		}
		return []role.Role{{Name: n.Role}}, nil
	}
	facts := r.facts(s)
	choices := role.Dispatch(r.Roles, n.Stage, facts)
	if len(choices) == 0 && n.Optional {
		r.emit(s, Event{Ev: "skip", Node: name, Why: "nenhum papel do estágio " + n.Stage + " dispara: o nó é opcional"})
		return nil, nil
	}
	if len(choices) == 0 {
		return nil, fmt.Errorf("nenhum papel do estágio %s dispara nesta mudança:\n  %s", n.Stage, strings.Join(role.Explain(r.Roles, n.Stage, facts), "\n  "))
	}
	var out []role.Role
	for _, c := range choices {
		r.emit(s, Event{Ev: "dispatch", Node: name, To: c.Role, Why: c.Why})
		for _, rl := range r.Roles {
			if rl.Name == c.Role {
				out = append(out, rl)
			}
		}
	}
	byLayer(out, s.Plan)
	if n.Stage == "implement" {
		out = r.bySide(out, s)
	}
	return out, nil
}

// facts are the run's facts now: the change's, given when the run started,
// and the run's own — the last sensor run, the verdict, the open findings'
// owners. Computed, never read from what a model said.
func (r *Runner) facts(s *State) role.Facts {
	f := role.Facts{}
	for k, v := range r.Facts {
		f[k] = v
	}
	if s.Sensor != nil {
		f["sensor.green"] = len(s.Sensor.Failed) == 0
		for _, st := range s.Sensor.Failed {
			f["sensor.failed("+st+")"] = true
		}
	}
	if s.Verdict != "" {
		f["verdict("+s.Verdict+")"] = true
	}
	for _, o := range s.Open {
		f["owner("+o.Owner+")"] = true
	}
	if s.Stuck {
		f["stuck"] = true
	}
	if s.Plan == nil {
		f["plan.none"] = true
	} else {
		for _, l := range r.due(s) {
			f["layer("+l+")"] = true
		}
		// A plan with no task for the screens of a change that has them
		// leaves them to their role on every pass, as with no plan: a plan
		// that forgot the screen must not leave it to nobody.
		if !slices.Contains(s.Plan.layers(), role.LayerUI) && (f["change.surface(web)"] || f["change.surface(mobile)"]) {
			f["layer("+role.LayerUI+")"] = true
		}
	}
	if r.testsDue(s) {
		f["tests.due"] = true
	}
	if s.Rounds > 0 {
		f["run.reworked"] = true
	}
	if s.Diff != nil {
		for _, l := range s.Diff.Layers {
			f["diff.touches("+l+")"] = true
		}
	} else {
		f["diff.none"] = true
	}
	return f
}

// runAgent runs one role's turn in a session of its own and records the
// agent: its state, its cost, whether it stopped on a decision.
func (r *Runner) runAgent(ctx context.Context, name string, rl role.Role, s *State) error {
	s.Iter++
	s.Agent = name
	s.Lenses = nil
	elicit := filepath.ToSlash(filepath.Join(RunsDir, s.Run, fmt.Sprintf("elicit-%s-%d.json", name, s.Iter)))
	brief := r.Brief(rl, s, elicit)
	if r.side == sideUI {
		// Last, after the words every turn of the run shares.
		brief += "\n" + besideBrief
	}
	prompt := withChange(brief, r.work(), s, rl, r.guides(rl, s))
	shared := sharedText(r.work(), s, rl)
	if s.Answered && s.Elicit != "" {
		if e, err := intake.ReadElicitation(r.work(), s.Elicit); err == nil && e != nil {
			prompt = intake.WithDecisions(prompt, e, s.Answers)
		}
	}
	tier := r.tierOf(rl.Name, s)
	if wide := r.wide(rl, s); wide != "" {
		r.emit(s, Event{Ev: "escalate", Node: name, To: rl.Name, Why: wide})
	}
	s.Worked = append(s.Worked, Ran{Node: name, Role: rl.Name})
	a := &AgentState{ID: AgentID(name, s.Iter), Node: name, Role: rl.Name, Tier: tier, Iter: s.Iter, Status: AgentWorking, Started: r.now()}
	_ = saveAgent(r.Root, s.Run, a)
	atOnce := 1
	if r.side != "" {
		atOnce = 2 // the other side spends from the same budget
	}
	guard := r.guarded(rl, s)
	var before map[string][]byte
	if guard != nil {
		before = snapshot(r.work(), guard.keep)
	}
	tctx, why, cancel := r.Policy.turnContext(ctx, rl.Name)
	res, err := r.Agent.Run(tctx, Turn{Node: name, Role: rl.Name, Agent: a.ID, Iter: s.Iter, Prompt: prompt, Shared: shared, ElicitFile: elicit, Tier: tier, Raised: s.Raised[rl.Name] > 0, Tools: rl.Contract.Tools, BudgetUSD: r.Policy.turnBudget(s.CostUSD, atOnce), Warmed: r.warmed, Dir: r.Work, Side: r.side})
	cancel()
	err = why(err)
	s.CostUSD += res.CostUSD
	a.Ended, a.CostUSD, a.Seconds, a.Usage, a.Model = r.now(), res.CostUSD, res.Seconds, res.Usage, res.Model
	if err != nil {
		a.Status, a.Error = AgentFailed, err.Error()
		_ = saveAgent(r.Root, s.Run, a)
		return err
	}
	if guard != nil {
		undone, added := restore(r.work(), before, guard)
		if len(undone) > 0 {
			r.emit(s, Event{Ev: "guard", Node: name, To: rl.Name, Why: "desfeito — não é deste papel: " + joinFiles(undone)})
		}
		if len(added) > 0 {
			for _, f := range added {
				if !slices.Contains(s.TestSupport, f) {
					s.TestSupport = append(s.TestSupport, f)
				}
			}
			r.emit(s, Event{Ev: "guard", Node: name, To: rl.Name, Why: "mantido — apoio aos testes, criado por este papel: " + joinFiles(added)})
		}
	}
	r.keepProposal(s)
	// A decision the agent wrote and gofi cannot read stops the run: read as
	// nothing, the question would be lost and the work go on without it.
	e, err := intake.ReadElicitation(r.work(), elicit)
	if err != nil {
		a.Status, a.Error = AgentFailed, err.Error()
		_ = saveAgent(r.Root, s.Run, a)
		return fmt.Errorf("%s gravou uma decisão que o gofi não lê: %w", rl.Name, err)
	}
	s.Blocked = e != nil && len(e.Questions) > 0
	switch rl.Contract.Stage {
	case "plan":
		// The plan is what the next stages dispatch on: one gofi cannot read,
		// or none, stops the run.
		p, err := readPlan(r.work(), planFile(s.Run))
		if err == nil && p == nil && !s.Blocked {
			err = fmt.Errorf("o plano não foi gravado em %s", planFile(s.Run))
		}
		// Screens planned for a change with none would be tasks no role is
		// dispatched for.
		if err == nil && p != nil && slices.Contains(p.layers(), role.LayerUI) && !r.Facts["change.surface(web)"] && !r.Facts["change.surface(mobile)"] {
			err = fmt.Errorf("%s: layer %q — a mudança não tem superfície web nem mobile", planFile(s.Run), role.LayerUI)
		}
		if err != nil {
			a.Status, a.Error = AgentFailed, err.Error()
			_ = saveAgent(r.Root, s.Run, a)
			return fmt.Errorf("%s: %w", rl.Name, err)
		}
		if p != nil {
			s.Plan = p
			r.emit(s, Event{Ev: "plan", Node: name, Why: fmt.Sprintf("%d tarefas: %s", len(p.Tasks), strings.Join(p.layers(), ", "))})
			if r.Reach != nil {
				var files []string
				for _, t := range p.Tasks {
					files = append(files, t.Files...)
				}
				r.reach(s, r.Reach(files))
			}
		}
	case "test":
		s.Tested = true
	case "learn":
		if err := r.keepLessons(s); err != nil {
			a.Status, a.Error = AgentFailed, err.Error()
			_ = saveAgent(r.Root, s.Run, a)
			return fmt.Errorf("%s: %w", rl.Name, err)
		}
	}
	s.Answered, s.Answers = false, nil
	a.Status = AgentDone
	if s.Blocked {
		s.Elicit, s.BlockedBy, a.Status = elicit, a.ID, AgentBlocked
	}
	_ = saveAgent(r.Root, s.Run, a)
	return nil
}

var weight = map[string]int{"blocker": 8, "major": 4, "minor": 1}

// judge reads the verdict into the facts the policy's edges are decided on:
// the verdict's category, the open findings, their weight against the
// iteration before, and the findings resolved earlier that are open again.
func (r *Runner) judge(s *State, v *verdict.Verdict) {
	r.keepFindings(s, v)
	var open []Finding
	s.Notes = nil
	score := 0
	for _, f := range v.Findings {
		if f.Severity == "suggestion" {
			continue
		}
		found := Finding{Fingerprint: f.Fingerprint, Severity: f.Severity, Owner: f.Owner, Rule: f.Rule, File: f.File, Message: f.Message}
		// A minor of the contract — a scenario the change could also have
		// had — is the next change's to fix, not this run's: the code is
		// right, and no role of the run may change the contract. It is kept
		// for the person, and stops nothing.
		if f.Severity == "minor" && (f.Owner == "spec" || f.Owner == "pd") {
			s.Notes = append(s.Notes, found)
			continue
		}
		open = append(open, found)
		score += weight[f.Severity]
	}
	now := map[string]bool{}
	for _, f := range open {
		now[f.Fingerprint] = true
	}
	for _, f := range open {
		if !slices.ContainsFunc(s.Seen, func(x Finding) bool { return x.Fingerprint == f.Fingerprint }) {
			s.Seen = append(s.Seen, f)
		}
	}
	resolved := map[string]bool{}
	for _, fp := range s.Resolved {
		resolved[fp] = true
	}
	for _, f := range s.Open {
		if !now[f.Fingerprint] {
			resolved[f.Fingerprint] = true
		}
	}
	s.Previous, s.Score = s.Score, &score
	s.Open = open
	s.Resolved = sortedSet(resolved)
	switch {
	case v.Result == verdict.Approved && len(open) == 0:
		s.Verdict = "clean"
	case v.Result == verdict.Approved:
		s.Verdict = "caveats"
	default:
		s.Verdict = "rejected"
	}
}

// next decides the edge out of a node: the first whose condition holds, or
// on_limit when that edge's limit is spent.
func (r *Runner) next(from string, s *State) (to, why string) {
	for _, e := range r.Flow.outgoing(from) {
		ok, why := r.holds(e.When, s)
		if !ok {
			continue
		}
		key := from + ">" + e.To
		if max := r.Flow.limit(from, e.To); max > 0 && s.Taken[key] >= max {
			return r.Flow.OnLimit, fmt.Sprintf("limite de %s → %s esgotado (%d)", from, e.To, max)
		}
		if r.rework(from, e.To) {
			// The first pass is iteration 1: max_iterations passes in all.
			if max := r.Policy.MaxIterations; max > 0 && s.Rounds+1 >= max {
				return r.Flow.OnLimit, fmt.Sprintf("loop.max_iterations esgotado (%d)", max)
			}
			s.Rounds++
		}
		s.Taken[key]++
		return e.To, why
	}
	// Check guarantees a default edge; this is a flow that skipped it.
	return r.Flow.OnLimit, "nenhuma aresta se aplica"
}

// holds evaluates a condition against the facts, and says which held.
func (r *Runner) holds(w When, s *State) (bool, string) {
	var why []string
	if w.SensorFailed != nil {
		if s.Sensor == nil || len(s.Sensor.Failed) == 0 {
			return false, ""
		}
		if len(*w.SensorFailed) > 0 && !overlaps(*w.SensorFailed, s.Sensor.Failed) {
			return false, ""
		}
		why = append(why, "sensor falhou: "+strings.Join(s.Sensor.Failed, ", "))
	}
	if w.Verdict != "" {
		if s.Verdict != w.Verdict {
			return false, ""
		}
		why = append(why, "veredicto "+s.Verdict)
	}
	if len(w.Owner) > 0 {
		var owners []string
		for _, f := range s.Open {
			owners = append(owners, f.Owner)
		}
		if !overlaps(w.Owner, owners) {
			return false, ""
		}
		why = append(why, "achado do dono "+strings.Join(w.Owner, "/"))
	}
	if w.Progress != nil {
		progress := s.Score != nil && (s.Previous == nil || *s.Score < *s.Previous)
		if progress != *w.Progress {
			return false, ""
		}
		why = append(why, fmt.Sprintf("progresso %v", progress))
	}
	if w.Oscillation != nil {
		osc := oscillates(s)
		if osc != *w.Oscillation {
			return false, ""
		}
		why = append(why, fmt.Sprintf("oscilação %v", osc))
	}
	if w.Accept != nil {
		ok := r.Policy.accepts(s.Verdict)
		if ok != *w.Accept {
			return false, ""
		}
		why = append(why, fmt.Sprintf("aceite %v (veredicto %s, accept %s)", ok, s.Verdict, r.Policy.acceptName()))
	}
	if w.TestsOnly != nil {
		ok := r.testsOnly(s)
		if ok != *w.TestsOnly {
			return false, ""
		}
		why = append(why, fmt.Sprintf("só testes %v", ok))
	}
	if w.Stuck != nil {
		if s.Stuck != *w.Stuck {
			return false, ""
		}
		why = append(why, fmt.Sprintf("sem saída %v", s.Stuck))
	}
	if w.Blocked != nil {
		if s.Blocked != *w.Blocked {
			return false, ""
		}
		why = append(why, fmt.Sprintf("bloqueado %v", s.Blocked))
	}
	if w.Answered != nil {
		if s.Answered != *w.Answered {
			return false, ""
		}
		why = append(why, fmt.Sprintf("respondido %v", s.Answered))
	}
	if len(why) == 0 {
		return true, "padrão"
	}
	return true, strings.Join(why, " · ")
}

// oscillates reports whether a finding resolved before is open again.
func oscillates(s *State) bool {
	resolved := map[string]bool{}
	for _, fp := range s.Resolved {
		resolved[fp] = true
	}
	for _, f := range s.Open {
		if resolved[f.Fingerprint] {
			return true
		}
	}
	return false
}

func (r *Runner) emit(s *State, e Event) {
	if r.parent != nil {
		r.parent.emit(s, e)
		return
	}
	if r.mu != nil {
		r.mu.Lock()
		defer r.mu.Unlock()
	}
	r.seq++
	e.Seq = r.seq
	e.T = r.now()
	e.CostUSD, e.Run = s.CostUSD, s.Run
	line, _ := json.Marshal(e)
	p := filepath.Join(Dir(r.Root, s.Run), "events.ndjson")
	if f, err := os.OpenFile(p, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644); err == nil {
		_, _ = f.Write(append(line, '\n'))
		_ = f.Close()
	}
	if r.OnEvent != nil {
		r.OnEvent(e)
	}
}

func (r *Runner) save(s *State) error {
	s.Updated = r.now()
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	p := filepath.Join(Dir(r.Root, s.Run), "state.json")
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

func (r *Runner) work() string {
	if r.Work != "" {
		return r.Work
	}
	return r.Root
}

func (r *Runner) now() time.Time {
	if r.Now != nil {
		return r.Now()
	}
	return time.Now().UTC()
}

// LoadState reads a run's state.
func LoadState(root, run string) (*State, error) {
	data, err := os.ReadFile(filepath.Join(Dir(root, run), "state.json"))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("no run %s", run)
		}
		return nil, err
	}
	var s State
	if err := json.Unmarshal(data, &s); err != nil {
		return nil, err
	}
	if s.Schema != StateSchema {
		return nil, errors.New("run " + run + ": state of another schema")
	}
	if s.Taken == nil {
		s.Taken = map[string]int{}
	}
	return &s, nil
}

// TakeUp starts a run from the work another kept, at node: what that run
// had planned and tested is this one's to go on from, not to do again.
func (s *State) TakeUp(prior *State, node string) {
	s.Node, s.From = node, prior.Run
	s.Plan, s.Tested = prior.Plan, prior.Tested
	s.TestSupport = slices.Clone(prior.TestSupport)
	// What the person said of a dependency stands; installed, it was in the
	// tree that run had.
	for _, d := range prior.Dependencies {
		if d.State == DepInstalled {
			d.State = DepApproved
		}
		s.Dependencies = append(s.Dependencies, d)
	}
}

// Events reads a run's log, in order.
func Events(root, run string) ([]Event, error) {
	data, err := os.ReadFile(filepath.Join(Dir(root, run), "events.ndjson"))
	if err != nil {
		return nil, err
	}
	var out []Event
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		var e Event
		if json.Unmarshal([]byte(line), &e) == nil {
			out = append(out, e)
		}
	}
	return out, nil
}

// AppendEvent writes one more event to a run's log, after the runtime's:
// what happens to a run past its terminal node — landing — is in the same
// log gofi logs and gofi watch read.
func AppendEvent(root, run string, e Event) Event {
	e.Seq, e.Run = countEvents(root, run)+1, run
	if e.T.IsZero() {
		e.T = time.Now().UTC()
	}
	line, _ := json.Marshal(e)
	if f, err := os.OpenFile(filepath.Join(Dir(root, run), "events.ndjson"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644); err == nil {
		_, _ = f.Write(append(line, '\n'))
		_ = f.Close()
	}
	return e
}

func countEvents(root, run string) int {
	evs, _ := Events(root, run)
	if len(evs) == 0 {
		return 0
	}
	return evs[len(evs)-1].Seq
}

func overlaps(a, b []string) bool {
	set := map[string]bool{}
	for _, x := range a {
		set[x] = true
	}
	for _, y := range b {
		if set[y] {
			return true
		}
	}
	return false
}

func sortedSet(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// Stream reads a run's events as gofi run --events writes them, one JSON
// line each, until the reader ends — how a conductor follows a delivery it
// started as a subprocess.
func Stream(r io.Reader) <-chan Event {
	ch := make(chan Event)
	go func() {
		defer close(ch)
		sc := bufio.NewScanner(r)
		sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
		for sc.Scan() {
			var e Event
			if json.Unmarshal(sc.Bytes(), &e) == nil && e.Ev != "" {
				ch <- e
			}
		}
	}()
	return ch
}
