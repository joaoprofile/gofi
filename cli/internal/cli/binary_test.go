package cli

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/joaoprofile/gofi/cli/internal/layout"
	"github.com/joaoprofile/gofi/cli/internal/loop"
)

// envFakeClaude makes the test binary answer as Claude Code does, so the
// gofi binary can be driven from end to end with no model.
const envFakeClaude = "GOFI_TEST_FAKE_CLAUDE"

var reSpecContext = regexp.MustCompile(`specs/([a-z]+)/changes`)

// fakeClaude speaks Claude Code's stream protocol: the implementer writes
// the requirement, the tester its test, the auditor records a clean verdict through
// the gofi on its PATH, and any other role does nothing.
func fakeClaude(args []string) int {
	if len(args) > 0 && args[0] == "--version" {
		fmt.Println("99.0.0 (Claude Code)")
		return 0
	}
	in := bufio.NewReader(os.Stdin)
	out := json.NewEncoder(os.Stdout)
	for {
		raw, err := in.ReadBytes('\n')
		if err != nil {
			return 0
		}
		var line struct {
			Type    string `json:"type"`
			Message struct {
				Content json.RawMessage `json:"content"`
			} `json:"message"`
		}
		if json.Unmarshal(raw, &line) != nil || line.Type != "user" {
			continue
		}
		var blocks []struct {
			Text string `json:"text"`
		}
		var prompt string
		if json.Unmarshal(line.Message.Content, &prompt) != nil {
			_ = json.Unmarshal(line.Message.Content, &blocks)
			for _, b := range blocks {
				prompt += b.Text
			}
		}
		_ = out.Encode(map[string]any{"type": "system", "subtype": "init", "session_id": "s-1", "model": "fake"})
		result := map[string]any{"type": "result", "subtype": "success", "total_cost_usd": 0.01, "duration_ms": 1,
			"usage": map[string]any{"input_tokens": 10, "output_tokens": 1}}
		if err := fakeTurn(prompt, strings.Join(args, "\n")); err != nil {
			result["is_error"], result["result"] = true, err.Error()
		}
		_ = out.Encode(result)
	}
}

func fakeTurn(prompt, system string) error {
	switch {
	case isRole(prompt, "gofi-eng"), isRole(prompt, "gofi-test"):
		m := reSpecContext.FindStringSubmatch(prompt + system)
		if m == nil {
			return fmt.Errorf("the turn names no change: %s", prompt)
		}
		dir := filepath.Join("src", m[1])
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
		name, body := "x.go", "// X is the requirement.\n//\n// gofi:implements REQ-01\nfunc X() bool { return true }\n"
		if isRole(prompt, "gofi-test") {
			name, body = "x_test.go", "import \"testing\"\n\n// gofi:tests REQ-01.1\nfunc TestX(t *testing.T) {\n\tif !X() {\n\t\tt.Fatal(\"x\")\n\t}\n}\n"
		}
		return os.WriteFile(filepath.Join(dir, name), []byte("package "+m[1]+"\n\n"+body), 0o644)
	case isRole(prompt, "gofi-qa"):
		m := reVerdictCmd.FindStringSubmatch(prompt)
		if m == nil {
			return fmt.Errorf("the turn names no verdict: %s", prompt)
		}
		cmd := exec.Command("gofi", "verdict", "write", m[1], "--run", m[2], "--iter", m[3])
		cmd.Stdin = strings.NewReader(`{"result":"aprovado"}`)
		if out, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("%w: %s", err, out)
		}
	case isRole(prompt, "gofi-spec-review"):
		if m := reReviewFile.FindStringSubmatch(prompt); m != nil {
			writeReviewFile(m[1])
		}
	}
	return nil
}

