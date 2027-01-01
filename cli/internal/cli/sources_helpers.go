package cli

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/joaoprofile/gofi/cli/internal/config"
	"github.com/joaoprofile/gofi/cli/internal/layout"
	"github.com/joaoprofile/gofi/cli/internal/scaffold"
	"github.com/joaoprofile/gofi/cli/internal/sdkdoc"
	"github.com/joaoprofile/gofi/cli/internal/sources"
)

// fetchSource resolves and downloads a generic github.com/<org>/<repo>@<ref>
// to the project-local cache (<projectRoot>/.gofi/cache by default, or
// $GOFI_CACHE_DIR when the env var is set). Returns the extracted directory
// and the resolved Ref.
//
// $GOFI_AGENTS_LOCAL_DIR short-circuits the fetch and uses a local directory
// directly — used in tests to avoid hitting GitHub.
func fetchSource(projectRoot, ref string) (string, sources.Ref, error) {
	if local := os.Getenv("GOFI_AGENTS_LOCAL_DIR"); local != "" {
		return local, sources.Ref{Ref: "local"}, nil
	}
	r, err := sources.Parse(ref)
	if err != nil {
		return "", sources.Ref{}, err
	}
	cache, err := sources.ProjectCache(projectRoot)
	if err != nil {
		return "", sources.Ref{}, err
	}
	client, err := sources.NewClient(cache)
	if err != nil {
		return "", sources.Ref{}, err
	}
	resolved, err := client.Resolve(r)
	if err != nil {
		return "", sources.Ref{}, err
	}
	if r.Owner+"/"+r.Repo == strings.TrimPrefix(config.AgentsRepo, "github.com/") {
		if err := checkSourceSkew(resolved.Ref); err != nil {
			return "", sources.Ref{}, err
		}
	}
	dir, err := client.FetchTarball(resolved)
	if err != nil {
		return "", sources.Ref{}, err
	}
	return dir, resolved, nil
}

// latestSDKGoRef is the pin of the newest Go SDK release on GitHub, so a new
// project gets it from whatever CLI the user has. On failure the ref is empty
// and the caller falls back to config.DefaultSDKGoRef. The wizard waits for
// the answer, hence the short timeout.
func latestSDKGoRef() (string, error) {
	r, err := sources.Parse(config.DefaultSDKGoRef)
	if err != nil {
		return "", err
	}
	client, err := sources.NewClient(&sources.Cache{})
	if err != nil {
		return "", err
	}
	client.HTTP.Timeout = 5 * time.Second
	version, err := client.LatestRelease(r, config.SDKGoTagPrefix)
	if err != nil {
		return "", err
	}
	return config.SDKGoRefFor(version), nil
}

// fetchSDKToProject ensures <projectRoot>/.gofi/gofi-sdk-<language>/ holds the
// extracted contents of sdkRef at the resolved SHA, returning that path. The
// directory is the live checkout consumed by the toolchain (referenced from
// go.work, importable from the project's Go module) — distinct from the
// .gofi/cache used internally for gofi-agents.
//
// Returns ("", Ref{}, nil) when sdkRef is empty or when test fixtures are
// active without an SDK-specific override (so .gofi/gofi-sdk-<lang>/ doesn't
// get polluted by unrelated agents fixture content).
//
// $GOFI_SDK_LOCAL_DIR short-circuits the fetch and mirrors a local directory
// into the destination — used in tests that exercise the SDK override path
// without hitting GitHub. When unset and $GOFI_AGENTS_LOCAL_DIR is set
// (agents-only fixture), the SDK fetch is skipped entirely.
func fetchSDKToProject(projectRoot, language, sdkRef string) (string, sources.Ref, error) {
	if sdkRef == "" || language == "" {
		return "", sources.Ref{}, nil
	}
	dest := filepath.Join(projectRoot, ".gofi", "gofi-sdk-"+language)

	if local := os.Getenv("GOFI_SDK_LOCAL_DIR"); local != "" {
		if err := mirrorDir(local, dest); err != nil {
			return "", sources.Ref{}, fmt.Errorf("mirror SDK fixture: %w", err)
		}
		return dest, sources.Ref{Ref: "local"}, nil
	}
	if os.Getenv("GOFI_AGENTS_LOCAL_DIR") != "" {
		return "", sources.Ref{}, nil
	}

	r, err := sources.Parse(sdkRef)
	if err != nil {
		return "", sources.Ref{}, err
	}
	cache, err := sources.ProjectCache(projectRoot)
	if err != nil {
		return "", sources.Ref{}, err
	}
	client, err := sources.NewClient(cache)
	if err != nil {
		return "", sources.Ref{}, err
	}
	resolved, err := client.Resolve(r)
	if err != nil {
		return "", sources.Ref{}, err
	}
	if storedSHA := readInstalledSDKSha(projectRoot, language); storedSHA == resolved.Ref {
		if info, statErr := os.Stat(dest); statErr == nil && info.IsDir() {
			return dest, resolved, nil
		}
	}
	if err := client.FetchTarballTo(resolved, dest); err != nil {
		return "", sources.Ref{}, err
	}
	return dest, resolved, nil
}

