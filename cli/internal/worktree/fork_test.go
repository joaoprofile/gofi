package worktree

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func read(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		return ""
	}
	return string(b)
}

// A fork starts from the run's tree as it is, uncommitted work included, and
// what it changed comes back file by file: its own as they are, the shared
// ones merged, the other side's left out. Neither the index, the branch nor
// the history of the run's tree is touched.
func TestAForkComesBackFileByFile(t *testing.T) {
	ctx := context.Background()
	root := project(t)
	memory := "---\nstatus: a\n---\n## Estado\n\nantes\n\nfim\n"
	write(t, filepath.Join(root, ".claude/memory/p.md"), memory)
	write(t, filepath.Join(root, "ui/old.txt"), "old\n")
	write(t, filepath.Join(root, "notes.txt"), "1\n2\n3\n4\n5\n")
	run(t, root, "add", "-A")
	run(t, root, "commit", "--quiet", "-m", "more")
	write(t, filepath.Join(root, "app.txt"), "not committed\n")
	write(t, filepath.Join(root, "new.txt"), "not tracked\n")
	head, status := run(t, root, "rev-parse", "HEAD"), run(t, root, "status", "--porcelain")

	dir := Location(root, "r-1"+ForkSuffix)
	f, err := NewFork(ctx, root, dir, []string{".gofi.yaml", ".claude"})
	if err != nil {
		t.Fatal(err)
	}
	if read(t, filepath.Join(dir, "app.txt")) != "not committed\n" || read(t, filepath.Join(dir, "new.txt")) != "not tracked\n" {
		t.Error("the fork does not start from the tree as it is")
	}
	if _, err := os.Stat(filepath.Join(dir, ".gofi/gofi-sdk-go/go.work")); err != nil {
		t.Error("the SDK is not linked into the fork")
	}
	// The fork's side.
	write(t, filepath.Join(dir, "ui/App.txt"), "tela\n")
	_ = os.Remove(filepath.Join(dir, "ui/old.txt"))
	write(t, filepath.Join(dir, "app.txt"), "the other's\n")
	write(t, filepath.Join(dir, "notes.txt"), "1\n2\n3\n4\ncinco\n")
	write(t, filepath.Join(dir, "clash.txt"), "fork\n")
	write(t, filepath.Join(dir, ".claude/memory/p.md"), strings.NewReplacer("antes", "tela", "status: a", "status: c").Replace(memory))
	// The run's, meanwhile.
	write(t, filepath.Join(root, "notes.txt"), "um\n2\n3\n4\n5\n")
	write(t, filepath.Join(root, "clash.txt"), "run\n")
	write(t, filepath.Join(root, ".claude/memory/p.md"), strings.NewReplacer("antes", "api", "status: a", "status: b").Replace(memory))

	brought, clashed, err := f.Join(ctx, func(p string) Take {
		switch {
		case strings.HasPrefix(p, "ui/"):
			return TakeOwn
		case p == "app.txt":
			return TakeNone
		}
		return TakeMerge
	}, func(p string) bool { return strings.HasPrefix(p, ".claude/memory/") })
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(brought, []string{".claude/memory/p.md", "notes.txt", "ui/App.txt", "ui/old.txt"}) || !slices.Equal(clashed, []string{"clash.txt"}) {
		t.Errorf("brought %v, clashed %v", brought, clashed)
	}
	for file, want := range map[string]string{"ui/App.txt": "tela\n", "ui/old.txt": "", "app.txt": "not committed\n", "notes.txt": "um\n2\n3\n4\ncinco\n", "clash.txt": "run\n"} {
		if got := read(t, filepath.Join(root, file)); got != want {
			t.Errorf("%s = %q, want %q", file, got, want)
		}
	}
	if got := read(t, filepath.Join(root, ".claude/memory/p.md")); !strings.HasPrefix(got, "---\nstatus: b\n---\n") || !strings.Contains(got, "api\n") || !strings.Contains(got, "tela\n") || strings.Contains(got, "<<<") {
		t.Errorf("memory = %q", got)
	}

	f.Discard(ctx)
	if _, err := os.Stat(dir); err == nil {
		t.Error("the fork's folder is left")
	}
	if n := strings.Count(run(t, root, "worktree", "list"), "\n"); n != 0 {
		t.Errorf("%d worktrees left", n)
	}
	if run(t, root, "rev-parse", "HEAD") != head || run(t, root, "branch", "--list") != "* main" || run(t, root, "diff", "--cached", "--name-only") != "" {
		t.Error("the fork touched the run's history or its index")
	}
	if !strings.Contains(status, "new.txt") {
		t.Fatal(status)
	}
}

