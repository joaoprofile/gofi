package stage

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/joaoprofile/gofi/cli/internal/config"
)

// Derived is a file gofi generates from the rest of the tree: the index
// and graph under .gofi/index/, and the INDEX.md of each document folder.
// Two runs side by side both rewrite them; on landing they are generated
// again, never a conflict.
func Derived(path string) bool {
	return strings.HasPrefix(path, ".gofi/index/") || filepath.Base(path) == "INDEX.md"
}

// Regenerate writes the derived files of a worktree again, with the
// gofi that supervises the run.
func Regenerate(ctx context.Context, dir string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	for _, target := range []string{"code", "docs"} {
		cmd := exec.CommandContext(ctx, exe, "index", target)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), config.EnvRoot+"="+dir)
		if out, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("gofi index %s: %v\n%s", target, err, out)
		}
	}
	return nil
}