// installFromSource downloads the gofi-agents repo and installs its content
// (agents, templates, memory) into <projectRoot>/.claude/. When sdkRef is
// configured, the SDK is also extracted to <projectRoot>/.gofi/gofi-sdk-<lang>/
// (live checkout for the toolchain) and its docs feed .claude/sdk/<lang>/.
// When the override doesn't expose a docs layout (boilerplates/, sdk-docs/,
// knowledge/), docs fall back to gofi-agents/sdk/<lang>/ — the .gofi checkout
// stays in place either way so go.work / Go imports keep working.
//
// There is no embedded fallback — a network or repo error propagates.
//
// Returns the resolved SHA of the agents repo on success.
func installFromSource(projectRoot, language string, uiSurfaces []string, agentsRef, sdkRef string, data scaffold.TemplateData, mode scaffold.InstallMode) (string, error) {
	dir, resolved, err := fetchSource(projectRoot, agentsRef)
	if err != nil {
		return "", fmt.Errorf("fetch %s: %w", agentsRef, err)
	}
	fsys := os.DirFS(dir)
	if !dirExists(fsys, "ai/skills") {
		return "", errors.New("repo does not contain ai/skills/ — verify the URL is a gofi monorepo")
	}

	if _, err := scaffold.InstallAgentsContent(fsys, ".", projectRoot, data, mode); err != nil {
		return "", fmt.Errorf("install agents content: %w", err)
	}
	installDSLayer(fsys, projectRoot, uiSurfaces, mode)
	if err := installSDKLayer(fsys, projectRoot, language, sdkRef, mode); err != nil {
		return "", err
	}
	return resolved.Ref, nil
}

// installSDKLayer fills .claude/sdk/<language>/ with the language SDK docs,
// taken from the configured override when it exposes them and from the monorepo
// otherwise. The override's checkout under .gofi/gofi-sdk-<language>/ is
// refreshed along the way, since the docs and the code the toolchain compiles
// against have to describe the same SDK.
//
// agentsFS is the fetched gofi monorepo. Shared by `gofi init` and
// `gofi update sdk`, which is why neither can install a different SDK than the
// other. The front-end surfaces are a separate target — see installDSLayer.
func installSDKLayer(agentsFS fs.FS, projectRoot, language, sdkRef string, mode scaffold.InstallMode) error {
	if language == "" {
		return nil
	}
	docsInstalled := false
	if sdkRef != "" {
		ok, err := tryInstallSDKOverride(projectRoot, language, sdkRef, mode)
		if err != nil {
			return err
		}
		docsInstalled = ok
	}
	if !docsInstalled {
		if _, err := scaffold.InstallSDKContent(agentsFS, "ai/sdk/"+language, projectRoot, language, mode); err != nil {
			if errors.Is(err, scaffold.ErrNoSDKLayout) {
				fmt.Fprintf(os.Stderr, "warning: gofi/ai/sdk/%s/ has no SDK layout (boilerplates/, api/, knowledge/); skipping docs install\n", language)
				return nil
			}
			return fmt.Errorf("install sdk content: %w", err)
		}
	}
	return generateSDKReference(projectRoot, language, sdkRef)
}