// The real binary, from end to end: a batch whose runs are processes of
// their own, side by side in their worktrees, and a run in the background,
// with gofi's own stages — graph, trace, integrity — run as the commands
// they are. The tests in process replace exactly these.
func TestTheBinaryDeliversABatchAndARunInTheBackground(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the binary")
	}
	for k, v := range map[string]string{"GIT_AUTHOR_NAME": "t", "GIT_AUTHOR_EMAIL": "t@t", "GIT_COMMITTER_NAME": "t", "GIT_COMMITTER_EMAIL": "t@t"} {
		t.Setenv(k, v)
	}
	bin := buildGofi(t, t.TempDir())
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	root := configuredProject(t)
	t.Chdir(root)
	installRoles(t, root)
	for _, f := range []string{"contract.yaml", "SKILL.md"} {
		writeFile(t, layout.Roles().Abs(root, "gofi-test", f), readFile(t, filepath.Join(shippedSkills, "gofi-test", f)))
	}
	writeFile(t, filepath.Join(root, ".gofi.yaml"), readFile(t, filepath.Join(root, ".gofi.yaml"))+
		"loop:\n  max_iterations: 2\n  sensors:\n    build: \"go build -C src ./...\"\n    test: \"go test -C src ./...\"\n")
	writeFile(t, filepath.Join(root, ".gitignore"), ".gofi/*\n")
	gitIn(t, root, "init", "--quiet", "-b", "main")
	for _, id := range []string{"pedidos", "clientes"} {
		change(t, root, id, "")
		if out, err := execCmd(newChangeCmd, "approve", id); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
	}
	gitIn(t, root, "add", "-A")
	gitIn(t, root, "commit", "--quiet", "-m", "init")

	gofi := func(args ...string) string {
		t.Helper()
		cmd := exec.Command(bin, args...)
		cmd.Dir = root
		cmd.Env = append(os.Environ(), EnvEngine+"="+self, envFakeClaude+"=1", "GOWORK=off", "NO_COLOR=1")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("gofi %s: %v\n%s\n%s", strings.Join(args, " "), err, out, runLogs(root))
		}
		return string(out)
	}
	delivered := func(id string) {
		t.Helper()
		for _, rel := range []string{"src/" + id + "/x.go", "src/" + id + "/x_test.go"} {
			if got := gitIn(t, root, "ls-files", rel); got != rel {
				t.Errorf("%s was not integrated\n%s", rel, runLogs(root))
			}
		}
		if _, err := os.Stat(filepath.Join(root, "specs", id, "changes", id)); !os.IsNotExist(err) {
			t.Errorf("the change %s is still open", id)
		}
	}

	out := gofi("run", "--all", "--parallel", "2")
	for _, id := range []string{"pedidos", "clientes"} {
		if !strings.Contains(out, "| "+id+" | accepted |") {
			t.Errorf("the summary lacks %s accepted:\n%s\n%s", id, out, runLogs(root))
		}
		delivered(id)
	}

	change(t, root, "faturas", "")
	if out, err := execCmd(newChangeCmd, "approve", "faturas"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	gofi("run", "faturas", "--detach")
	var last *loop.State
	for deadline := time.Now().Add(time.Minute); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		runs, _ := loop.List(root)
		last = nil
		for _, r := range runs {
			if r.State != nil && r.State.Change == "faturas" {
				last = r.State
			}
		}
		if last != nil && last.Landing != "" {
			break
		}
	}
	if last == nil || last.Outcome != "accepted" || last.Landing != loop.LandingDone {
		t.Fatalf("the run in the background: %+v\n%s", last, runLogs(root))
	}
	delivered("faturas")
}

// runLogs is what the runs of a project did: their events and, in the
// background, what they printed.
func runLogs(root string) string {
	var b strings.Builder
	for _, name := range []string{"events.ndjson", "*.log"} {
		logs, _ := filepath.Glob(filepath.Join(root, ".gofi", "runs", "*", name))
		for _, p := range logs {
			raw, _ := os.ReadFile(p)
			fmt.Fprintf(&b, "== %s\n%s\n", p, raw)
		}
	}
	return b.String()
}
