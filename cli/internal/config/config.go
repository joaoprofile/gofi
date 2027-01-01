package config

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

const (
	FileName       = ".gofi.yaml"
	CurrentVersion = 2

	// AIHostClaudeVSCode is the ai.host older releases wrote for Claude Code;
	// still accepted. New projects write the host package's IDs.
	AIHostClaudeVSCode = "claude-vscode"

	LanguageGo     = "go"
	LanguageRust   = "rust"
	LanguageJava   = "java"
	LanguageCSharp = "csharp"
	LanguagePython = "python"
	LanguageNodeJS = "nodejs"

	ModelFable52  = "claude-fable-5-2"
	ModelFable51  = "claude-fable-5-1"
	ModelFable5   = "claude-fable-5"
	ModelOpus56   = "claude-opus-5-6"
	ModelOpus55   = "claude-opus-5-5"
	ModelOpus5    = "claude-opus-5"
	ModelOpus48   = "claude-opus-4-8"
	ModelOpus47   = "claude-opus-4-7"
	ModelSonnet56 = "claude-sonnet-5-6"
	ModelSonnet55 = "claude-sonnet-5-5"
	ModelSonnet5  = "claude-sonnet-5"
	ModelSonnet46 = "claude-sonnet-4-6"
	ModelHaiku55  = "claude-haiku-5-5"
	ModelHaiku45  = "claude-haiku-4-5"

	// DefaultModel is what the init wizard preselects. It is pinned rather than
	// derived from the head of Models(), so adding a newer release offers it
	// without changing what a project gets when the user just presses enter.
	// It is the session's model — free conversation, outside a plan's phases —
	// so the standard tier: each phase runs on its own tier's model, and PRD
	// and spec on the deep one.
	DefaultModel = ModelSonnet55

	AgentPD     = "gofi-pd"
	AgentSpec   = "gofi-spec"
	AgentEng    = "gofi-eng"
	AgentUI     = "gofi-ui"
	AgentOps    = "gofi-ops"
	AgentQA     = "gofi-qa"
	AgentDoc    = "gofi-doc"
	AgentStatus = "gofi-status"
	AgentRun    = "gofi-run"

	// UI design systems, keyed by surface.
	DSWeb    = "gofi-ui"
	DSMobile = "gofi-ui-native"

	// UI surface frameworks. The field is free-form — a project may name one
	// that is not here — and these are the ones gofi recognises on its own.
	FrameworkReact       = "react"
	FrameworkReactNative = "react-native"
	FrameworkAngular     = "angular"
	FrameworkVue         = "vue"
	FrameworkSvelte      = "svelte"
	FrameworkAstro       = "astro"

	// UI brand presets (gofi-ui skill).
	BrandBlue   = "blue"
	BrandViolet = "violet"
	BrandGreen  = "green"

	// UI styling / state / testing defaults per surface.
	StylingTailwind    = "tailwind"
	StylingStylesheet  = "stylesheet"
	StateTanstackQuery = "tanstack-query"
	TestingVitest      = "vitest"
	TestingJest        = "jest"

	// Ops enums (gofi-ops skill). First-class values shown; others accepted.
	CloudOCI   = "oci"
	CloudAWS   = "aws"
	CloudGCP   = "gcp"
	CloudAzure = "azure"

	IaCTerraform = "terraform"
	IaCOpenTofu  = "opentofu"
	IaCPulumi    = "pulumi"

	CICDGitHubActions = "github-actions"
	CICDAzureDevOps   = "azure-devops"
	CICDGitLabCI      = "gitlab-ci"
	CICDOCIDevOps     = "oci-devops"

	// Deploy runtime targets (gofi-ops `ops.target`).
	TargetK8s                = "k8s"
	TargetOKE                = "oke"
	TargetEKS                = "eks"
	TargetGKE                = "gke"
	TargetSwarm              = "swarm"
	TargetContainerInstances = "container-instances"
	TargetPaaS               = "paas"

	// Image registries (gofi-ops `ops.registry`).
	RegistryOCIR = "ocir"
	RegistryECR  = "ecr"
	RegistryGAR  = "gar"
	RegistryACR  = "acr"

	DefaultOpsPath = "ops"
)

// Model is one entry of the model picker: the ID recorded in .gofi.yaml, the
// name a picker shows, and a short note on what the family is for. The note is
// carried only by the newest member of each family — repeating it down the list
// would say nothing about the choice between two Opus releases.
type Model struct {
	ID    string
	Label string
	Note  string
}

