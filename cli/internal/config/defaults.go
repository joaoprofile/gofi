package config

import (
	"regexp"
	"strings"
)

// DefaultTestSection returns the test runner config seeded into a freshly
// created .gofi.yaml. Tasks differ per language; hooks are empty by default.
//
// sourceRoot is the value of Project.Path (the folder that holds the source
// code, e.g. "src", "services", "backend"). For Go, it is woven into the
// `go -C <root> test` invocations so users that pick a non-default folder
// still get working tasks.
func DefaultTestSection(language, sourceRoot string) TestSection {
	if sourceRoot == "" {
		sourceRoot = "src"
	}
	switch language {
	case LanguageGo:
		return TestSection{
			Default: "unit",
			Tasks: map[string]TestTask{
				"unit": {
					Desc: "Unit tests",
					Run:  "go -C " + sourceRoot + " test ./...",
				},
				"cover": {
					Desc: "Coverage in text",
					Run:  "go -C " + sourceRoot + " test -cover ./...",
				},
				"cover-html": {
					Desc: "Coverage as coverage.html",
					Run:  "go -C " + sourceRoot + " test -coverprofile=coverage.out ./... && go -C " + sourceRoot + " tool cover -html=coverage.out -o coverage.html",
				},
				"sonar": {
					Desc:  "SonarQube/SonarCloud analysis (requires SONAR_TOKEN, SONAR_HOST_URL)",
					Needs: []string{"cover"},
					Run:   "gofi sonar start",
				},
			},
		}
	case LanguageRust:
		manifest := sourceRoot + "/Cargo.toml"
		return TestSection{
			Default: "unit",
			Tasks: map[string]TestTask{
				"unit": {
					Desc: "Unit tests",
					Run:  "cargo test --manifest-path " + manifest,
				},
				"cover": {
					Desc: "Coverage via cargo-tarpaulin (cargo install cargo-tarpaulin)",
					Run:  "cargo tarpaulin --manifest-path " + manifest + " --out Stdout",
				},
				"cover-html": {
					Desc: "Coverage as HTML",
					Run:  "cargo tarpaulin --manifest-path " + manifest + " --out Html",
				},
				"sonar": {
					Desc:  "SonarQube/SonarCloud analysis (requires SONAR_TOKEN, SONAR_HOST_URL)",
					Needs: []string{"cover"},
					Run:   "gofi sonar start",
				},
			},
		}
	case LanguageJava:
		// jacoco:report emits HTML, XML and CSV in one pass, so there is no
		// separate cover-html task to write.
		mvn := "mvn -f " + sourceRoot + "/pom.xml"
		return TestSection{
			Default: "unit",
			Tasks: map[string]TestTask{
				"unit":  {Desc: "Unit tests", Run: mvn + " test"},
				"cover": {Desc: "Coverage via JaCoCo (target/site/jacoco/)", Run: mvn + " test jacoco:report"},
				"sonar": {
					Desc:  "SonarQube/SonarCloud analysis (requires SONAR_TOKEN, SONAR_HOST_URL)",
					Needs: []string{"cover"},
					Run:   "gofi sonar start",
				},
			},
		}
	case LanguageCSharp:
		return TestSection{
			Default: "unit",
			Tasks: map[string]TestTask{
				"unit":  {Desc: "Unit tests", Run: "dotnet test " + sourceRoot},
				"cover": {Desc: "Coverage via coverlet", Run: `dotnet test ` + sourceRoot + ` --collect:"XPlat Code Coverage"`},
				"sonar": {
					Desc:  "SonarQube/SonarCloud analysis (requires SONAR_TOKEN, SONAR_HOST_URL)",
					Needs: []string{"cover"},
					Run:   "gofi sonar start",
				},
			},
		}
	case LanguageNodeJS:
		npm := "npm --prefix " + sourceRoot
		return TestSection{
			Default: "unit",
			Tasks: map[string]TestTask{
				"unit": {Desc: "Unit tests", Run: npm + " test"},
				// Jest, as the NestJS starter has it: lcov for Sonar, text so a
				// coverage run that prints nothing does not look hung.
				"cover": {
					Desc: "Coverage as lcov (jest --coverage)",
					Run:  npm + " test -- --coverage --coverageDirectory=../coverage --coverageReporters=lcov --coverageReporters=text",
				},
				"sonar": {
					Desc:  "SonarQube/SonarCloud analysis (requires SONAR_TOKEN, SONAR_HOST_URL)",
					Needs: []string{"cover"},
					Run:   "gofi sonar start",
				},
			},
		}
	case LanguagePython:
		// The FastAPI starter's virtual environment, made by gofi init.
		py := "cd " + sourceRoot + " && .venv/bin/python -m pytest app"
		return TestSection{
			Default: "unit",
			Tasks: map[string]TestTask{
				"unit": {Desc: "Unit tests", Run: py},
				"cover": {
					Desc: "Coverage as coverage.xml (pytest-cov)",
					Run:  py + " --cov=app --cov-report=xml --cov-report=term",
				},
				"sonar": {
					Desc:  "SonarQube/SonarCloud analysis (requires SONAR_TOKEN, SONAR_HOST_URL)",
					Needs: []string{"cover"},
					Run:   "gofi sonar start",
				},
			},
		}
	}
	// No backend language (front-only) or unknown: a valid placeholder so the
	// .gofi.yaml stays schema-valid; the dev wires real test tasks later.
	return TestSection{
		Default: "unit",
		Tasks: map[string]TestTask{
			"unit": {Desc: "Tests", Run: `echo "configure test tasks in .gofi.yaml"`},
		},
	}
}

