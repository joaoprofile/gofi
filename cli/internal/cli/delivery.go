package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"syscall"

	"golang.org/x/term"

	"github.com/joaoprofile/gofi/cli/internal/config"
	"github.com/joaoprofile/gofi/cli/internal/delivery"
	"github.com/joaoprofile/gofi/cli/internal/engine"
	"github.com/joaoprofile/gofi/cli/internal/guard"
	"github.com/joaoprofile/gofi/cli/internal/host"
	"github.com/joaoprofile/gofi/cli/internal/i18n"
	"github.com/joaoprofile/gofi/cli/internal/intake"
	"github.com/joaoprofile/gofi/cli/internal/loop"
	"github.com/joaoprofile/gofi/cli/internal/surface"
	"github.com/joaoprofile/gofi/cli/internal/tui/chat"
	"github.com/joaoprofile/gofi/cli/internal/verdict"
)

// runPorts lets a test replace the world gofi run reaches: the engine
// sessions and the person at the gate.
var runPorts struct {
	open func(root string) engine.Session
	// budget, in tests, sees what each turn may spend.
	budget func(usd float64)
	// Ports are gofi's own, which a test binary must not be run for.
	delivery.Ports
}

// newDelivery is the delivery of a project, with the engine of its host and
// the person at this terminal.
func newDelivery(root string, cfg *config.GofiConfig, out io.Writer) *delivery.Delivery {
	p := runPorts.Ports
	p.Ready = func() error { return checkAgentsSkew(root) }
	p.Sessions = func(work, mode string) (delivery.Opener, error) { return turnSessions(cfg, work, mode) }
	p.Verdicts = func(work string) loop.Verdicts { return diskVerdicts{root: work} }
	if term.IsTerminal(int(os.Stdin.Fd())) && term.IsTerminal(int(os.Stdout.Fd())) {
		p.Ask = func(run string) func(context.Context, *intake.Elicitation) (map[string]string, bool) {
			return askAtTerminal(out, run)
		}
	}
	return &delivery.Delivery{Root: root, Config: cfg, Out: out, Ports: p}
}

// turnSessions opens the session of a role's turn, in work: on the
// project's host (ai.host), on its tier's model — an internal role has no
// skill frontmatter to name one —, with the tools its contract grants.
//
// A turn beside another names its side and, the screens', a tree of its own:
// the session runs there, and its verify senses its side alone.
func turnSessions(cfg *config.GofiConfig, work, mode string) (delivery.Opener, error) {
	if runPorts.open != nil {
		return func(dir, _, _ string, _ host.Tier, _ []string, budget float64) engine.Session {
			if runPorts.budget != nil {
				runPorts.budget(budget)
			}
			return runPorts.open(dir)
		}, nil
	}
	if mode == "" {
		mode = "acceptEdits"
	}
	rules := append(append([]string{}, guard.ReadOnlyRules...), guard.WriteRules...)
	session, err := agentSessions(cfg, work, mode, rules, true)
	if err != nil {
		return nil, err
	}
	h, _ := host.Get(cfg.AI.Host)
	return func(dir, side, role string, t host.Tier, grant []string, budget float64) engine.Session {
		session := session
		if side != "" {
			beside, err := agentSessions(cfg, dir, mode, rules, true, config.EnvRoot+"="+dir, surface.EnvSide+"="+side)
			if err != nil {
				return noSession{err} // never in the other side's tree
			}
			session = beside
		}
		return session(turnModel(h, cfg.AI, role, t), grant, budget)
	}, nil
}

// noSession is a session that could not be opened: its first turn says why.
type noSession struct{ err error }

func (s noSession) Send(context.Context, engine.Turn) (<-chan engine.Event, error) {
	return nil, s.err
}
func (noSession) Cancel()      {}
func (noSession) Close() error { return nil }

// turnModel is the model of a turn: the one the project chose for the role,
// else the one that serves its tier.
func turnModel(h host.Host, ai config.AI, role string, t host.Tier) string {
	if m := strings.TrimSpace(ai.Roles[role]); m != "" {
		return m
	}
	if h.SkillModel && t != "" {
		return h.Model(t, ai.Tiers)
	}
	return ""
}

type diskVerdicts struct{ root string }

func (d diskVerdicts) Read(ctx string) (*verdict.Verdict, error) { return verdict.Read(d.root, ctx) }

func (d diskVerdicts) ReadLens(ctx, lens string) (*verdict.Verdict, error) {
	return verdict.ReadLens(d.root, ctx, lens)
}

// Write records the verdict merged from the lenses as gofi verdict write
// does: checked, and carried into the context's memory.
func (d diskVerdicts) Write(v *verdict.Verdict) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = writeVerdict(d.root, v.Context, data, v.Run, v.Iter, "")
	return err
}

// askAtTerminal asks the gate's question at the supervisor's terminal, while
// it also waits for gofi answer from any other: whichever answers first.
func askAtTerminal(out io.Writer, run string) func(context.Context, *intake.Elicitation) (map[string]string, bool) {
	return func(ctx context.Context, e *intake.Elicitation) (map[string]string, bool) {
		fmt.Fprintln(out, "\n  "+i18n.T("run.gate_open", run))
		answers, err := askQuestions(ctx, e.AsQuestions())
		return answers, err == nil
	}
}

// spawnDelivery starts the delivery of a context as its own gofi process —
// gofi run --context <ctx> --flow <flow> --events — and streams its events:
// how the chat hands what a plan builds to the loop without running it inside
// its own screen.
func spawnDelivery(root string) func(flow, ctxName string) chat.Delivery {
	return func(flow, ctxName string) chat.Delivery {
		failed := func(err error) chat.Delivery {
			return chat.Delivery{Events: closedEvents(), Wait: func() error { return err }, Stop: func() {}}
		}
		exe, err := os.Executable()
		if err != nil {
			return failed(err)
		}
		cmd := exec.Command(exe, "run", "--context", ctxName, "--flow", flow, "--events")
		cmd.Dir = root
		var stderr strings.Builder
		cmd.Stderr = &stderr
		stdout, err := cmd.StdoutPipe()
		if err != nil {
			return failed(err)
		}
		if err := cmd.Start(); err != nil {
			return failed(err)
		}
		return chat.Delivery{
			Events: loop.Stream(stdout),
			Wait: func() error {
				if err := cmd.Wait(); err != nil {
					return fmt.Errorf("%w: %s", err, strings.TrimSpace(stderr.String()))
				}
				return nil
			},
			// As gofi cancel stops it: the run checkpoints and ends
			// cancelled, to go on with --resume.
			Stop: func() {
				if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
					_ = cmd.Process.Kill()
				}
			},
		}
	}
}

func closedEvents() <-chan loop.Event {
	ch := make(chan loop.Event)
	close(ch)
	return ch
}