// Models returns the canonical Claude models, ordered by family (flagship →
// light) and, within a family, newest → oldest.
//
// Single source of truth: the `gofi init` wizard offers exactly this list and
// seeds the pick into .gofi.yaml as `ai.models`, which is the list the gofi-ai
// extension's /model picker reads. Adding a model is one entry here (plus a
// Model* const above) and it appears in every picker at once.
func Models() []Model {
	return []Model{
		{ModelFable52, "Fable 5.2", "most capable"},
		{ModelFable51, "Fable 5.1", ""},
		{ModelFable5, "Fable 5", ""},
		{ModelOpus56, "Opus 5.6", ""},
		{ModelOpus55, "Opus 5.5", ""},
		{ModelOpus5, "Opus 5", ""},
		{ModelOpus48, "Opus 4.8", ""},
		{ModelOpus47, "Opus 4.7", ""},
		{ModelSonnet56, "Sonnet 5.6", "fast & sharp"},
		{ModelSonnet55, "Sonnet 5.5", ""},
		{ModelSonnet5, "Sonnet 5", ""},
		{ModelSonnet46, "Sonnet 4.6", ""},
		{ModelHaiku55, "Haiku 5.5", "fastest"},
		{ModelHaiku45, "Haiku 4.5", ""},
	}
}

// AllModels returns just the IDs from Models, for the callers that validate or
// serialise them.
func AllModels() []string {
	models := Models()
	out := make([]string, 0, len(models))
	for _, m := range models {
		out = append(out, m.ID)
	}
	return out
}

type GofiConfig struct {
	Version  int        `yaml:"version"`
	Project  Project    `yaml:"project"`
	Backend  *Backend   `yaml:"backend,omitempty"`
	Frontend *UISurface `yaml:"frontend,omitempty"`
	Mobile   *UISurface `yaml:"mobile,omitempty"`
	// Surfaces holds UI surfaces beyond the web front end and the mobile app —
	// a back office, an admin console — keyed by the name the project gave
	// them. Absence means there are none.
	Surfaces map[string]*UISurface `yaml:"surfaces,omitempty"`
	Ops      *Ops                  `yaml:"ops,omitempty"`
	AI       AI                    `yaml:"ai"`
	Sources  Sources               `yaml:"sources"`
	Graph    *Graph                `yaml:"graph,omitempty"`
	Test     TestSection           `yaml:"test"`
	Hsec     HsecConfig            `yaml:"hsec"`
	Sonar    SonarConfig           `yaml:"sonar"`
	// Loop configures the delivery loop (gofi run). Absent, its defaults hold.
	Loop *Loop `yaml:"loop,omitempty"`
}

// Loop configures gofi run (decision 0002).
type Loop struct {
	// Sensors maps a sensor stage (build, test, static, …) to the command
	// that checks it, run from the project root. A stage with no command is
	// recorded as not checked — never as passed. test defaults to the test
	// section's default task.
	Sensors map[string]Sensor `yaml:"sensors,omitempty"`
	// GateTimeout is how long a run waits for a decision to be answered
	// (gofi answer) before it ends in impasse: a Go duration, 30m when
	// empty, 0 not to wait.
	GateTimeout string `yaml:"gate_timeout,omitempty"`
	// MaxIterations bounds how many times a run goes back to work after a
	// sensor or the audit refused it — repairs and fixes alike. 0: only the
	// flow's own limits.
	MaxIterations int `yaml:"max_iterations,omitempty"`
	// BudgetUSD is what a run may spend on its agents; once spent, no agent
	// runs again and the run ends exhausted. 0: no budget.
	BudgetUSD float64 `yaml:"budget_usd,omitempty"`
	// Accept is the verdict a change is accepted on: clean (the default — no
	// finding open) or ressalvas (approved with minors or majors open).
	Accept string `yaml:"accept,omitempty"`
	// Escalate is when a role that does not progress runs one tier up:
	// on_no_progress (the default — after two iterations without
	// progress), on_first_reject (at once), never.
	Escalate string `yaml:"escalate,omitempty"`
	// AuditParallel is how many lenses of an audit run at once; 0, all.
	AuditParallel int `yaml:"audit_parallel,omitempty"`
	// Plan is how a backend change is implemented: empty, one role does every
	// layer in one turn; layers, gofi-plan splits it and a role per layer
	// implements its part — more turns, each narrower.
	Plan string `yaml:"plan,omitempty"`
	// Implement is how a change of a backend and a screen is written:
	// parallel (the default — both at once, each in a tree of its own, when
	// the design says what the screen consumes) or serial.
	Implement string `yaml:"implement,omitempty"`
	// TurnBudgetUSD bounds what one agent turn may spend; 0, only what is
	// left of budget_usd. The engine stops the turn there.
	TurnBudgetUSD float64 `yaml:"turn_budget_usd,omitempty"`
	// TurnTimeout bounds how long one agent turn may take: a Go duration,
	// 45m when empty, 0 for no limit. A turn cut stops the run, resumable.
	TurnTimeout string `yaml:"turn_timeout,omitempty"`
	// Audit is how the audit runs: lenses (the default — every lens the
	// change's facts dispatch, at once) or single (the general lens alone,
	// a fraction of the cost; gofi bench audit measures what it misses).
	Audit string `yaml:"audit,omitempty"`
	// MaxAgents is how many changes gofi run --all delivers at once, each
	// in a worktree of its own; 0 or 1, one after another in the tree.
	MaxAgents int `yaml:"max_agents,omitempty"`
	// RunBudgetUSD is what gofi run --all may spend on all its changes
	// together; 0: no budget beyond each run's.
	RunBudgetUSD float64 `yaml:"run_budget_usd,omitempty"`
}

