package worktree

import (
	"context"
	"errors"
	"testing"
	"time"
)

// Two runs that start together each add a worktree: git fails one of them if
// the adds overlap, so the second waits for the first, from whichever tree of
// the repository it runs.
func TestCommandsOverTheListOfWorktreesTakeTurns(t *testing.T) {
	ctx := context.Background()
	root := project(t)
	first, err := Scratch(ctx, root, "first")
	if err != nil {
		t.Fatal(err)
	}
	release, err := lockWorktrees(ctx, first.Dir)
	if err != nil {
		t.Fatal(err)
	}

	short, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
	defer cancel()
	if _, err := git(short, root, "branch", "other"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("a branch was made beside another command: %v", err)
	}
	if _, err := git(ctx, root, "status", "--short"); err != nil {
		t.Fatalf("a command that reads no worktree waited or failed: %v", err)
	}

	done := make(chan error, 1)
	go func() {
		_, err := Scratch(ctx, root, "second")
		done <- err
	}()
	select {
	case err := <-done:
		t.Fatalf("a worktree was added beside another command: %v", err)
	case <-time.After(300 * time.Millisecond):
	}
	release()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("the released lock was not taken")
	}
}