// generateSDKReference writes the API reference and the examples index from
// the SDK checkout the project pinned — the code's own doc comments and
// signatures, so the reference always describes the SDK the build compiles
// against. Without a checkout the reference that came with the gofi release
// stands. Only Go has a generator; other languages keep their docs as shipped.
func generateSDKReference(projectRoot, language, sdkRef string) error {
	if language != config.LanguageGo {
		return nil
	}
	checkoutRel := ".gofi/gofi-sdk-" + language
	checkout := filepath.Join(projectRoot, checkoutRel)
	if fi, err := os.Stat(checkout); err != nil || !fi.IsDir() {
		return nil
	}
	out := layout.SDK().Abs(projectRoot, language, "api")
	// A branch moves; the commit the checkout resolved to is what the
	// reference actually describes.
	version := sdkVersion(sdkRef)
	if sha := readInstalledSDKSha(projectRoot, language); len(sha) >= 7 {
		version += " (" + sha[:7] + ")"
	}
	if _, err := sdkdoc.Generate(checkout, out, version); err != nil {
		return fmt.Errorf("generate the SDK reference: %w", err)
	}
	if _, err := sdkdoc.WriteExamples(checkout, out, checkoutRel, version); err != nil {
		return fmt.Errorf("index the SDK examples: %w", err)
	}
	return scaffold.RecordGenerated(projectRoot, layout.SDK().Path(language, "api"))
}

// sdkVersion is the part of a source ref after the @: the tag or branch the
// reference describes.
func sdkVersion(ref string) string {
	if _, v, ok := strings.Cut(ref, "@"); ok {
		return v
	}
	return ref
}

// installDSLayer fills .claude/sdk/<surface>/ with each front-end surface's
// design-system docs (tokens, components, patterns, rules) from the monorepo.
// A surface that fails is warned about rather than fatal: one broken surface
// must not cost the others their docs.
func installDSLayer(agentsFS fs.FS, projectRoot string, uiSurfaces []string, mode scaffold.InstallMode) {
	for _, surface := range uiSurfaces {
		if _, err := scaffold.InstallUIContent(agentsFS, "ai/sdk/"+surface, projectRoot, surface, mode); err != nil {
			fmt.Fprintf(os.Stderr, "warning: could not install %s design-system docs: %v\n", surface, err)
		}
	}
}

// installSDKFromSource is `gofi update sdk`: it fetches the monorepo only to
// reach the SDK layer, leaving skills, the design system and everything else
// the project owns alone.
func installSDKFromSource(projectRoot, language, agentsRef, sdkRef string, mode scaffold.InstallMode) error {
	dir, _, err := fetchSource(projectRoot, agentsRef)
	if err != nil {
		return fmt.Errorf("fetch %s: %w", agentsRef, err)
	}
	return installSDKLayer(os.DirFS(dir), projectRoot, language, sdkRef, mode)
}

// installDSFromSource is `gofi update ds`.
func installDSFromSource(projectRoot string, uiSurfaces []string, agentsRef string, mode scaffold.InstallMode) error {
	dir, _, err := fetchSource(projectRoot, agentsRef)
	if err != nil {
		return fmt.Errorf("fetch %s: %w", agentsRef, err)
	}
	installDSLayer(os.DirFS(dir), projectRoot, uiSurfaces, mode)
	return nil
}

// installSkillsFromSource downloads the gofi-agents repo and installs only its
// skills into <projectRoot>/.claude/skills/. It is what `gofi update` runs: the
// rest of .claude/ is seeded once by `gofi init` and configured by hand from
// then on, so an update never reaches for the SDK checkout or the design-system
// docs either.
//
// Returns the resolved SHA of the agents repo on success.
func installSkillsFromSource(projectRoot, agentsRef string, mode scaffold.InstallMode) (string, error) {
	dir, resolved, err := fetchSource(projectRoot, agentsRef)
	if err != nil {
		return "", fmt.Errorf("fetch %s: %w", agentsRef, err)
	}
	fsys := os.DirFS(dir)
	if !dirExists(fsys, "ai/skills") {
		return "", errors.New("repo does not contain ai/skills/ — verify the URL is a gofi monorepo")
	}
	if _, err := scaffold.InstallSkillsContent(fsys, ".", projectRoot, mode); err != nil {
		return "", fmt.Errorf("install skills: %w", err)
	}
	return resolved.Ref, nil
}