// Sensor is how a stage is checked: a command whose file:line output is
// read — written as a string —, or {run, format, report} for a tool that
// writes a report — SARIF, JUnit — to a file.
type Sensor struct {
	Run    string `yaml:"run"`
	Format string `yaml:"format,omitempty"`
	Report string `yaml:"report,omitempty"`
}

// UnmarshalYAML reads a stage written as its command alone.
func (s *Sensor) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind == yaml.ScalarNode {
		s.Run = n.Value
		return nil
	}
	type plain Sensor
	return n.Decode((*plain)(s))
}

// MarshalYAML writes a stage that is only a command as that command.
func (s Sensor) MarshalYAML() (interface{}, error) {
	if s.Format == "" && s.Report == "" {
		return s.Run, nil
	}
	type plain Sensor
	return plain(s), nil
}

// NamedSurface pairs a UI surface with the name it answers to.
type NamedSurface struct {
	Name    string
	Surface *UISurface
}

// Key is where the surface sits in the document, so a message can point at a
// line the user can find.
func (n NamedSurface) Key() string {
	if n.Name == "frontend" || n.Name == "mobile" {
		return n.Name
	}
	return "surfaces." + n.Name
}

// UISurfaces returns every declared UI surface — frontend and mobile first, then
// the extra ones in name order. Callers that treat all surfaces alike (graph
// scopes, sonar sources) walk this instead of naming two blocks and silently
// skipping the rest.
func (c *GofiConfig) UISurfaces() []NamedSurface {
	out := make([]NamedSurface, 0, 2+len(c.Surfaces))
	if c.Frontend != nil {
		out = append(out, NamedSurface{"frontend", c.Frontend})
	}
	if c.Mobile != nil {
		out = append(out, NamedSurface{"mobile", c.Mobile})
	}
	names := make([]string, 0, len(c.Surfaces))
	for name := range c.Surfaces {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if s := c.Surfaces[name]; s != nil {
			out = append(out, NamedSurface{name, s})
		}
	}
	return out
}

// Backend carries the backend language and its source folder. nil for a
// front-only project (web and/or mobile, no server-side code).
//
//   - Language is the backend toolchain (go | rust | java | csharp | python | nodejs).
//   - Path is the source folder inside Project.Root that holds the code
//     (e.g. "src", "services", "backend"). Defaults to "src".
type Backend struct {
	Language string `yaml:"language"`
	Path     string `yaml:"path"`
	// Module is the backend's module or package as the project declared it
	// — com.acme.svc in Java —: where its code is in a tree whose folders
	// follow it.
	Module string `yaml:"module,omitempty"`
}

// UISurface is one front-end surface — the shape of both the top-level
// `frontend:` (web) and `mobile:` blocks. Mirrors the gofi-ui skill schema.
//
// Only Framework and Path are constrained. Brand, Styling, State, Forms, I18n,
// Testing and DS are free-form: `gofi init` seeds the gofi presets (blue,
// tailwind, tanstack-query, gofi-ui …), but a project that brought its own
// design system or stack writes its own values here and the skill reads them
// verbatim. DS is the design system package the surface uses, or "" when the
// surface opts out of a design system.
//
// Legacy names a stack the surface is migrating away from (e.g. "antd"); the
// gofi-ui skill treats anything built on it as code to replace, not to extend.
type UISurface struct {
	Framework string `yaml:"framework"`
	Path      string `yaml:"path"`
	Brand     string `yaml:"brand,omitempty"`
	Styling   string `yaml:"styling,omitempty"`
	State     string `yaml:"state,omitempty"`
	Forms     string `yaml:"forms,omitempty"`
	I18n      string `yaml:"i18n,omitempty"`
	Testing   string `yaml:"testing,omitempty"`
	DS        string `yaml:"ds,omitempty"`
	Legacy    string `yaml:"legacy,omitempty"`
}

// Ops carries the platform/delivery block the gofi-ops skill reads. `gofi init`
// seeds the first-class stack (see DefaultOps); the user adjusts it afterwards
// via `gofi config` or by editing .gofi.yaml — the inline comments emitted by
// MarshalYAML list the accepted values for each field.
type Ops struct {
	Cloud    string `yaml:"cloud,omitempty"`
	IaC      string `yaml:"iac,omitempty"`
	Target   string `yaml:"target,omitempty"`
	CICD     string `yaml:"cicd,omitempty"`
	Registry string `yaml:"registry,omitempty"`
	Path     string `yaml:"path,omitempty"`
}

