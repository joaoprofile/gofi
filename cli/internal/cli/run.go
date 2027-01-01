package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/joaoprofile/gofi/cli/internal/delivery"
	"github.com/joaoprofile/gofi/cli/internal/i18n"
)

func newRunCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "run <change> | --context <ctx> | --resume <run>",
		Short: i18n.T("cmd.run.short"),
		Long: `Carry an approved change out on its own: the delivery flow (gofi flow check
delivery) implements it, checks it with the sensors, audits it and, accepted,
archives it into the living specs (decision 0002).

Only a sealed change runs. One not approved yet is checked and reviewed here
first — gofi review —, and the person approves it: at the prompt, when there
is a terminal, else with gofi change approve, and the same gofi run goes on.
The agents work on the project's host — ai.host, as gofi init set it: Claude Code, Codex or Copilot.
Each agent turn is a fresh session; the state is checkpointed after every node, so a run interrupted —
Ctrl+C, gofi cancel, a crash — resumes with --resume where it stopped. Every
transition goes to .gofi/runs/<run>/events.ndjson with why it was taken; each
agent's turn to agents/<node>-<iter>.ndjson.

--context delivers every sealed change of a context, in the order their
dependencies allow, and stops at the first not accepted.

--all delivers every open change, each as soon as the ones in its depende_de
ended, up to --parallel at once (loop.max_agents), within loop.run_budget_usd: the runs
side by side spend from it together, and once it is spent the ones under way
stop at their next checkpoint and the rest does not start. Its summary and
its state go to .gofi/batches/<batch>. A batch cut short — or
with changes not accepted — goes on with --all --resume <batch>: what it
accepted stays, a run it left midway goes on, and the rest runs again.

A decision the change does not cover stops the implementation at the gate:
the question goes to .gofi/runs/<run>/gate.json and is answered with
gofi answer <run> from any terminal — or right there, when the run has one.
The run waits for --gate-timeout (loop.gate_timeout, 30m by default; 0 does
not wait) and, unanswered, ends in impasse.

A dependency the work adds to a package.json is asked there too, before the
sensors: approved, gofi installs it in the run's tree with the install scripts
off, and no agent runs again; refused, the role does without it; unanswered,
the run stops and --resume asks again.

--detach carries the run out in the background and prints its id: follow it
with gofi watch or gofi logs -f; what the supervisor prints goes to
.gofi/runs/<run>/supervisor.log.

Without a worktree the run works in the project's tree, checkpointed in
git: it starts only from a clean tree (the change's folder aside), an
accepted change becomes one commit on the current branch, and a change not
accepted leaves no commit — its work is kept on the branch gofi/<change>
and the tree goes back to where the run started.

--worktree — always the case with --detach — runs it in a git worktree of its
own, on the branch gofi/<change>, so several changes run at the same time.
What the change's folder has uncommitted is committed first, alone: the
worktree starts from git. Accepted, the branch is committed, rebased on
the current branch once every change it depends on has landed, and
fast-forwarded into it — only while the project's tree is clean, waiting up
to --gate-timeout otherwise; never merged, never pushed. When the current
branch moved meanwhile, the surfaces either side touched are built and tested
again on the rebased branch first. A conflict, or a branch that no longer
passes, ends in "conflito", the branch kept for the person. A run that ends without being
accepted gives its worktree back, its work committed on its branch; gofi run
--gc gives back the worktrees no run needs any more.
The sensors follow what the change touches (superficies in its proposal):
the backend runs the language pack's commands; each web and mobile surface
runs its own package.json scripts — the type check, the lint, the tests — in
its folder, its node_modules linked into the worktree. A change of a backend
and a screen has every stage run on both, each read in its own format. Any
stage is overridden by loop.sensors in .gofi.yaml — a command, or {run,
format, report} for a tool that writes a report (sarif, junit) —, and a
surface's by <stage>:<surface> there (test:frontend: a bundle, an e2e run);
test defaults to the test section's default task, and
a stage with no command — security and coverage, unless named — is recorded
as not checked, never as passed.

The policy is loop in .gofi.yaml: budget_usd, when set, stops the agents once
spent, each turn given only what is left (or turn_budget_usd when lower) for the
engine to stop itself there; turn_timeout (45m when empty) cuts a turn that
does not end, the run stopped and resumable; plan: layers splits a backend
change by layer, a role and a turn each (by default one role does every layer
in one turn);
implement: serial writes the backend and the screens of a change one after the
other (by default both at once, the screens in a second tree joined to the
run's before the sensors, when the design's Interface section says what they
consume);
max_iterations bounds the ways back to work, accept is clean or ressalvas,
and escalate (on_no_progress, on_first_reject, never) says when a role that
does not progress runs one tier up. When the run cannot go on — the contract
is wrong, or nothing progresses on the highest tier — gofi-triage proposes
the amendment in .gofi/proposals/<context>-<n>.md and the run ends in
impasse: the person decides.`,
		Example: `gofi run adicionar-rate-limit
gofi run --context pedidos
gofi run --resume r-20261102-101500
gofi run adicionar-rate-limit --no-archive
gofi run adicionar-rate-limit --detach
gofi run --all --parallel 2
gofi run --gc
gofi run --all --resume b-20261104-101500`,
		Args: cobra.MaximumNArgs(1),
		RunE: runRun,
	}
	cmd.Flags().String("resume", "", i18n.T("cmd.run.flag.resume"))
	cmd.Flags().String("context", "", i18n.T("cmd.run.flag.context"))
	cmd.Flags().String("flow", "delivery", i18n.T("cmd.run.flag.flow"))
	cmd.Flags().Bool("no-archive", false, i18n.T("cmd.run.flag.no_archive"))
	cmd.Flags().String("permission-mode", "acceptEdits", i18n.T("cmd.run.flag.permission_mode"))
	cmd.Flags().Bool("events", false, i18n.T("cmd.run.flag.events"))
	cmd.Flags().String("gate-timeout", "", i18n.T("cmd.run.flag.gate_timeout"))
	cmd.Flags().Bool("detach", false, i18n.T("cmd.run.flag.detach"))
	cmd.Flags().Bool("explain", false, i18n.T("cmd.run.flag.explain"))
	cmd.Flags().Bool("worktree", false, i18n.T("cmd.run.flag.worktree"))
	cmd.Flags().Bool("gc", false, i18n.T("cmd.run.flag.gc"))
	cmd.Flags().Bool("fresh", false, i18n.T("cmd.run.flag.fresh"))
	cmd.Flags().String("run-id", "", "name of the new run (set by --detach)")
	_ = cmd.Flags().MarkHidden("run-id")
	cmd.Flags().Float64("budget", 0, "what this run may spend, below loop.budget_usd (set by --all)")
	_ = cmd.Flags().MarkHidden("budget")
	cmd.Flags().String("audit", "", "single: the audit by the general lens alone, not in lenses (set by gofi bench audit)")
	_ = cmd.Flags().MarkHidden("audit")
	cmd.Flags().Bool("all", false, i18n.T("cmd.run.flag.all"))
	cmd.Flags().Int("parallel", 0, i18n.T("cmd.run.flag.parallel"))
	return cmd
}

