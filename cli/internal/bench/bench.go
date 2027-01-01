// Package bench measures the loop (0002, §10): a fixed suite of changes,
// each built to exercise one thing — a change that should pass at once, a
// contract with a gap, a trap that tends to need rework, a change of two
// layers —, delivered on a copy of the project that never lands, and what
// each run did read back from its folder: accepted or not, the rounds, the
// cost by role, the lessons it proposed, the caveats of its contract.
// Nothing in it is a model's word.
package bench

import (
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/joaoprofile/gofi/cli/internal/docs"

	"github.com/joaoprofile/gofi/cli/internal/learn"
	"github.com/joaoprofile/gofi/cli/internal/loop"
)

//go:embed all:suites
var suites embed.FS

// Schema names the format of a suite and of a benchmark's result.
const Schema = "gofi-bench/v1"

// Dir is where a project keeps its benchmarks' results.
const Dir = ".gofi/bench"

// Suite is the changes a language's benchmark delivers.
type Suite struct {
	Schema   string   `yaml:"schema"`
	Language string   `yaml:"language"`
	Changes  []Change `yaml:"changes"`
}

// Change is one change of a suite, and what it is built to show.
type Change struct {
	ID     string `yaml:"id" json:"id"`
	Kind   string `yaml:"kind" json:"kind"`
	Expect string `yaml:"expect" json:"expect"`
	// Surfaces are what the change touches besides the backend: it is of
	// the suite only in a project that has them all.
	Surfaces []string `yaml:"surfaces,omitempty" json:"surfaces,omitempty"`
}

// For is the suite for a project of these surfaces: the changes whose
// surfaces it has, and the ids of those left out.
func (s *Suite) For(surfaces []string) (*Suite, []string) {
	out := &Suite{Schema: s.Schema, Language: s.Language}
	var left []string
	for _, c := range s.Changes {
		if slices.ContainsFunc(c.Surfaces, func(need string) bool { return !slices.Contains(surfaces, need) }) {
			left = append(left, c.ID)
			continue
		}
		out.Changes = append(out.Changes, c)
	}
	return out, left
}

// Load is the suite of a language; ok is false when gofi has none.
func Load(language string) (*Suite, bool, error) {
	data, err := suites.ReadFile(path.Join("suites", language, "suite.yaml"))
	if err != nil {
		return nil, false, nil
	}
	var s Suite
	if err := yaml.Unmarshal(data, &s); err != nil {
		return nil, true, fmt.Errorf("suite %s: %w", language, err)
	}
	return &s, true, nil
}

// changeHome is where a suite's change goes in a project: the folder of the
// first context its proposal names, as gofi change new puts it.
func changeHome(root, src, id string) (string, error) {
	data, err := suites.ReadFile(path.Join(src, "proposal.md"))
	if err != nil {
		return "", err
	}
	fm, _ := docs.Parse(string(data))
	contexts := fm.List("contextos")
	if len(contexts) == 0 {
		return "", fmt.Errorf("%s: a proposta não diz os contextos", src)
	}
	return filepath.Join(root, "specs", contexts[0], "changes", id), nil
}