// MarshalYAML emits the ops block with an inline comment on each field listing
// the accepted values, so a freshly written .gofi.yaml documents the options
// the user can switch to. Empty fields are omitted (mirrors the omitempty tags).
func (o Ops) MarshalYAML() (interface{}, error) {
	fields := []struct{ key, val, opts string }{
		{"cloud", o.Cloud, "oci | aws | gcp | azure"},
		{"iac", o.IaC, "terraform | opentofu | pulumi"},
		{"target", o.Target, "k8s | oke | eks | gke | swarm | container-instances | paas"},
		{"cicd", o.CICD, "github-actions | azure-devops | gitlab-ci | oci-devops"},
		{"registry", o.Registry, "ocir | ecr | gar | acr"},
		{"path", o.Path, ""},
	}
	node := &yaml.Node{Kind: yaml.MappingNode}
	for _, f := range fields {
		if f.val == "" {
			continue
		}
		key := &yaml.Node{Kind: yaml.ScalarNode, Value: f.key}
		val := &yaml.Node{Kind: yaml.ScalarNode, Value: f.val}
		if f.opts != "" {
			val.LineComment = f.opts
		}
		node.Content = append(node.Content, key, val)
	}
	return node, nil
}

// HsecConfig drives the `gofi hsec` command (Horusec SAST). gofi renders this
// into a horusec-config.json under <project>/.gofi/ at install time and
// invokes the horusec binary against it.
//
// UseDocker is off by default: without Docker horusec only runs its native
// engine, so Go/npm/dependency tools (GoSec, Semgrep, GitLeaks, NpmAudit,
// OWASP Dependency Check, Trivy) are skipped. Manager is optional; the
// repository token that authorises publishing is never stored here — it is
// read from HORUSEC_REPOSITORY_AUTHORIZATION when `gofi hsec start --publish`
// runs.
type HsecConfig struct {
	Enabled                    bool               `yaml:"enabled"`
	IgnorePaths                []string           `yaml:"ignore_paths,omitempty"`
	SeverityThreshold          string             `yaml:"severity_threshold"` // CRITICAL | HIGH | MEDIUM | LOW
	ReturnErrorOnFinding       bool               `yaml:"return_error_on_finding"`
	OutputFormat               string             `yaml:"output_format"` // text | json | sarif
	OutputFile                 string             `yaml:"output_file,omitempty"`
	TimeoutSeconds             int                `yaml:"timeout_seconds,omitempty"`
	UseDocker                  bool               `yaml:"use_docker,omitempty"`
	DockerRuntime              string             `yaml:"docker_runtime,omitempty"` // host | isolated
	EnableGitHistory           bool               `yaml:"enable_git_history,omitempty"`
	EnableCommitAuthor         bool               `yaml:"enable_commit_author,omitempty"`
	EnableOwaspDependencyCheck bool               `yaml:"enable_owasp_dependency_check,omitempty"`
	FalsePositives             []HsecSuppression  `yaml:"false_positives,omitempty"`
	RiskAccepts                []HsecSuppression  `yaml:"risk_accepts,omitempty"`
	Manager                    *HsecManagerConfig `yaml:"manager,omitempty"`
}

// Docker runtimes for hsec. Isolated runs the official horusec image against a
// pinned Docker daemon in a container, for hosts whose Docker version horusec
// v2 cannot parse.
const (
	HsecDockerRuntimeHost     = "host"
	HsecDockerRuntimeIsolated = "isolated"
)

// HsecSuppression takes a finding out of the verdict: as a false positive (not
// a vulnerability) or a risk accept (real, tolerated on purpose). It matches by
// rule, not by horusec's hash — the hash includes the line number and changes
// whenever code above it moves.
// Path is a glob (** allowed) relative to the project root; Code is a
// substring of the flagged snippet. Reason is mandatory.
type HsecSuppression struct {
	Rule   string `yaml:"rule"`
	Path   string `yaml:"path,omitempty"`
	Code   string `yaml:"code,omitempty"`
	Reason string `yaml:"reason"`
}

// HsecManagerConfig points at the Horusec Manager that receives published
// analyses. URL is the server base (horusec appends /api/analysis itself).
type HsecManagerConfig struct {
	URL            string `yaml:"url"`
	RepositoryName string `yaml:"repository_name"`
	TimeoutSeconds int    `yaml:"timeout_seconds,omitempty"`
}

// SonarConfig drives the `gofi sonar` command (SonarQube / SonarCloud static
// analysis). gofi renders this into a sonar-project.properties under
// <project>/.gofi/ every time `gofi sonar` runs, then invokes the sonar-scanner
// binary against it.
//
// The server URL and authentication token are read from the environment
// (SONAR_HOST_URL / SONAR_TOKEN — typically exported from .env) and are never
// stored in the YAML. HostURL here is only an optional non-secret override for
// the server URL when you prefer to pin it per project.
//
// Sources scopes analysis to the project's own code folders; Exclusions drops
// everything that is not first-party project code (tests, mocks, generated
// code, the vendored SDK under .gofi/, build artefacts), so reports reflect
// only the code the team actually owns.
type SonarConfig struct {
	Enabled        bool     `yaml:"enabled"`
	ProjectKey     string   `yaml:"project_key"`
	ProjectName    string   `yaml:"project_name,omitempty"`
	HostURL        string   `yaml:"host_url,omitempty"`
	Sources        []string `yaml:"sources,omitempty"`
	Exclusions     []string `yaml:"exclusions,omitempty"`
	CoverageReport string   `yaml:"coverage_report,omitempty"`
}