// tryInstallSDKOverride extracts sdkRef into .gofi/gofi-sdk-<language>/ and,
// when that checkout exposes a docs layout, copies the curated subset into
// .claude/sdk/<language>/. Returns (true, nil) when docs were installed from
// the override, (false, nil) when the caller should fall back to the bundled
// gofi-agents docs (override unreachable or missing the docs layout), and
// (false, err) on a hard failure that should abort the pipeline. The .gofi/
// checkout itself is preserved on the docs-missing fallback so the toolchain
// can still consume the override as a Go module.
func tryInstallSDKOverride(projectRoot, language, sdkRef string, mode scaffold.InstallMode) (bool, error) {
	sdkDir, resolved, err := fetchSDKToProject(projectRoot, language, sdkRef)
	if err != nil {
		fmt.Fprintf(os.Stderr, "warning: SDK override fetch failed (%v); falling back to gofi-agents/sdk/%s/\n", err, language)
		return false, nil
	}
	if sdkDir == "" {
		return false, nil
	}
	sdkFS := os.DirFS(sdkDir)
	if _, err := scaffold.InstallSDKContent(sdkFS, ".", projectRoot, language, mode); err != nil {
		if errors.Is(err, scaffold.ErrNoSDKLayout) {
			fmt.Fprintf(os.Stderr, "warning: SDK override %s does not contain a gofi SDK layout (boilerplates/, sdk-docs/, knowledge/); falling back to gofi-agents/sdk/%s/\n", sdkRef, language)
			recordSDKSha(projectRoot, language, resolved)
			return false, nil
		}
		return false, fmt.Errorf("install sdk content (override): %w", err)
	}
	recordSDKSha(projectRoot, language, resolved)
	return true, nil
}

// recordSDKSha persists the resolved SHA into installed.yaml so subsequent
// invocations can skip re-extracting the same ref. The "local" sentinel from
// fixture-driven runs is intentionally not recorded.
func recordSDKSha(projectRoot, language string, resolved sources.Ref) {
	if resolved.Ref == "" || resolved.Ref == "local" {
		return
	}
	if err := writeInstalledSDKSha(projectRoot, language, resolved.Ref); err != nil {
		fmt.Fprintf(os.Stderr, "warning: could not record SDK SHA: %v\n", err)
	}
}

// envExampleFile is the .env template shipped inside env/localstack/ in the
// gofi repo. It seeds the project-root .env but is intentionally NOT copied
// into ops/localstack/ (that folder holds only the runtime config files).
const envExampleFile = ".env-example"

// resolveRefSHA resolves ref to its commit SHA without downloading a tarball —
// used by `gofi doctor` to compare the committed institutional snapshot against
// upstream. Honors GOFI_AGENTS_LOCAL_DIR (fixture mode) by returning "local".
func resolveRefSHA(projectRoot, ref string) (string, error) {
	if os.Getenv("GOFI_AGENTS_LOCAL_DIR") != "" {
		return "local", nil
	}
	r, err := sources.Parse(ref)
	if err != nil {
		return "", err
	}
	cache, err := sources.ProjectCache(projectRoot)
	if err != nil {
		return "", err
	}
	client, err := sources.NewClient(cache)
	if err != nil {
		return "", err
	}
	resolved, err := client.Resolve(r)
	if err != nil {
		return "", err
	}
	return resolved.Ref, nil
}