// DefaultHsec returns the Horusec block seeded into a freshly created
// .gofi.yaml. Enabled by default; users can disable per project later via
// `gofi config`.
func DefaultHsec() HsecConfig {
	return HsecConfig{
		Enabled: true,
		IgnorePaths: []string{
			"**/.env*",
			"**/.gofi/**",
			"**/.claude/**",
			"**/vendor/**",
			"**/node_modules/**",
			"**/dist/**",
			"**/build/**",
			"**/target/**",
			"**/.git/**",
			"**/*.min.js",
			"**/*_test.go",
		},
		SeverityThreshold:    "HIGH",
		ReturnErrorOnFinding: true,
		OutputFormat:         "json",
		TimeoutSeconds:       600,
	}
}

// DefaultSonar returns the Sonar block seeded into a freshly created
// .gofi.yaml. Enabled by default; users can disable per project later via
// `gofi config`.
//
// projectName seeds the project key/name. The backend and every UI surface
// scope sonar.sources to the project's own source folders, and language picks
// the coverage report path so `gofi sonar` ships meaningful coverage on day one.
// The exclusions keep analysis to first-party project code: tests, mocks,
// generated code, the vendored SDK under .gofi/, and build artefacts are all
// dropped so the dashboard reflects only the code the team owns.
func DefaultSonar(projectName string, backend *Backend, surfaces ...*UISurface) SonarConfig {
	var sources []string
	if backend != nil && backend.Path != "" {
		sources = append(sources, backend.Path)
	}
	for _, s := range surfaces {
		if s != nil && s.Path != "" {
			sources = append(sources, s.Path)
		}
	}
	if len(sources) == 0 {
		sources = []string{"."}
	}

	key := projectName
	if key == "" {
		key = "gofi-project"
	}

	cfg := SonarConfig{
		Enabled:     true,
		ProjectKey:  key,
		ProjectName: key,
		Sources:     sources,
		Exclusions: []string{
			// Tests — analysed code only, not the test suite.
			"**/*_test.go",
			"**/*.test.ts",
			"**/*.test.tsx",
			"**/*.test.js",
			"**/*.spec.ts",
			"**/*.spec.tsx",
			"**/*.spec.js",
			"**/testdata/**",
			"**/__tests__/**",
			// Mocks / fakes / stubs.
			"**/mocks/**",
			"**/mock_*.go",
			"**/*_mock.go",
			"**/*.mock.ts",
			// Generated code.
			"**/*.gen.go",
			"**/*.pb.go",
			"**/*_gen.go",
			"**/*.min.js",
			// SDK + tooling checkouts and editor/agent state.
			"**/.gofi/**",
			"**/.claude/**",
			"**/vendor/**",
			"**/node_modules/**",
			// Build artefacts.
			"**/dist/**",
			"**/build/**",
			"**/target/**",
			"**/coverage.out",
			"**/coverage.html",
		},
	}
	if backend != nil {
		cfg.CoverageReport = defaultCoverageReport(backend.Language)
	}
	return cfg
}

// defaultCoverageReport returns the conventional coverage artefact path for a
// language — the file the `cover` test task produces — or "" when gofi has no
// convention for it yet.
func defaultCoverageReport(language string) string {
	switch language {
	case LanguageGo:
		return "coverage.out"
	case LanguageRust:
		return "cobertura.xml"
	case LanguageJava:
		return "target/site/jacoco/jacoco.xml"
	case LanguageCSharp:
		return "coverage.cobertura.xml"
	case LanguageNodeJS:
		return "coverage/lcov.info"
	}
	return ""
}