// Project carries the general identity of a gofi project: its name and the
// workspace folder. Language and source layout moved to the `backend:` block;
// front-end surfaces live in the top-level `frontend:` / `mobile:` blocks.
//
//   - Root is the workspace folder (where .gofi.yaml, .claude/ and the
//     language workspace file live). Absolute after `gofi init`.
type Project struct {
	Name string `yaml:"name"`
	Root string `yaml:"root"`
}

// AI captures the AI host and model used by the project.
//
// Models is the list of model IDs the gofi-ai extension's /model picker
// offers (the active picks). Any ID in AllModels() that isn't in Models is
// still written to the file as a `# - id` comment — the "cardápio" — so the
// user can discover options and opt in by uncommenting.
type AI struct {
	Host   string   `yaml:"host"`
	Model  string   `yaml:"model"`
	Models []string `yaml:"models,omitempty"`
	// Tiers overrides the model that serves each capability tier (light,
	// standard, deep) on this project's host. Absent keys use the host's
	// default; a host with no defaults uses the session's model.
	Tiers map[string]string `yaml:"tiers,omitempty"`
	// Roles overrides the model of one role of the loop, by its name — to try
	// an audit on a cheaper model without moving the tier the others share.
	// A role raised for not progressing goes back to its tier's model.
	Roles map[string]string `yaml:"roles,omitempty"`
	// Guard is what happens when an agent searches the tree — Grep, Glob, a
	// whole-file Read — before asking the index: warn tells it to ask first,
	// enforce refuses Grep, Glob and a shell grep always — find with text or
	// regex is the search — and a whole-file read before a query; off leaves
	// it alone. Empty means enforce.
	Guard string `yaml:"guard,omitempty"`
}

// Guard modes.
const (
	GuardWarn    = "warn"
	GuardEnforce = "enforce"
	GuardOff     = "off"
)

// GuardModes lists the accepted values of ai.guard.
var GuardModes = []string{GuardWarn, GuardEnforce, GuardOff}

// GuardMode is the effective ai.guard: warn unless the project chose otherwise.
func (a AI) GuardMode() string {
	if a.Guard == "" {
		return GuardEnforce
	}
	return a.Guard
}

// MarshalYAML renders the AI block with the picker "menu" comment: active
// models are written as normal sequence items, and every known model
// (AllModels()) that isn't active is glued after the last active item as a
// commented line — go-yaml prefixes each newline of a FootComment with `# `.
//
// This means: adding a Model* to AllModels() automatically shows up as a
// commented entry the next time any project's config is (re)saved. No
// per-project edit needed to advertise new models.
func (a AI) MarshalYAML() (interface{}, error) {
	node := &yaml.Node{Kind: yaml.MappingNode}
	add := func(key, val string) {
		node.Content = append(node.Content,
			&yaml.Node{Kind: yaml.ScalarNode, Value: key},
			&yaml.Node{Kind: yaml.ScalarNode, Value: val},
		)
	}
	add("host", a.Host)
	add("model", a.Model)
	if len(a.Tiers) > 0 {
		tiers := &yaml.Node{Kind: yaml.MappingNode}
		for _, t := range []string{"light", "standard", "deep"} {
			if m := a.Tiers[t]; m != "" {
				tiers.Content = append(tiers.Content,
					&yaml.Node{Kind: yaml.ScalarNode, Value: t},
					&yaml.Node{Kind: yaml.ScalarNode, Value: m})
			}
		}
		node.Content = append(node.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: "tiers"}, tiers)
	}
	if len(a.Roles) > 0 {
		roles := &yaml.Node{Kind: yaml.MappingNode}
		names := slices.Sorted(maps.Keys(a.Roles))
		for _, r := range names {
			roles.Content = append(roles.Content,
				&yaml.Node{Kind: yaml.ScalarNode, Value: r},
				&yaml.Node{Kind: yaml.ScalarNode, Value: a.Roles[r]})
		}
		node.Content = append(node.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: "roles"}, roles)
	}
	add("guard", a.GuardMode())
	node.Content[len(node.Content)-1].LineComment = strings.Join(GuardModes, " | ") + " — gofi guard <mode>"

	if len(a.Models) == 0 && len(AllModels()) == 0 {
		return node, nil
	}

	active := make(map[string]bool, len(a.Models))
	seq := &yaml.Node{Kind: yaml.SequenceNode, Style: yaml.LiteralStyle}
	seq.Style = 0 // block style (default) — one item per line
	for _, m := range a.Models {
		active[m] = true
		seq.Content = append(seq.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: m})
	}

	// Known-but-inactive models become commented items glued after the last
	// active one. If nothing is active (shouldn't happen — init seeds
	// a.Model), fall back to a HeadComment on the (empty) sequence so the
	// menu is still visible.
	var inactive []string
	for _, m := range AllModels() {
		if !active[m] {
			inactive = append(inactive, "- "+m)
		}
	}
	if len(inactive) > 0 {
		commented := strings.Join(inactive, "\n")
		if len(seq.Content) > 0 {
			seq.Content[len(seq.Content)-1].FootComment = commented
		} else {
			seq.HeadComment = commented
		}
	}

	key := &yaml.Node{Kind: yaml.ScalarNode, Value: "models"}
	key.HeadComment = "Modelos exibidos pelo /model no gofi-ai. Descomente para adicionar ao picker."
	node.Content = append(node.Content, key, seq)
	return node, nil
}

