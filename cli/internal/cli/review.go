package cli

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/joaoprofile/gofi/cli/internal/config"
	"github.com/joaoprofile/gofi/cli/internal/contract"
	"github.com/joaoprofile/gofi/cli/internal/i18n"
	"github.com/joaoprofile/gofi/cli/internal/review"
)

func newReviewCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "review <change> | --context <ctx>",
		Short: i18n.T("cmd.review.short"),
		Long: `Review a change before it is approved: gofi spec check first, at no cost, then
the reviewer reads it as the implementation would — a requirement two
readers would build differently, two that contradict each other, a scenario
whose outcome no test can observe, a gap against the PRD, a scope the
proposal does not hold to.

Blockers and majors fail the command: correct the change, or approve it as it
is if the finding does not hold. A review is kept with the hash of what it
read, so an unchanged change is not reviewed — nor paid for — twice; --again
reviews it anyway. The review never edits the change.

--context reviews every change of a context not approved yet: what a chat
shows at its review stop, before the person approves the spec.`,
		Example: `gofi review expor-pontos
gofi review expor-pontos --again
gofi review --context pontos`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, root, err := loadProjectConfig()
			if err != nil {
				return err
			}
			if ctxName, _ := cmd.Flags().GetString("context"); ctxName != "" {
				if len(args) > 0 {
					return errors.New(i18n.T("review.which"))
				}
				out := cmd.OutOrStdout()
				lines, blocking, err := chatReview(root, cfg)(cmd.Context(), ctxName, func(line string) { fmt.Fprintln(out, "  "+line) })
				if len(lines) > 0 {
					fmt.Fprintln(cmd.OutOrStdout(), strings.Join(lines, "\n"))
				}
				if err != nil {
					return err
				}
				if blocking > 0 {
					return &ExitCodeError{Code: 1, Err: errors.New(i18n.T("review.blocking", blocking, ctxName))}
				}
				return nil
			}
			if len(args) == 0 {
				return errors.New(i18n.T("review.which"))
			}
			again, _ := cmd.Flags().GetBool("again")
			r, err := newDelivery(root, cfg, cmd.OutOrStdout()).Review(cmd.Context(), args[0], again)
			if err != nil {
				return err
			}
			printReview(cmd.OutOrStdout(), r)
			if n := len(r.Blocking()); n > 0 {
				return &ExitCodeError{Code: 1, Err: errors.New(i18n.T("review.blocking", n, args[0]))}
			}
			return nil
		},
	}
	cmd.Flags().Bool("again", false, i18n.T("cmd.review.flag.again"))
	cmd.Flags().String("context", "", i18n.T("cmd.review.flag.context"))
	return cmd
}

func printReview(out io.Writer, r *review.Review) {
	if len(r.Findings) == 0 {
		fmt.Fprintln(out, "  "+i18n.T("review.clean", r.Change))
		return
	}
	fmt.Fprintln(out, "  "+i18n.T("review.findings", r.Change, len(r.Findings)))
	for _, f := range r.Findings {
		fmt.Fprintf(out, "\n  [%s] %s — %s\n    %s\n", f.Severity, f.Kind, f.Where, f.Message)
		if f.Suggestion != "" {
			fmt.Fprintf(out, "    → %s\n", f.Suggestion)
		}
	}
	fmt.Fprintln(out)
}

// contractGate is the run's first segment (0002, §6): a change not approved
// as it is now is checked and reviewed, and the person approves it — at the
// terminal, when there is one; else the run stops and says how. Nothing
// approves a change but the person.
func contractGate(cmd *cobra.Command, root string, cfg *config.GofiConfig, change string, interactive bool) error {
	all, err := contract.Docs(root)
	if err != nil {
		return err
	}
	var found *contract.Change
	for _, c := range contract.Changes(all) {
		if c.ID == change {
			found = &c
		}
	}
	if found == nil || found.Sealed {
		return nil // an unknown change is said by the delivery; a sealed one runs
	}
	out := cmd.OutOrStdout()
	r, err := newDelivery(root, cfg, out).Review(cmd.Context(), change, false)
	if err != nil {
		return err
	}
	printReview(out, r)
	if n := len(r.Blocking()); n > 0 {
		return &ExitCodeError{Code: 1, Err: errors.New(i18n.T("review.blocking", n, change))}
	}
	if !interactive || !term.IsTerminal(int(os.Stdin.Fd())) || !term.IsTerminal(int(os.Stdout.Fd())) {
		return &ExitCodeError{Code: 1, Err: errors.New(i18n.T("run.not_sealed", change, change))}
	}
	fmt.Fprint(out, "  "+i18n.T("run.approve_ask", change))
	line, _ := bufio.NewReader(cmd.InOrStdin()).ReadString('\n')
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "s", "sim", "y", "yes":
	default:
		return &ExitCodeError{Code: 1, Err: errors.New(i18n.T("run.not_sealed", change, change))}
	}
	var mine []contract.Doc
	for _, d := range all {
		if d.Change == change {
			mine = append(mine, d)
		}
	}
	if approvePorts.agent() {
		return &ExitCodeError{Code: 1, Err: errors.New(i18n.T("approve.agent"))}
	}
	return approveDocsTo(out, root, all, mine)
}

// chatReview is the chat's review stop on a spec: every open change of the
// context not approved as it is, checked and reviewed — the findings to show,
// and how many block. What the review does while it reads goes to progress,
// line by line, as it happens: a review takes minutes, and the person sees
// it working rather than a stop that may be a hang.
func chatReview(root string, cfg *config.GofiConfig) func(context.Context, string, func(string)) ([]string, int, error) {
	return func(ctx context.Context, ctxName string, progress func(string)) ([]string, int, error) {
		all, err := contract.Docs(root)
		if err != nil {
			return nil, 0, err
		}
		live := &lineWriter{emit: progress}
		var out bytes.Buffer
		blocking := 0
		for _, c := range contract.Changes(all) {
			if c.Sealed || !slices.Contains(c.Contexts, ctxName) {
				continue
			}
			r, err := newDelivery(root, cfg, live).Review(ctx, c.ID, false)
			live.Flush()
			if err != nil {
				return nil, 0, err
			}
			printReview(&out, r)
			blocking += len(r.Blocking())
		}
		text := strings.TrimSpace(out.String())
		if text == "" {
			return nil, 0, nil
		}
		return strings.Split(text, "\n"), blocking, nil
	}
}

// lineWriter hands each complete line written to it to emit.
type lineWriter struct {
	emit func(string)
	buf  []byte
}

func (w *lineWriter) Write(p []byte) (int, error) {
	w.buf = append(w.buf, p...)
	for {
		i := bytes.IndexByte(w.buf, '\n')
		if i < 0 {
			return len(p), nil
		}
		if line := strings.TrimSpace(string(w.buf[:i])); line != "" && w.emit != nil {
			w.emit(line)
		}
		w.buf = w.buf[i+1:]
	}
}

// Flush hands on what is left without a line end.
func (w *lineWriter) Flush() {
	if line := strings.TrimSpace(string(w.buf)); line != "" && w.emit != nil {
		w.emit(line)
	}
	w.buf = nil
}
