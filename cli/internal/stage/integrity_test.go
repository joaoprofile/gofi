package stage

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/joaoprofile/gofi/cli/internal/pack"
	"github.com/joaoprofile/gofi/cli/internal/surface"
)

// A run cannot win by cheating (0002, D12): what it changed of its contract,
// a test it removed and a skip it added are refused; the open change it
// carries out, there uncommitted from the start, and the memory gofi writes
// are not.
func TestIntegrityRefusesWhatTheRunMayNotChange(t *testing.T) {
	for k, v := range map[string]string{"GIT_AUTHOR_NAME": "t", "GIT_AUTHOR_EMAIL": "t@t", "GIT_COMMITTER_NAME": "t", "GIT_COMMITTER_EMAIL": "t@t"} {
		t.Setenv(k, v)
	}
	root := t.TempDir()
	write := func(rel, body string) { writeFile(t, filepath.Join(root, rel), body) }
	write("specs/pedidos/spec.md", "# Pedidos\n")
	write("backend/pedidos/total.go", "package pedidos\n")
	write("backend/pedidos/total_test.go", "package pedidos\n\nfunc TestA(t *testing.T) {}\n")
	write("backend/pedidos/old_test.go", "package pedidos\n")
	gitIn(t, root, "init", "--quiet", "-b", "main")
	gitIn(t, root, "add", "-A")
	gitIn(t, root, "commit", "--quiet", "-m", "init")
	write("specs/pedidos/changes/criar-pedidos/proposal.md", "# M\n")
	ctx := context.Background()
	if err := CaptureIntegrity(ctx, root, "r-1"); err != nil {
		t.Fatal(err)
	}
	lp := goAndWeb(t)
	if found, err := CheckIntegrity(ctx, root, "r-1", lp); err != nil || len(found) != 0 {
		t.Fatalf("nothing changed yet: %+v, %v", found, err)
	}

	write("specs/pedidos/spec.md", "# Pedidos\n\nO total pode ser zero.\n")
	write(".claude/memory/contexts/pedidos.md", "status: aprovado\n")
	write("backend/pedidos/total.go", "package pedidos\n\nfunc Total() int { return 1 }\n")
	write("backend/pedidos/total_test.go", "package pedidos\n\nfunc TestA(t *testing.T) {\n\tt.Skip(\"depois\")\n}\n")
	_ = os.Remove(filepath.Join(root, "backend/pedidos/old_test.go"))
	found, err := CheckIntegrity(ctx, root, "r-1", lp)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, f := range found {
		got = append(got, f.Rule+" "+f.URI)
	}
	want := "integrity: contrato specs/pedidos/spec.md|integrity: teste removido backend/pedidos/old_test.go|integrity: teste pulado backend/pedidos/total_test.go"
	if strings.Join(got, "|") != want {
		t.Errorf("found:\n  %s\nwant:\n  %s", strings.Join(got, "\n  "), strings.ReplaceAll(want, "|", "\n  "))
	}
	for _, f := range found {
		if f.Rule == "integrity: teste pulado" && f.Line != 4 {
			t.Errorf("the skip is placed at line %d", f.Line)
		}
	}
}

// A test the run found is not left proving less: an assertion taken out of
// it, not put back elsewhere, is refused.
func TestIntegrityRefusesARemovedAssertion(t *testing.T) {
	for k, v := range map[string]string{"GIT_AUTHOR_NAME": "t", "GIT_AUTHOR_EMAIL": "t@t", "GIT_COMMITTER_NAME": "t", "GIT_COMMITTER_EMAIL": "t@t"} {
		t.Setenv(k, v)
	}
	root := t.TempDir()
	test := "backend/pedidos/total_test.go"
	writeFile(t, filepath.Join(root, test), "package pedidos\n\nfunc TestTotal(t *testing.T) {\n\tif Total() != 1 {\n\t\tt.Errorf(\"total\")\n\t}\n\tif Zero() != 0 {\n\t\tt.Errorf(\"zero\")\n\t}\n}\n")
	gitIn(t, root, "init", "--quiet", "-b", "main")
	gitIn(t, root, "add", "-A")
	gitIn(t, root, "commit", "--quiet", "-m", "init")
	ctx := context.Background()
	if err := CaptureIntegrity(ctx, root, "r-1"); err != nil {
		t.Fatal(err)
	}
	lp := goAndWeb(t)
	// Rewording an assertion is no loss.
	writeFile(t, filepath.Join(root, test), "package pedidos\n\nfunc TestTotal(t *testing.T) {\n\tif Total() != 1 {\n\t\tt.Errorf(\"o total\")\n\t}\n\tif Zero() != 0 {\n\t\tt.Errorf(\"zero\")\n\t}\n}\n")
	if found, _ := CheckIntegrity(ctx, root, "r-1", lp); len(found) != 0 {
		t.Fatalf("a reworded assertion: %+v", found)
	}
	writeFile(t, filepath.Join(root, test), "package pedidos\n\nfunc TestTotal(t *testing.T) {\n\tif Total() != 1 {\n\t\tt.Errorf(\"total\")\n\t}\n\t_ = Zero()\n}\n")
	found, err := CheckIntegrity(ctx, root, "r-1", lp)
	if err != nil || len(found) != 1 || found[0].Rule != "integrity: asserção removida" || found[0].Line == 0 {
		t.Errorf("found %+v, %v", found, err)
	}
}