type Sources struct {
	Agents string `yaml:"agents"`
	// Institutional is the optional business-knowledge repo, maintained by the
	// org/company independent of any product. When set, `gofi update
	// institutional` mirrors its <project.name>/ subfolder into
	// .claude/institutional/<project.name>/ (full replace). When empty,
	// institutional/ is seeded locally at init and managed by hand in the
	// project's own git — there is no upstream to pull from.
	Institutional string `yaml:"institutional,omitempty"`
	// SDK is an optional per-language override for the SDK content. When a
	// language is present in this map, gofi fetches that repo separately
	// and uses its root for boilerplates/, sdk-docs/, knowledge/ — instead
	// of `gofi-agents/sdk/<lang>/`. Useful when the org has a fork or a
	// pinned branch of the language SDK.
	SDK map[string]string `yaml:"sdk,omitempty"`
	// UI is an optional per-design-system override for the UI library source.
	// Keys are DS package names (gofi-ui, gofi-ui-native); values are
	// github.com/<org>/<repo>@<ref>. Empty means the DS ships in the gofi
	// monorepo alongside the skills.
	UI map[string]string `yaml:"ui,omitempty"`
}

// Graph configures the code graph kept under .gofi/index/code/. The whole block is
// optional, and its absence means every default: the graph is what the agents
// read before they open a file, so a project has one unless it says otherwise.
type Graph struct {
	// Enabled turns the graph off. nil (yaml absence) defaults to true.
	Enabled *bool `yaml:"enabled,omitempty"`
	// Hooks keeps the graph in step with the code through git hooks. nil
	// (yaml absence) defaults to true.
	Hooks *bool `yaml:"hooks,omitempty"`
	// Deep resolves calls with the type-checker instead of the syntax tree:
	// exact, at the cost of the project having to compile. Written even when
	// false: it is the setting that decides whether the agents may read an
	// absent edge as an absent call, and a key nobody sees is a key nobody
	// weighs.
	Deep bool `yaml:"deep"`
	// Exclude are directory glob patterns left out of the scan.
	Exclude []string `yaml:"exclude,omitempty"`
	// Rules are the project's rules for its code's architecture, besides
	// the language pack's: "deny: handler -> repository" (0002, D11).
	Rules []string `yaml:"rules,omitempty"`
}

// MarshalYAML writes the block with the one comment a reader needs. Everything
// else here is self-describing; `deep` is not, and it is the setting that
// decides how much a laudo may conclude from the graph.
func (g Graph) MarshalYAML() (interface{}, error) {
	node := &yaml.Node{Kind: yaml.MappingNode}
	// The comment goes on the key, not on the value: go-yaml renders a value's
	// head comment below the line it belongs to.
	add := func(key, comment string, val *yaml.Node) {
		k := &yaml.Node{Kind: yaml.ScalarNode, Value: key, HeadComment: comment}
		node.Content = append(node.Content, k, val)
	}
	boolean := func(b bool) *yaml.Node {
		return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!bool", Value: strconv.FormatBool(b)}
	}

	if g.Enabled != nil {
		add("enabled", "false desliga o grafo e, com ele, os hooks que o mantêm em dia.", boolean(*g.Enabled))
	}
	if g.Hooks != nil {
		add("hooks", "", boolean(*g.Hooks))
	}
	add("deep", "fast (false) lê só a sintaxe: rápido, roda em código que não compila, e\n"+
		"não inventa aresta quando a chamada é ambígua — ela é contada, não ligada.\n"+
		"deep (true) resolve pelo type-checker: chamada exata e implementação de\n"+
		"interface visíveis, ao custo de o projeto precisar compilar.\n"+
		"Só em deep a ausência de aresta prova ausência de uso.\n"+
		"Vale para `gofi update` e `gofi index code`. Os hooks de git reconstroem\n"+
		"sempre em fast (--fast): o commit não espera o type-checker. Deep também\n"+
		"só muda a varredura Go — superfície de UI é sintática de todo jeito.\n"+
		"Com false, quem pede o deep é o agent, quando precisa provar ausência.",
		boolean(g.Deep))

	if len(g.Exclude) > 0 {
		seq := &yaml.Node{Kind: yaml.SequenceNode}
		for _, e := range g.Exclude {
			seq.Content = append(seq.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: e})
		}
		add("exclude", "pastas fora da varredura, além das ignoradas por padrão.", seq)
	}
	if len(g.Rules) > 0 {
		seq := &yaml.Node{Kind: yaml.SequenceNode}
		for _, r := range g.Rules {
			seq.Content = append(seq.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: r})
		}
		add("rules", "regras de arquitetura do projeto, além das do pack da linguagem — cada\n"+
			"execução checa as arestas que a mudança criou: deny: handler -> repository,\n"+
			"deny: import \"net/http\" from service, deny: new-cycle,\n"+
			"deny: new-cross-context-edge (um contexto só alcança outro que a mudança declara).", seq)
	}
	return node, nil
}

