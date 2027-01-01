package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/joaoprofile/gofi/cli/internal/conduct"
	"github.com/joaoprofile/gofi/cli/internal/delivery"
	"github.com/joaoprofile/gofi/cli/internal/engine"
	"github.com/joaoprofile/gofi/cli/internal/guard"
	"github.com/joaoprofile/gofi/cli/internal/host"
	"github.com/joaoprofile/gofi/cli/internal/i18n"
	"github.com/joaoprofile/gofi/cli/internal/intake"
	"github.com/joaoprofile/gofi/cli/internal/surface"
	"github.com/joaoprofile/gofi/cli/internal/tui/flow"
)

// exitQuestions is the exit code of an ask that stopped on open questions, so
// a script can tell "answer me" from a failure.
const exitQuestions = 2

func newAskCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "ask <request>",
		Short: i18n.T("cmd.ask.short"),
		Long: `Carry a request in free text out in one call: plan it as 'gofi intake' does,
then run its phases one after the other on the project's host (ai.host: Claude
Code, Codex or Copilot), each role at its tier.

Open questions are asked in a terminal; in a script the command stops on them
with exit code 2 — answer with --answer id=value, or --proceed to go on with
each default written down as an assumption.

After a PRD or a spec the plan stops for review: in a terminal it asks, in a
script it stops there unless --yes. There is no screen here to approve each
change, so on Claude Code the agent runs in acceptEdits mode by default: it
edits the project's files, and a shell command that needs approval is refused
(--permission-mode picks another mode). Codex runs in its workspace-write
sandbox; Copilot with its tools allowed, as its CLI requires headless.`,
		Example: `gofi ask "altere o fluxo de pricing, adicionando um rate limit"
gofi ask "crie um PRD de sincronização de pedidos" --answer context=novo
gofi ask "corrija o cancelamento de pedidos" --yes --permission-mode plan`,
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runAsk(cmd, strings.Join(args, " "))
		},
	}
	cmd.Flags().StringArray("answer", nil, "answer an open question, as id=value")
	cmd.Flags().Bool("proceed", false, "go on without answering; defaults are written down as assumptions")
	cmd.Flags().BoolP("yes", "y", false, "go past the review stops after a PRD or a spec")
	cmd.Flags().Bool("no-model", false, "plan with the rules only: every open point is a question")
	cmd.Flags().String("permission-mode", "acceptEdits", "Claude Code permission mode for the phases")
	cmd.Flags().String("model", "", "the session's model (default: ai.model in .gofi.yaml)")
	return cmd
}