// A tree git does not hold whole cannot be forked — its skills would be
// missing —, nor a folder inside a repository; a fork a killed run left is
// taken away.
func TestATreeThatCannotBeForked(t *testing.T) {
	ctx := context.Background()
	root := project(t)
	dir := Location(root, "r-1"+ForkSuffix)
	if _, err := NewFork(ctx, root, dir, []string{".claude"}); !errors.Is(err, ErrNoFork) {
		t.Errorf("no .claude: %v", err)
	}
	if _, err := NewFork(ctx, filepath.Join(root, "specs"), dir, nil); !errors.Is(err, ErrNoFork) {
		t.Errorf("a folder inside: %v", err)
	}
	if _, err := NewFork(ctx, t.TempDir(), dir, nil); !errors.Is(err, ErrNoFork) {
		t.Errorf("no repository: %v", err)
	}
	if _, err := NewFork(ctx, root, dir, nil); err != nil {
		t.Fatal(err)
	}
	f, err := NewFork(ctx, root, dir, nil)
	if err != nil {
		t.Fatalf("one left behind: %v", err)
	}
	f.Discard(ctx)
}

// Two changes green apart may break the base together: the one that lands on
// a base that moved is checked again, and does not land when it fails. On a
// base that did not move nothing is owed.
func TestABranchOnAMovedBaseIsCheckedAgain(t *testing.T) {
	ctx := context.Background()
	root := project(t)
	a, _ := Prepare(ctx, root, "r-1", "a")
	b, _ := Prepare(ctx, root, "r-2", "b")
	write(t, filepath.Join(a.Dir, "a.txt"), "a\n")
	write(t, filepath.Join(b.Dir, "b.txt"), "b\n")
	_ = a.Commit(ctx, "a")
	_ = b.Commit(ctx, "b")
	a.OnMoved = func(f []string) { t.Errorf("the base did not move: %v", f) }
	if err := a.Land(ctx); err != nil {
		t.Fatal(err)
	}
	var moved []string
	broken := errors.New("does not compile")
	b.OnMoved = func(f []string) {
		moved = append(moved, f...)
		if _, err := os.Stat(filepath.Join(b.Dir, "a.txt")); err == nil {
			t.Error("told after the rebase: a landing cut there would owe nothing")
		}
	}
	b.Recheck = func(context.Context) error {
		if read(t, filepath.Join(b.Dir, "a.txt")) == "" {
			t.Error("checked before the rebase")
		}
		return broken
	}
	if err := b.Land(ctx); !errors.Is(err, ErrBroken) || !strings.Contains(err.Error(), "does not compile") {
		t.Errorf("err = %v", err)
	}
	if read(t, filepath.Join(root, "b.txt")) != "" {
		t.Error("a broken branch landed")
	}
	if slices.Sort(moved); !slices.Equal(moved, []string{"a.txt", "b.txt"}) {
		t.Errorf("moved = %v", moved)
	}
	b.Recheck = func(context.Context) error { return nil }
	if err := b.Land(ctx); err != nil || read(t, filepath.Join(root, "b.txt")) == "" {
		t.Errorf("mended, it lands: %v", err)
	}
}