// goAndWeb is a project with a Go backend in backend/ and a screen in web/.
func goAndWeb(t *testing.T) surface.Tree {
	t.Helper()
	lp, err := pack.Load("go")
	if err != nil || lp == nil {
		t.Fatalf("pack: %v", err)
	}
	return surface.Tree{
		{Name: surface.Backend, Kind: surface.Backend, Dir: "backend", Pack: lp},
		{Name: "frontend", Kind: surface.Web, Dir: "web", Pack: surface.UI},
	}
}

// The integrity stage reads a screen's tests as it reads the backend's: read
// by the backend's pack alone, a run could delete or skip them unseen
// (0004, O7).
func TestIntegrityReadsTheTestsOfAScreen(t *testing.T) {
	for k, v := range map[string]string{"GIT_AUTHOR_NAME": "t", "GIT_AUTHOR_EMAIL": "t@t", "GIT_COMMITTER_NAME": "t", "GIT_COMMITTER_EMAIL": "t@t"} {
		t.Setenv(k, v)
	}
	root := t.TempDir()
	write := func(rel, body string) { writeFile(t, filepath.Join(root, rel), body) }
	write("web/src/features/pedidos/List.tsx", "export const List = () => null\n")
	write("web/src/features/pedidos/List.test.tsx", "it('lista', () => {\n  expect(1).toBe(1)\n})\n")
	write("web/src/features/pedidos/Old.test.tsx", "it('velho', () => {\n  expect(1).toBe(1)\n})\n")
	gitIn(t, root, "init", "--quiet", "-b", "main")
	gitIn(t, root, "add", "-A")
	gitIn(t, root, "commit", "--quiet", "-m", "init")
	ctx := context.Background()
	if err := CaptureIntegrity(ctx, root, "r-1"); err != nil {
		t.Fatal(err)
	}
	tree := goAndWeb(t)
	if found, err := CheckIntegrity(ctx, root, "r-1", tree); err != nil || len(found) != 0 {
		t.Fatalf("nothing changed yet: %+v, %v", found, err)
	}
	if err := os.Remove(filepath.Join(root, "web/src/features/pedidos/Old.test.tsx")); err != nil {
		t.Fatal(err)
	}
	write("web/src/features/pedidos/List.test.tsx", "it.skip('lista', () => {\n})\n")
	write("web/src/features/pedidos/List.tsx", "export const List = () => 1\n")
	found, err := CheckIntegrity(ctx, root, "r-1", tree)
	if err != nil {
		t.Fatal(err)
	}
	var rules []string
	for _, f := range found {
		rules = append(rules, f.Rule+" "+f.URI)
	}
	got := strings.Join(rules, "\n")
	for _, want := range []string{
		"integrity: teste removido web/src/features/pedidos/Old.test.tsx",
		"integrity: asserção removida web/src/features/pedidos/List.test.tsx",
		"integrity: teste pulado web/src/features/pedidos/List.test.tsx",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("not refused: %s\n%s", want, got)
		}
	}
	if strings.Contains(got, "List.tsx\n") || strings.HasSuffix(got, "List.tsx") {
		t.Errorf("the screen's code was refused:\n%s", got)
	}
}