func runAsk(cmd *cobra.Command, request string) error {
	out := cmd.OutOrStdout()
	cfg, root, err := loadProjectConfig()
	if err != nil {
		return err
	}
	h, _ := host.Get(cfg.AI.Host)
	mode, _ := cmd.Flags().GetString("permission-mode")
	// Each phase runs in a session of its own: it reads what the phases before
	// it left on disk, never their conversation.
	open, err := agentEngine(cfg, root, mode, guard.WriteRules)
	if err != nil {
		return err
	}
	interactive := term.IsTerminal(int(os.Stdin.Fd())) && term.IsTerminal(int(os.Stdout.Fd()))

	opts := intake.Options{Language: surface.BackendLanguage(cfg), CacheDir: filepath.Join(root, ".gofi", "cache", "intake")}
	opts.Proceed, _ = cmd.Flags().GetBool("proceed")
	if answers, _ := cmd.Flags().GetStringArray("answer"); len(answers) > 0 {
		opts.Answers = map[string]string{}
		for _, a := range answers {
			id, v, ok := strings.Cut(a, "=")
			if !ok {
				return fmt.Errorf("--answer %q: use id=value", a)
			}
			opts.Answers[strings.TrimSpace(id)] = strings.TrimSpace(v)
		}
	}
	if noModel, _ := cmd.Flags().GetBool("no-model"); !noModel {
		opts.Model = lightModelFor(cfg)
	}
	res, err := intake.Run(root, request, opts)
	if err != nil {
		return err
	}
	if !res.Chat {
		printIntake(out, res)
	}

	if res.Ask {
		if !interactive {
			return &ExitCodeError{Code: exitQuestions, Err: errors.New(i18n.T("ask.questions_open"))}
		}
		answers, err := askQuestions(context.Background(), res.Questions)
		if err != nil {
			return err
		}
		opts.Answers = answers
		if res, err = intake.Run(root, request, opts); err != nil {
			return err
		}
		fmt.Fprintln(out)
		printIntake(out, res)
	}
	if res.Blocked != "" {
		return &ExitCodeError{Code: 1, Err: errors.New(res.Blocked)}
	}
	if res.Answer != "" {
		return nil
	}

	model, _ := cmd.Flags().GetString("model")
	if model == "" {
		model = cfg.AI.Model
	}

	yes, _ := cmd.Flags().GetBool("yes")
	var tierModel func(host.Tier) string
	if h.SkillModel {
		tierModel = func(t host.Tier) string { return h.Model(t, cfg.AI.Tiers) }
	}
	approve := func(done, next string) bool {
		if yes {
			return true
		}
		if !interactive {
			fmt.Fprintln(out, "\n  "+i18n.T("ask.stopped_for_review", done, next))
			return false
		}
		ok, err := flow.YesNo(i18n.T("ask.review_question", done, next), "", "", "", true)
		return err == nil && ok
	}
	elicit := func(qs []intake.Question) (map[string]string, bool) {
		if interactive {
			answers, err := askQuestions(context.Background(), qs)
			return answers, err == nil
		}
		for _, q := range qs {
			fmt.Fprintf(out, "  • %s  [%s]\n", q.Text, strings.Join(q.Options, "] ["))
		}
		// In a script the decisions are the person's, not the recommendation's:
		// only --proceed takes the recommendations, each written down as assumed.
		return nil, opts.Proceed
	}
	// Once the contract is sealed, the delivery is the loop's: every sealed
	// change of the context, in order, through the flow of what the plan
	// builds — the same executor gofi run is.
	handoff := func(flowName string) (string, error) {
		return newDelivery(root, cfg, out).Context(context.Background(), res.Context.Name, delivery.Options{Flow: flowName, Mode: mode})
	}
	plan := conduct.New(res, conduct.Options{Root: root, Front: "ask", TierModel: tierModel})
	return carryPlan(out, res, plan, open, model, approve, elicit, handoff)
}

// askQuestions asks each open question in the terminal: its options to pick
// from, or a line of text when it has none.
func askQuestions(ctx context.Context, qs []intake.Question) (map[string]string, error) {
	answers := map[string]string{}
	for _, q := range qs {
		var v string
		step := flow.Step{Kind: flow.Input, Title: q.Text, Text: &v}
		if len(q.Options) > 0 {
			step = flow.Step{Kind: flow.Select, Title: q.Text, Choice: &v}
			for _, o := range q.Options {
				step.Options = append(step.Options, flow.Option{Label: o, Value: o})
			}
		}
		if err := flow.RunContext(ctx, flow.Header{}, []flow.Step{step}); err != nil {
			return nil, err
		}
		answers[q.ID] = strings.TrimSpace(v)
	}
	return answers, nil
}