// AgentsRepo is the gofi monorepo: the CLI and the AI harness content it
// installs (skills, knowledge, sdk docs, templates, memory, under ai/) are
// released together, under the same tag.
const AgentsRepo = "github.com/joaoprofile/gofi"

// DefaultAgentsRef is the source pin of a development build, which has no
// release tag to point at. Released builds pin their own tag; see AgentsRefFor.
const DefaultAgentsRef = AgentsRepo + "@main"

var releaseVersion = regexp.MustCompile(`^v?(\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?)$`)

// AgentsRefFor is the source pin `gofi init` writes for a CLI of that version:
// the content released with it, so a project is reproducible and moves only
// when `gofi update` is asked to. A development build ("dev", a commit) falls
// back to DefaultAgentsRef.
func AgentsRefFor(version string) string {
	m := releaseVersion.FindStringSubmatch(strings.TrimSpace(version))
	if m == nil {
		return DefaultAgentsRef
	}
	return AgentsRepo + "@v" + m[1]
}

// SDKGoRepo is the dedicated Go SDK repo, fetched into .gofi/gofi-sdk-go/ as
// the toolchain checkout (go.work). The web and mobile design systems ship as
// npm packages (gofi-ui / gofi-ui-native), installed by the create step — not
// as git sources.
const SDKGoRepo = "github.com/joaoprofile/gofi-sdk-go"

// SDKGoVersion is the gofi-sdk-go release the bundled Go docs (ai/sdk/go)
// describe. Bump it together with those docs: CI checks them against the
// source of this release.
const SDKGoVersion = "v0.3.0"

// SDKGoTagPrefix is the module whose tag pins a release: the SDK tags each
// module (gofi/vX.Y.Z, netx/vX.Y.Z, ...) and has no root tag.
const SDKGoTagPrefix = "gofi/"

// DefaultSDKGoRef is the Go SDK source of a new project when GitHub cannot
// tell the latest release. `gofi init` asks for that one first: a release of
// the SDK needs no release of the CLI.
const DefaultSDKGoRef = SDKGoRepo + "@" + SDKGoTagPrefix + SDKGoVersion

// SDKGoRefFor is the source pin of an SDK release, "vX.Y.Z".
func SDKGoRefFor(version string) string {
	return SDKGoRepo + "@" + SDKGoTagPrefix + version
}

// DefaultSourceRoot is the historical source folder name. It is the back-compat
// fallback used when migrating older configs and when a config omits a path —
// it must stay "src" so migrated projects keep pointing at their on-disk folder.
const DefaultSourceRoot = "src"

// Default folder names used by `gofi init` when the wizard input is left blank.
// Each surface defaults to a folder named after itself; the user overrides only
// if they want a different layout.
const (
	DefaultBackendPath  = "backend"
	DefaultFrontendPath = "frontend"
	DefaultMobilePath   = "mobile"
)

// DefaultOps returns the platform block seeded into a freshly created
// .gofi.yaml. It ships the first-class gofi-ops stack (OCI + Terraform + OKE +
// GitHub Actions + OCIR) so the agent has a complete `ops:` block to read from
// day one. The wizard does not ask these — the user adjusts them afterwards via
// `gofi config` or by editing .gofi.yaml.
func DefaultOps() *Ops {
	return &Ops{
		Cloud:    CloudOCI,
		IaC:      IaCTerraform,
		Target:   TargetOKE,
		CICD:     CICDGitHubActions,
		Registry: RegistryOCIR,
		Path:     DefaultOpsPath,
	}
}

// DefaultLoopMaxIterations is how many times a new project's runs go back to
// work.
const DefaultLoopMaxIterations = 3

// DefaultLoop returns the loop block a new .gofi.yaml is written with. An
// absent block means only the flow's own limits — a run that does not
// converge then goes on until every rework edge is used, dozens of turns — so
// a new project starts with its iterations bounded. It starts with no budget:
// a run that spends it stops until a person raises a number, which only asks
// them to say yes; loop.budget_usd is there for whoever wants the ceiling.
// It is not backfilled: a project that already runs keeps what it had.
func DefaultLoop() *Loop {
	return &Loop{MaxIterations: DefaultLoopMaxIterations}
}

// DefaultGraph returns the graph block written into a .gofi.yaml. The values are
// what an absent block already meant; what changes is that the project can now
// see them. The scan mode in particular governs what the agents may conclude
// from the graph, and a default nobody reads is a default nobody chose.
func DefaultGraph() *Graph {
	on := true
	return &Graph{Enabled: &on, Hooks: &on, Deep: false}
}