// On reports whether the project keeps a graph.
func (g *Graph) On() bool { return g == nil || g.Enabled == nil || *g.Enabled }

// HooksOn reports whether gofi maintains the git hooks that rebuild the graph.
// Turning the graph off turns the hooks off with it: a hook rebuilding
// something the project does not want is worse than no hook.
func (g *Graph) HooksOn() bool {
	return g.On() && (g == nil || g.Hooks == nil || *g.Hooks)
}

// UseDeep reports whether builds use the type-checker.
func (g *Graph) UseDeep() bool { return g != nil && g.Deep }

// ProjectRules returns the project's architecture rules.
func (g *Graph) ProjectRules() []string {
	if g == nil {
		return nil
	}
	return g.Rules
}

// Excludes returns the scan exclusions.
func (g *Graph) Excludes() []string {
	if g == nil {
		return nil
	}
	return g.Exclude
}

type TestSection struct {
	Default string              `yaml:"default"`
	Hooks   TestHooks           `yaml:"hooks"`
	Tasks   map[string]TestTask `yaml:"tasks"`
}

type TestHooks struct {
	Pre  []string `yaml:"pre"`
	Post []string `yaml:"post"`
}

type TestTask struct {
	Desc  string   `yaml:"desc"`
	Run   string   `yaml:"run"`
	Needs []string `yaml:"needs,omitempty"`
}

// EnvRoot names a project root that wins over the one a .gofi.yaml in that
// same folder records. gofi run sets it for the agents of a run in a
// worktree: the worktree's .gofi.yaml is a copy, and by the declared-root
// rule a copy describes the project it names — the one it was copied from.
const EnvRoot = "GOFI_ROOT"

// Load reads a .gofi.yaml, brings an older one to the current schema and
// validates it.
func Load(path string) (*GofiConfig, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	// Shapes the old material told projects to write are folded into the
	// current ones before anything reads the document, because a file the
	// parser rejects takes down every gofi command — including the update that
	// exists to repair it.
	data, _, err = normalizeLegacy(data)
	if err != nil {
		return nil, fmt.Errorf("normalize %s: %w", path, err)
	}
	var cfg GofiConfig
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	if err := migrate(&cfg, data); err != nil {
		return nil, fmt.Errorf("migrate %s: %w", path, err)
	}
	// Blocks that came after the first releases are required by Validate, so a
	// project created before them would fail to load — including under the very
	// `gofi update` that rewrites the file. Seeding first makes validation judge
	// the effective config instead of the age of the file.
	Backfill(&cfg)
	// A run in a worktree reads a .gofi.yaml that still names the project it
	// was copied from; the supervisor says, for the processes it starts, that
	// this copy is the project.
	if root := os.Getenv(EnvRoot); root != "" {
		if dir, err := filepath.Abs(filepath.Dir(path)); err == nil && dir == filepath.Clean(root) {
			cfg.Project.Root = dir
		}
	}
	if err := cfg.Validate(); err != nil {
		return nil, fmt.Errorf("validate %s: %w", path, err)
	}
	return &cfg, nil
}

// legacyConfig probes the pre-v2 schema (version 1): backend identity lived in
// project.language/project.path and front-end surfaces lived under `ui:`. We
// unmarshal the raw bytes into it to lift those values into the current grouped
// shape (backend:, frontend:, mobile:).
type legacyConfig struct {
	Project struct {
		Language string `yaml:"language"`
		Path     string `yaml:"path"`
		Root     string `yaml:"root"`
	} `yaml:"project"`
	UI *legacyUI `yaml:"ui"`
}

// legacyUI covers both v1 spellings of the front-end block: the single-surface
// form, whose fields sit directly under `ui:` (inlined UISurface), and the
// two-surface form nesting them under `ui.web` / `ui.mobile`.
type legacyUI struct {
	UISurface `yaml:",inline"`
	Web       *UISurface `yaml:"web"`
	Mobile    *UISurface `yaml:"mobile"`
}