// seedInstitutionalFromRepo does the initial pull of the org's institutional
// base during `gofi init`: it fetches institutionalRef and full-replaces
// .claude/institutional/<projectName>/ with the repo's <projectName>/ folder.
//
// Soft-fail by design: if the repo can't be fetched or has no folder for this
// product yet, the embedded starter seeded by InstallAgentsContent stays in
// place and we only warn — init must not abort over an institutional gap.
func seedInstitutionalFromRepo(projectRoot, projectName, institutionalRef string) error {
	dir, resolved, err := fetchSource(projectRoot, institutionalRef)
	if err != nil {
		fmt.Fprintf(os.Stderr, "warning: could not fetch institutional repo (%v); keeping local starter in .claude/institutional/%s/\n", err, projectName)
		return nil
	}
	data := scaffold.TemplateData{ProjectName: projectName}
	if _, err := scaffold.InstallInstitutionalMirror(os.DirFS(dir), projectName, projectRoot, projectName, data); err != nil {
		if errors.Is(err, scaffold.ErrNoInstitutionalSubdir) {
			fmt.Fprintf(os.Stderr, "warning: institutional repo has no %q/ folder yet; keeping local starter. Run 'gofi update institutional' after adding it.\n", projectName)
			return nil
		}
		return fmt.Errorf("mirror institutional: %w", err)
	}
	if resolved.Ref != "local" {
		if err := writeInstalledInstitutionalSha(projectRoot, resolved.Ref); err != nil {
			fmt.Fprintf(os.Stderr, "warning: could not record institutional SHA: %v\n", err)
		}
	}
	return nil
}

// seedLocalstackEnv copies the gofi repo's env/localstack/ directory into the
// new project. Everything except envExampleFile lands in <projectRoot>/
// ops/localstack/ (docker-compose + observability configs), and the
// .env-example seeds <projectRoot>/.env with the standard variables. The files
// come from the fetched gofi monorepo (cached via fetchSource), never hardcoded
// in the CLI. A missing env/localstack/ is a soft skip with a warning.
func seedLocalstackEnv(projectRoot, agentsRef string) error {
	dir, _, err := fetchSource(projectRoot, agentsRef)
	if err != nil {
		return fmt.Errorf("fetch %s: %w", agentsRef, err)
	}
	srcDir := filepath.Join(dir, "env", "localstack")
	if info, statErr := os.Stat(srcDir); statErr != nil || !info.IsDir() {
		fmt.Fprintf(os.Stderr, "warning: gofi repo has no env/localstack/; skipping ops/localstack + .env seeding\n")
		return nil
	}

	entries, err := os.ReadDir(srcDir)
	if err != nil {
		return err
	}
	destDir := filepath.Join(projectRoot, "ops", "localstack")
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return err
	}
	for _, e := range entries {
		if e.IsDir() || e.Name() == envExampleFile {
			continue
		}
		// Absent-only, like the .env below: init now runs over repositories that
		// already exist, and a compose file the team edited is theirs to keep.
		if err := copyFileIfAbsent(filepath.Join(srcDir, e.Name()), filepath.Join(destDir, e.Name()), 0o644); err != nil {
			return fmt.Errorf("copy ops/localstack/%s: %w", e.Name(), err)
		}
	}

	// Seed the project-root .env from the template, never clobbering an
	// existing one (init can run in place over a dir that already has a .env).
	example := filepath.Join(srcDir, envExampleFile)
	if _, statErr := os.Stat(example); statErr == nil {
		if err := copyFileIfAbsent(example, filepath.Join(projectRoot, ".env"), 0o600); err != nil {
			return fmt.Errorf("seed .env: %w", err)
		}
	}
	return nil
}

// copyFile writes src to dst with the given mode, creating parent dirs.
func copyFile(src, dst string, mode os.FileMode) error {
	data, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	return os.WriteFile(dst, data, mode)
}

// copyFileIfAbsent copies src to dst only when dst does not already exist.
func copyFileIfAbsent(src, dst string, mode os.FileMode) error {
	if _, err := os.Stat(dst); err == nil {
		return nil
	}
	return copyFile(src, dst, mode)
}

func dirExists(fsys fs.FS, p string) bool {
	info, err := fs.Stat(fsys, p)
	return err == nil && info.IsDir()
}

// mirrorDir replaces dst with a deep copy of src. Used for fixture-driven
// tests where an env var points at a local SDK source instead of GitHub —
// keeping the rest of the install flow working against a real on-disk path.
func mirrorDir(src, dst string) error {
	if err := os.RemoveAll(dst); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	return filepath.WalkDir(src, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		in, err := os.Open(p)
		if err != nil {
			return err
		}
		defer in.Close()
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		out, err := os.Create(target)
		if err != nil {
			return err
		}
		if _, err := io.Copy(out, in); err != nil {
			_ = out.Close()
			return err
		}
		return out.Close()
	})
}
