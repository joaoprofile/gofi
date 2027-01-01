package worktree

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The work a run kept on its branch is carried to the tree of the run that
// takes it up: written as a turn would have written it — nothing committed,
// nothing staged —, the paths left aside left out, and in a tree whose base
// moved elsewhere all the same.
func TestKeptWorkIsCarriedToTheNextRunsTree(t *testing.T) {
	ctx := context.Background()
	root := project(t)
	tr, err := Prepare(ctx, root, "r-1", "a")
	if err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(tr.Dir, "app.txt"), "v1\nfrete\n")
	write(t, filepath.Join(tr.Dir, "frete/frete.go"), "package frete\n")
	write(t, filepath.Join(tr.Dir, "INDEX.md"), "derivado\n")
	if kept, err := tr.Retire(ctx, "wip: a"); err != nil || !kept {
		t.Fatalf("retire: kept %v, %v", kept, err)
	}
	// The base goes on, in another file.
	write(t, filepath.Join(root, "outro.txt"), "v1\n")
	run(t, root, "add", "-A")
	run(t, root, "commit", "--quiet", "-m", "outro")

	if !HasBranch(ctx, root, "gofi/a") || HasBranch(ctx, root, "gofi/nenhuma") {
		t.Fatal("HasBranch")
	}
	next, err := Prepare(ctx, root, "r-2", "a")
	if err != nil {
		t.Fatal(err)
	}
	wrote, err := Carry(ctx, next.Dir, "gofi/a", func(p string) bool { return p == "INDEX.md" })
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(wrote, ",") != "app.txt,frete/frete.go" {
		t.Errorf("wrote %v", wrote)
	}
	read := func(rel string) string {
		b, _ := os.ReadFile(filepath.Join(next.Dir, filepath.FromSlash(rel)))
		return string(b)
	}
	if read("app.txt") != "v1\nfrete\n" || read("frete/frete.go") != "package frete\n" || read("INDEX.md") != "" || read("outro.txt") != "v1\n" {
		t.Errorf("tree: app %q, frete %q, INDEX %q, outro %q", read("app.txt"), read("frete/frete.go"), read("INDEX.md"), read("outro.txt"))
	}
	if staged := run(t, next.Dir, "diff", "--cached", "--name-only"); staged != "" {
		t.Errorf("staged: %s", staged)
	}
	if n := run(t, next.Dir, "rev-list", "--count", "main..HEAD"); n != "0" {
		t.Errorf("commits on the run's branch: %s", n)
	}
}

// Work that no longer applies — the base changed the same lines — is refused
// whole: the tree is left as it was, for the run to start from nothing.
func TestKeptWorkThatNoLongerAppliesIsLeftOut(t *testing.T) {
	ctx := context.Background()
	root := project(t)
	tr, err := Prepare(ctx, root, "r-1", "a")
	if err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(tr.Dir, "app.txt"), "v2 da execução\n")
	write(t, filepath.Join(tr.Dir, "novo.go"), "package novo\n")
	if _, err := tr.Retire(ctx, "wip: a"); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(root, "app.txt"), "v2 da base\n")
	run(t, root, "add", "-A")
	run(t, root, "commit", "--quiet", "-m", "base")

	wrote, err := Carry(ctx, root, "gofi/a", nil)
	if !errors.Is(err, ErrConflict) || len(wrote) != 0 {
		t.Fatalf("carry: %v, %v", wrote, err)
	}
	if b, _ := os.ReadFile(filepath.Join(root, "app.txt")); string(b) != "v2 da base\n" {
		t.Errorf("app.txt: %q", b)
	}
	if _, err := os.Stat(filepath.Join(root, "novo.go")); err == nil {
		t.Error("a file of the work that was refused stayed")
	}
	if dirty := run(t, root, "status", "--porcelain"); dirty != "" {
		t.Errorf("the tree was touched: %s", dirty)
	}
	// A branch that holds nothing beyond the head carries nothing.
	run(t, root, "branch", "vazia")
	if wrote, err := Carry(ctx, root, "vazia", nil); err != nil || len(wrote) != 0 {
		t.Errorf("an empty branch: %v, %v", wrote, err)
	}
}