// migrate upgrades an on-disk config to the current schema in-memory.
//
// v1 → v2: project.language/path → backend{language,path}; ui.web → frontend;
// ui.mobile → mobile. Also folds the even older pre-root layout (absolute
// workspace stored in project.path, no project.root) into root + "src".
func migrate(cfg *GofiConfig, data []byte) error {
	if cfg.Backend != nil && cfg.Backend.Path == "" {
		cfg.Backend.Path = DefaultSourceRoot
	}

	var lg legacyConfig
	if err := yaml.Unmarshal(data, &lg); err != nil {
		return err
	}

	if cfg.Version < CurrentVersion {
		sourcePath := lg.Project.Path
		// Pre-root layout: absolute workspace in project.path, no project.root.
		if cfg.Project.Root == "" && filepath.IsAbs(sourcePath) {
			cfg.Project.Root = sourcePath
			sourcePath = ""
		}
		if lg.Project.Language != "" {
			if sourcePath == "" {
				sourcePath = DefaultSourceRoot
			}
			cfg.Backend = &Backend{Language: lg.Project.Language, Path: sourcePath}
		}
	}

	// `ui:` is folded whatever version the file declares. The current schema has
	// no such key, so a config that says v2 and still carries one would lose
	// every surface in it the next time the file is written.
	if lg.UI != nil {
		switch {
		case lg.UI.Web != nil || lg.UI.Mobile != nil:
			if lg.UI.Web != nil && cfg.Frontend == nil {
				cfg.Frontend = lg.UI.Web
			}
			if lg.UI.Mobile != nil && cfg.Mobile == nil {
				cfg.Mobile = lg.UI.Mobile
			}
		case lg.UI.Framework != "":
			// Single-surface form: the framework decides which block it
			// becomes, so a lone react-native app lands in mobile:, not
			// frontend:.
			surface := lg.UI.UISurface
			if isMobileFramework(surface.Framework) && cfg.Mobile == nil {
				cfg.Mobile = &surface
			} else if cfg.Frontend == nil {
				cfg.Frontend = &surface
			}
		}
		// Anything else under `ui:` is a surface the project declared and the
		// two named blocks cannot hold. It keeps its name under surfaces:.
		for name, surface := range extraSurfaces(data) {
			if cfg.Surfaces == nil {
				cfg.Surfaces = map[string]*UISurface{}
			}
			if _, taken := cfg.Surfaces[name]; !taken {
				cfg.Surfaces[name] = surface
			}
		}
	}

	cfg.Version = CurrentVersion
	return nil
}

// isMobileFramework reports whether a framework name denotes a mobile surface.
// Used only when migrating a v1 single-surface `ui:` block, which does not say
// which of frontend:/mobile: it should become.
func isMobileFramework(framework string) bool {
	switch framework {
	case FrameworkReactNative, "expo":
		return true
	}
	return false
}

func Save(path string, cfg *GofiConfig) error {
	if err := cfg.Validate(); err != nil {
		return fmt.Errorf("validate: %w", err)
	}
	data, err := yaml.Marshal(cfg)
	if err != nil {
		return fmt.Errorf("marshal: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("mkdir: %w", err)
	}
	backup(path)
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return fmt.Errorf("write tmp: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return fmt.Errorf("rename: %w", err)
	}
	return nil
}

// BackupDir holds the previous versions of .gofi.yaml, relative to the project
// root. It sits under .gofi/ because projects already ignore that tree, so a
// rewrite never turns up as an untracked file in the user's git status.
const BackupDir = ".gofi/backup"

// keptBackups is how many previous versions survive: enough to walk back from a
// rewrite the user did not want, few enough that the folder stays readable.
const keptBackups = 5

// backup copies the config as it stands before Save overwrites it. Best effort
// and on every write, not only the migrations — a project that cannot be backed
// up is still a project that has to be able to save.
func backup(path string) {
	data, err := os.ReadFile(path)
	if err != nil {
		// Nothing on disk yet: this is `gofi init`, not a rewrite.
		return
	}
	dir := filepath.Join(filepath.Dir(path), BackupDir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return
	}
	// Milliseconds, so two rewrites in the same second do not land on the same
	// name. The format still sorts oldest-first as plain text, which is what
	// the pruning below relies on.
	stamp := time.Now().UTC().Format("20060102-150405.000")
	if os.WriteFile(filepath.Join(dir, FileName+"."+stamp), data, 0o644) != nil {
		return
	}
	// The stamp sorts lexicographically, so the oldest come first.
	old, err := filepath.Glob(filepath.Join(dir, FileName+".*"))
	if err != nil || len(old) <= keptBackups {
		return
	}
	sort.Strings(old)
	for _, f := range old[:len(old)-keptBackups] {
		os.Remove(f)
	}
}