// Write puts the suite's changes in a project, each in its context's folder.
func (s *Suite) Write(root string) error {
	for _, c := range s.Changes {
		src := path.Join("suites", s.Language, c.ID)
		home, err := changeHome(root, src, c.ID)
		if err != nil {
			return err
		}
		err = fs.WalkDir(suites, src, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			data, err := suites.ReadFile(p)
			if err != nil {
				return err
			}
			dst := filepath.Join(home, filepath.FromSlash(strings.TrimPrefix(p, src+"/")))
			if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
				return err
			}
			return os.WriteFile(dst, data, 0o644)
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// Result is a benchmark: each change's run, and the totals.
type Result struct {
	Schema   string    `json:"schema"`
	ID       string    `json:"id"`
	Language string    `json:"language"`
	Runs     []RunStat `json:"runs"`
	// CostUSD is what the runs spent; ByRole, by role.
	CostUSD float64            `json:"cost_usd"`
	ByRole  map[string]float64 `json:"by_role"`
	// Accepted counts the changes accepted; FirstPass those accepted with
	// no rework.
	Accepted  int `json:"accepted"`
	FirstPass int `json:"first_pass"`
	// What a change to gofi is accepted by (0004, §5): the time the runs
	// took, what their turns read and wrote, where both went — by role and
	// by sensor stage — and the models that answered.
	Seconds float64                    `json:"seconds,omitempty"`
	Usage   loop.Usage                 `json:"usage"`
	Roles   map[string]RoleStat        `json:"roles,omitempty"`
	Sensors map[string]loop.StageTotal `json:"sensors,omitempty"`
	Models  []string                   `json:"models,omitempty"`
}

// RoleStat is what a role's turns cost over a benchmark.
type RoleStat struct {
	Turns   int        `json:"turns"`
	CostUSD float64    `json:"cost_usd"`
	Seconds float64    `json:"seconds"`
	Usage   loop.Usage `json:"usage"`
}

// RunStat is one change's run as it ended.
type RunStat struct {
	Change
	Run      string  `json:"run,omitempty"`
	Outcome  string  `json:"outcome"`
	Rounds   int     `json:"rounds"`
	CostUSD  float64 `json:"cost_usd"`
	Turns    int     `json:"turns"`
	Findings int     `json:"findings"`
	Notes    int     `json:"notes"`
	Lessons  int     `json:"lessons"`
	// Roles are the roles that implemented, in the order they ran.
	Roles []string `json:"roles"`
	// Seconds is the run from its first event to its last; AgentSeconds and
	// SensorSeconds what its turns and its sensors took of it.
	Seconds       float64    `json:"seconds,omitempty"`
	AgentSeconds  float64    `json:"agent_seconds,omitempty"`
	SensorSeconds float64    `json:"sensor_seconds,omitempty"`
	Usage         loop.Usage `json:"usage"`
}

// Collect reads what each change of the suite's run did, from the runs of
// the project at dir.
func Collect(dir, id string, s *Suite) (*Result, error) {
	res := &Result{Schema: Schema, ID: id, Language: s.Language, ByRole: map[string]float64{},
		Roles: map[string]RoleStat{}, Sensors: map[string]loop.StageTotal{}}
	infos, err := loop.List(dir)
	if err != nil {
		return nil, err
	}
	latest := map[string]string{}
	for _, i := range infos {
		if st := i.State; st != nil && st.Run > latest[st.Change] {
			latest[st.Change] = st.Run
		}
	}
	for _, c := range s.Changes {
		rs := RunStat{Change: c, Outcome: "não rodou", Roles: []string{}}
		if run := latest[c.ID]; run != "" {
			st, err := loop.LoadState(dir, run)
			if err != nil {
				return nil, err
			}
			rs.Run, rs.Outcome, rs.Rounds, rs.CostUSD = run, st.Outcome, st.Rounds, st.CostUSD
			rs.Findings, rs.Notes = len(st.Seen), len(st.Notes)
			agents, _ := loop.Agents(dir, run)
			rs.Turns = len(agents)
			for _, a := range agents {
				res.ByRole[a.Role] += a.CostUSD
				if a.Node == "implement" && !contains(rs.Roles, a.Role) {
					rs.Roles = append(rs.Roles, a.Role)
				}
				role := res.Roles[a.Role]
				role.Turns++
				role.CostUSD += a.CostUSD
				role.Seconds += a.Seconds
				rs.AgentSeconds += a.Seconds
				if a.Usage != nil {
					add(&role.Usage, *a.Usage)
					add(&rs.Usage, *a.Usage)
				}
				res.Roles[a.Role] = role
				if a.Model != "" && !contains(res.Models, a.Model) {
					res.Models = append(res.Models, a.Model)
				}
			}
			for stage, t := range st.Sensed {
				total := res.Sensors[stage]
				total.Runs += t.Runs
				total.Cached += t.Cached
				total.Seconds += t.Seconds
				res.Sensors[stage] = total
				rs.SensorSeconds += t.Seconds
			}
			if evs, err := loop.Events(dir, run); err == nil && len(evs) > 1 {
				rs.Seconds = evs[len(evs)-1].T.Sub(evs[0].T).Seconds()
			}
			if l, err := learn.Load(dir, run); err == nil {
				rs.Lessons = len(l.Lessons)
			}
			if st.Outcome == "accepted" {
				res.Accepted++
				if st.Rounds == 0 {
					res.FirstPass++
				}
			}
		}
		res.CostUSD += rs.CostUSD
		res.Seconds += rs.Seconds
		add(&res.Usage, rs.Usage)
		res.Runs = append(res.Runs, rs)
	}
	sort.Strings(res.Models)
	return res, nil
}

func add(to *loop.Usage, u loop.Usage) {
	to.Input += u.Input
	to.Output += u.Output
	to.CacheRead += u.CacheRead
	to.CacheWrite += u.CacheWrite
	to.Tools += u.Tools
}

// read is what a turn read in all: what it sent new, and what it read from
// and wrote to the cache.
func read(u loop.Usage) int { return u.Input + u.CacheRead + u.CacheWrite }

func clock(seconds float64) string {
	return (time.Duration(seconds) * time.Second).Round(time.Second).String()
}

func contains(s []string, v string) bool {
	for _, x := range s {
		if x == v {
			return true
		}
	}
	return false
}

// Save keeps a benchmark's result in a project, as JSON and as the report a
// person reads.
func (r *Result) Save(root string) (string, error) {
	dir := filepath.Join(root, filepath.FromSlash(Dir))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	data, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(filepath.Join(dir, r.ID+".json"), append(data, '\n'), 0o644); err != nil {
		return "", err
	}
	p := filepath.Join(dir, r.ID+".md")
	return p, os.WriteFile(p, []byte(r.Report()), 0o644)
}

// Report is the result for a person.
func (r *Result) Report() string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Benchmark `%s` — %s\n\n", r.ID, r.Language)
	fmt.Fprintf(&b, "%d de %d aceitas · %d na primeira volta · US$ %.2f\n\n", r.Accepted, len(r.Runs), r.FirstPass, r.CostUSD)
	if r.Seconds > 0 || read(r.Usage) > 0 {
		fmt.Fprintf(&b, "%s de execução · %d tokens de entrada (%d do cache) · %d de saída · %d chamadas de ferramenta\n\n",
			clock(r.Seconds), read(r.Usage), r.Usage.CacheRead, r.Usage.Output, r.Usage.Tools)
	}
	if len(r.Models) > 0 {
		fmt.Fprintf(&b, "Modelos: %s\n\n", strings.Join(r.Models, ", "))
	}
	b.WriteString("| Mudança | Mede | Resultado | Voltas | Achados | Ressalvas | Lições | Implementaram | Turnos | US$ | Tempo | Agentes | Sensores | Tokens de entrada | Tokens de saída |\n|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|\n")
	for _, s := range r.Runs {
		fmt.Fprintf(&b, "| %s | %s | %s | %d | %d | %d | %d | %s | %d | %.2f | %s | %s | %s | %d | %d |\n",
			s.ID, s.Kind, s.Outcome, s.Rounds, s.Findings, s.Notes, s.Lessons, strings.Join(s.Roles, ", "), s.Turns, s.CostUSD,
			clock(s.Seconds), clock(s.AgentSeconds), clock(s.SensorSeconds), read(s.Usage), s.Usage.Output)
	}
	b.WriteString("\n## O que cada mudança devia mostrar\n\n")
	for _, s := range r.Runs {
		fmt.Fprintf(&b, "- **%s** — %s\n", s.ID, s.Expect)
	}
	roles := make([]string, 0, len(r.ByRole))
	for role := range r.ByRole {
		roles = append(roles, role)
	}
	sort.Slice(roles, func(i, j int) bool { return r.ByRole[roles[i]] > r.ByRole[roles[j]] })
	b.WriteString("\n## Custo por papel\n\n| Papel | US$ | Turnos | Tempo | Tokens de entrada | Do cache | Tokens de saída | Ferramentas |\n|---|---|---|---|---|---|---|---|\n")
	for _, role := range roles {
		st := r.Roles[role]
		fmt.Fprintf(&b, "| %s | %.2f | %d | %s | %d | %d | %d | %d |\n", role, r.ByRole[role], st.Turns, clock(st.Seconds),
			read(st.Usage), st.Usage.CacheRead, st.Usage.Output, st.Usage.Tools)
	}
	if len(r.Sensors) > 0 {
		stages := make([]string, 0, len(r.Sensors))
		for stage := range r.Sensors {
			stages = append(stages, stage)
		}
		sort.Slice(stages, func(i, j int) bool {
			if a, b := r.Sensors[stages[i]].Seconds, r.Sensors[stages[j]].Seconds; a != b {
				return a > b
			}
			return stages[i] < stages[j]
		})
		b.WriteString("\n## Tempo por sensor\n\n| Estágio | Rodou | Do cache | Tempo |\n|---|---|---|---|\n")
		for _, stage := range stages {
			t := r.Sensors[stage]
			fmt.Fprintf(&b, "| %s | %d | %d | %s |\n", stage, t.Runs, t.Cached, clock(t.Seconds))
		}
	}
	return b.String()
}