func runRun(cmd *cobra.Command, args []string) error {
	cfg, root, err := loadProjectConfig()
	if err != nil {
		return err
	}
	if gc, _ := cmd.Flags().GetBool("gc"); gc {
		if len(args) > 0 {
			return errors.New(i18n.T("run.gc.alone"))
		}
		return delivery.Collect(cmd.Context(), cmd.OutOrStdout(), root)
	}
	resume, _ := cmd.Flags().GetString("resume")
	ctxName, _ := cmd.Flags().GetString("context")
	if all, _ := cmd.Flags().GetBool("all"); all {
		if len(args) > 0 || ctxName != "" {
			return errors.New(i18n.T("run.which"))
		}
		// With --all, --resume names a batch, not a run.
		o := delivery.BatchOptions{Resume: resume}
		o.Parallel, _ = cmd.Flags().GetInt("parallel")
		o.Flow, _ = cmd.Flags().GetString("flow")
		o.Mode, _ = cmd.Flags().GetString("permission-mode")
		o.GateTimeout, _ = cmd.Flags().GetString("gate-timeout")
		o.NoArchive, _ = cmd.Flags().GetBool("no-archive")
		if !cmd.Flags().Changed("flow") {
			o.Flow = ""
		}
		if !cmd.Flags().Changed("permission-mode") {
			o.Mode = ""
		}
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		if err := newDelivery(root, cfg, cmd.OutOrStdout()).All(ctx, o); err != nil {
			return &ExitCodeError{Code: 1, Err: err}
		}
		return nil
	}
	named := 0
	for _, set := range []bool{resume != "", len(args) > 0, ctxName != ""} {
		if set {
			named++
		}
	}
	if named != 1 {
		return errors.New(i18n.T("run.which"))
	}
	if explain, _ := cmd.Flags().GetBool("explain"); explain {
		if len(args) == 0 {
			return errors.New(i18n.T("run.explain_which"))
		}
		flowName, _ := cmd.Flags().GetString("flow")
		return delivery.Explain(cmd.OutOrStdout(), root, cfg, args[0], flowName)
	}
	// A change not approved yet goes through the contract first, here, with
	// the person — even when the delivery itself runs detached.
	if len(args) > 0 {
		events, _ := cmd.Flags().GetBool("events")
		if err := contractGate(cmd, root, cfg, args[0], !events); err != nil {
			return err
		}
	}
	if detach, _ := cmd.Flags().GetBool("detach"); detach {
		if ctxName != "" {
			return errors.New(i18n.T("run.detach_which"))
		}
		pass := args
		if resume != "" {
			pass = []string{"--resume", resume}
		}
		for _, f := range []string{"flow", "permission-mode", "gate-timeout"} {
			if cmd.Flags().Changed(f) {
				v, _ := cmd.Flags().GetString(f)
				pass = append(pass, "--"+f, v)
			}
		}
		if na, _ := cmd.Flags().GetBool("no-archive"); na {
			pass = append(pass, "--no-archive")
		}
		if fresh, _ := cmd.Flags().GetBool("fresh"); fresh {
			pass = append(pass, "--fresh")
		}
		run, err := delivery.Detach(root, pass...)
		if err != nil {
			return &ExitCodeError{Code: 1, Err: err}
		}
		fmt.Fprintln(cmd.OutOrStdout(), "  "+i18n.T("run.detached", run, run))
		return nil
	}
	o := delivery.Options{Resume: resume}
	if len(args) > 0 {
		o.Change = args[0]
	}
	o.RunID, _ = cmd.Flags().GetString("run-id")
	o.Worktree, _ = cmd.Flags().GetBool("worktree")
	o.Fresh, _ = cmd.Flags().GetBool("fresh")
	o.Flow, _ = cmd.Flags().GetString("flow")
	o.NoArchive, _ = cmd.Flags().GetBool("no-archive")
	o.Events, _ = cmd.Flags().GetBool("events")
	o.Mode, _ = cmd.Flags().GetString("permission-mode")
	o.GateTimeout, _ = cmd.Flags().GetString("gate-timeout")
	o.Budget, _ = cmd.Flags().GetFloat64("budget")
	o.Audit, _ = cmd.Flags().GetString("audit")
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	d := newDelivery(root, cfg, cmd.OutOrStdout())
	var outcome string
	if ctxName != "" {
		outcome, err = d.Context(ctx, ctxName, o)
	} else {
		outcome, err = d.Run(ctx, o)
	}
	if err != nil {
		return &ExitCodeError{Code: 1, Err: err}
	}
	if outcome != "accepted" {
		return &ExitCodeError{Code: 1, Err: errors.New(i18n.T("run.not_accepted", outcome))}
	}
	return nil
}