// carryPlan runs the plan at a terminal, waiting for each step: every phase a
// turn in a fresh session, a stop for review where approve says so — sealing
// what the person approved —, and what the plan builds handed to the loop
// (handoff), which implements, checks, audits and retries on its own. It ends
// at the first phase that fails or delivery not accepted. A request with no
// plan is sent as it is.
func carryPlan(out io.Writer, res *intake.Result, plan *conduct.Plan, open func(model string) engine.Session, sessionModel string, approve func(done, next string) bool, elicit func([]intake.Question) (map[string]string, bool), handoff func(flow string) (string, error)) (err error) {
	if len(res.Plan) == 0 {
		s := open(sessionModel)
		defer s.Close()
		turn := res.Request
		if res.Turn != "" {
			turn = res.Turn // a question, with the sections that answer it
		}
		_, err := runTurn(out, s, turn)
		return err
	}
	defer func() {
		if err != nil {
			plan.Fail()
		}
		plan.Close()
	}()
	for plan.More() {
		if flowName, build := plan.Flow(); build {
			if handoff == nil {
				return errors.New(i18n.T("chat.plan.no_delivery"))
			}
			fmt.Fprintf(out, "\n● %s\n", i18n.T("ask.handoff", flowName))
			plan.Handoff()
			outcome, err := handoff(flowName)
			accepted := plan.Delivered(flowName, outcome, 0, err)
			if err != nil {
				return fmt.Errorf("%s: %w", flowName, err)
			}
			if !accepted {
				fmt.Fprintln(out, "\n  "+i18n.T("run.not_accepted", outcome))
				return nil
			}
			continue
		}
		t := plan.Turn(true)
		fmt.Fprintf(out, "\n● %s\n", i18n.T("chat.plan.phase", plan.At(), len(res.Plan), t.Phase.Role, string(t.Phase.Tier)))
		model := t.Model
		if model == "" {
			model = sessionModel
		}
		s := open(model)
		done, failure := runTurn(out, s, t.Text)
		_ = s.Close()
		left, err := plan.Ended(done, failure)
		if err != nil {
			return fmt.Errorf("%s: %w", t.Phase.Role, err)
		}
		if t.Phase.Elicit && left == nil {
			fmt.Fprintln(out, "\n  "+i18n.T("ask.elicit.none", t.Phase.Role))
		}
		if left != nil {
			answers, ok := map[string]string{}, true
			if qs := left.AsQuestions(); len(qs) > 0 {
				fmt.Fprintln(out, "\n  "+i18n.T("ask.elicit.questions", len(qs), t.Phase.Role))
				if elicit != nil {
					answers, ok = elicit(qs)
				}
			}
			plan.Decide(answers)
			if !ok {
				fmt.Fprintln(out, "\n  "+i18n.T("ask.elicit.stopped", t.Phase.ElicitFile))
				return nil
			}
		}
		if plan.Review() {
			if !approve(t.Phase.Produces, plan.Next().Role) {
				return nil
			}
			sealed, err := plan.Approve()
			if err != nil {
				fmt.Fprintln(out, "\n  "+err.Error())
				return nil
			}
			for _, p := range sealed {
				fmt.Fprintln(out, "  "+i18n.T("ask.sealed", p))
			}
		}
	}
	plan.Complete()
	fmt.Fprintln(out, "\n  "+i18n.T("chat.plan.done"))
	return nil
}

// runTurn sends one turn and prints it as it goes: the agent's text, the tools
// it calls, and the turn's cost. A turn that ends in error is an error.
func runTurn(out io.Writer, s engine.Session, prompt string) (engine.Done, error) {
	var done engine.Done
	events, err := s.Send(context.Background(), engine.Turn{Prompt: prompt})
	if err != nil {
		return done, err
	}
	var failure error
	for e := range events {
		switch ev := e.(type) {
		case engine.Message:
			for _, b := range ev.Blocks {
				switch b.Kind {
				case engine.BlockText:
					if t := strings.TrimSpace(b.Text); t != "" {
						fmt.Fprintln(out, "\n"+t)
					}
				case engine.BlockToolUse:
					fmt.Fprintf(out, "  · %s\n", b.Name)
				}
			}
		case engine.Done:
			done = ev
			switch {
			case ev.IsError:
				failure = errors.New(ev.Err)
			case ev.Cancelled:
				failure = errors.New(i18n.T("chat.interrupted"))
			default:
				fmt.Fprintf(out, "  %s\n", turnCost(ev))
			}
		case engine.Failure:
			failure = errors.New(ev.Message)
		}
	}
	return done, failure
}

func turnCost(d engine.Done) string {
	parts := []string{fmt.Sprintf("%.1fs", d.Duration.Seconds())}
	if d.CostUSD > 0 {
		parts = append(parts, fmt.Sprintf("$%.3f", d.CostUSD))
	}
	return strings.Join(parts, " · ")
}
