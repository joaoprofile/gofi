package delivery

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/joaoprofile/gofi/cli/internal/i18n"
	"github.com/joaoprofile/gofi/cli/internal/loop"
	"github.com/joaoprofile/gofi/cli/internal/worktree"
)

// AgentsCallThisGofi puts the folder of the running gofi first on the PATH
// the agents inherit: the commands a turn is told to run — gofi verdict
// write, gofi index — must be this version's, not an older gofi installed
// elsewhere on the PATH.
func AgentsCallThisGofi() {
	exe, err := os.Executable()
	if err != nil {
		return
	}
	if real, err := filepath.EvalSymlinks(exe); err == nil {
		exe = real
	}
	dir := filepath.Dir(exe)
	path := os.Getenv("PATH")
	if first, _, _ := strings.Cut(path, string(os.PathListSeparator)); first == dir {
		return
	}
	_ = os.Setenv("PATH", dir+string(os.PathListSeparator)+path)
}

// newRunID names a new run by the time it starts, made unique when another
// started in the same second.
func newRunID(root string) string {
	base := "r-" + time.Now().Format("20060102-150405")
	id := base
	for n := 2; ; n++ {
		if _, err := os.Stat(loop.Dir(root, id)); os.IsNotExist(err) {
			return id
		}
		id = fmt.Sprintf("%s-%d", base, n)
	}
}

// SupervisorLog is where a detached supervisor writes what it would have
// printed: in the run's folder, beside its events.
const SupervisorLog = "supervisor.log"

// Detach starts gofi run in the background — a change, or --resume <run> —
// and returns the run it carries out. What the run does is on disk (gofi ps,
// gofi logs, gofi watch); what the supervisor prints goes to its log. The
// change is checked here, so a change that cannot run fails in the
// foreground, not in a log nobody reads.
func Detach(root string, args ...string) (string, error) {
	var run string
	switch {
	case len(args) == 2 && args[0] == "--resume":
		run = args[1]
		s, err := loop.LoadState(root, run)
		if err != nil {
			return "", err
		}
		if s.Node == "" && !landable(s) {
			return "", fmt.Errorf("run %s ended (%s)", run, s.Outcome)
		}
		if l, ok := loop.ReadLock(root, run); ok && loop.Alive(l.PID) {
			return "", fmt.Errorf("a execução %s já está rodando (pid %d)", run, l.PID)
		}
	case len(args) >= 1 && !strings.HasPrefix(args[0], "-"):
		if _, err := sealedChange(root, args[0]); err != nil {
			return "", err
		}
		// In the background, every run has a worktree of its own: two of
		// them in the same tree would write over each other.
		if _, err := commitApproved(context.Background(), root, args[0]); err != nil {
			return "", err
		}
		if err := worktree.Ready(context.Background(), root, args[0]); err != nil {
			return "", err
		}
		run = newRunID(root)
		args = append(args, "--run-id", run, "--worktree")
	default:
		return "", errors.New(i18n.T("run.detach_which"))
	}
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	dir := loop.Dir(root, run)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	log, err := os.OpenFile(filepath.Join(dir, SupervisorLog), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return "", err
	}
	defer log.Close()
	cmd := exec.Command(exe, append([]string{"run"}, args...)...)
	cmd.Dir, cmd.Stdout, cmd.Stderr, cmd.SysProcAttr = root, log, log, detached()
	if err := cmd.Start(); err != nil {
		return "", err
	}
	return run, cmd.Process.Release()
}

// reserveRun names a new run and keeps its folder, so two runs started in
// the same second do not take the same name.
func reserveRun(root string) string {
	run := newRunID(root)
	_ = os.MkdirAll(loop.Dir(root, run), 0o755)
	return run
}
