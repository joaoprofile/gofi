package delivery

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/joaoprofile/gofi/cli/internal/contract"
	"github.com/joaoprofile/gofi/cli/internal/i18n"
	"github.com/joaoprofile/gofi/cli/internal/layout"
	"github.com/joaoprofile/gofi/cli/internal/loop"
	"github.com/joaoprofile/gofi/cli/internal/review"
	"github.com/joaoprofile/gofi/cli/internal/role"
	"github.com/joaoprofile/gofi/cli/internal/surface"
)

// Review checks a change and has the reviewer read it — or returns
// the review kept of it as it is now. A change gofi spec check refuses is
// not reviewed: what it says is wrong before anyone reads it.
func (d *Delivery) Review(ctx context.Context, change string, again bool) (*review.Review, error) {
	root, cfg, out := d.Root, d.Config, d.Out
	all, err := contract.Docs(root)
	if err != nil {
		return nil, err
	}
	bodies := map[string][]string{}
	var mine []contract.Doc
	for _, doc := range all {
		if doc.Change == change {
			mine = append(mine, doc)
			bodies[doc.Path] = doc.Body
		}
	}
	if len(mine) == 0 {
		return nil, errors.New(i18n.T("change.not_found", change))
	}
	placeholders, _ := contract.Placeholders(root)
	blocked := 0
	for _, doc := range mine {
		for _, f := range contract.Blocking(root, all, doc, placeholders) {
			fmt.Fprintf(out, "  %s %s: %s\n", i18n.T("index.check.error"), f.Path, f.Message)
			blocked++
		}
	}
	for _, f := range surface.Blocking(root, all, mine) {
		fmt.Fprintf(out, "  %s %s: %s\n", i18n.T("index.check.error"), f.Path, f.Message)
		blocked++
	}
	if blocked > 0 {
		return nil, errors.New(i18n.T("spec.approve.refused", blocked))
	}
	hash := review.Hash(bodies)
	if kept, err := review.Load(root, change); err == nil && kept != nil && kept.Hash == hash && !again {
		fmt.Fprintln(out, "  "+i18n.T("review.kept", change))
		return kept, nil
	}

	roles, problems := role.Load(layout.RoleDirs(root)...)
	if len(problems) > 0 {
		return nil, errors.Join(problems...)
	}
	facts, err := changeFacts(cfg, root, change)
	if err != nil {
		return nil, err
	}
	choices := role.Dispatch(roles, "contract", facts)
	if len(choices) == 0 {
		return nil, errors.New(i18n.T("review.nobody"))
	}
	var rl role.Role
	for _, r := range roles {
		if r.Name == choices[0].Role {
			rl = r
		}
	}
	AgentsCallThisGofi()
	open, err := d.Sessions(root, "")
	if err != nil {
		return nil, err
	}
	file := review.Path(root, change)
	_ = os.Remove(file)
	rel, _ := filepath.Rel(root, file)
	fmt.Fprintln(out, "  "+i18n.T("review.started", change, rl.Name))
	dir, err := changeDir(root, change)
	if err != nil {
		return nil, err
	}
	// The review is a turn like a run's: bounded by loop.turn_timeout and
	// loop.turn_budget_usd, so a reviewer that loses itself ends, and says so.
	limit, err := turnTimeout(cfg)
	if err != nil {
		return nil, err
	}
	tctx, cancel := ctx, context.CancelFunc(func() {})
	if limit > 0 {
		tctx, cancel = context.WithTimeout(ctx, limit)
	}
	defer cancel()
	transcript := filepath.Join(filepath.Dir(file), change+".ndjson")
	agent := &engineAgent{root: root, work: root, open: open, out: out,
		transcript: transcript, heartbeat: reviewHeartbeat}
	res, err := agent.Run(tctx, loop.Turn{Node: "review", Role: rl.Name, Agent: "review-" + change, Iter: 1,
		Tier: rl.Contract.Tier, Tools: rl.Contract.Tools, BudgetUSD: loopPolicy(cfg).TurnBudgetUSD,
		Prompt: loop.ReviewBrief(reviewBrief(change, dir, filepath.ToSlash(rel)), root, dir, rl)})
	trel, _ := filepath.Rel(root, transcript)
	if err != nil {
		if errors.Is(tctx.Err(), context.DeadlineExceeded) && ctx.Err() == nil {
			return nil, errors.New(i18n.T("review.timeout", rl.Name, limit, filepath.ToSlash(trel)))
		}
		return nil, fmt.Errorf("%w — %s", err, i18n.T("review.transcript", filepath.ToSlash(trel)))
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, fmt.Errorf("%s não gravou a revisão em %s", rl.Name, filepath.ToSlash(rel))
	}
	r, err := review.Parse(data)
	if err != nil {
		return nil, fmt.Errorf("%s gravou uma revisão que o gofi não lê: %w", rl.Name, err)
	}
	r.Change, r.Hash = change, hash
	r.Cost = &review.Cost{USD: res.CostUSD, Seconds: res.Seconds}
	if u := res.Usage; u != nil {
		r.Cost.Input, r.Cost.Output, r.Cost.CacheRead, r.Cost.CacheWrite = u.Input, u.Output, u.CacheRead, u.CacheWrite
	}
	if err := review.Save(root, r); err != nil {
		return nil, err
	}
	fmt.Fprintln(out, "  "+i18n.T("review.cost", res.CostUSD, time.Duration(res.Seconds*float64(time.Second)).Round(time.Second)))
	if res.Usage != nil {
		fmt.Fprintln(out, "  "+i18n.T("review.tokens", r.Cost.Input, r.Cost.Output, r.Cost.CacheRead, r.Cost.CacheWrite))
	}
	return r, nil
}

// reviewHeartbeat is how long a review goes without an event before it says
// it is still reading.
var reviewHeartbeat = 20 * time.Second

// reviewBrief is the reviewer's turn: the change, not yet approved, and the
// one file the turn writes.
func reviewBrief(change, dir, file string) string {
	return fmt.Sprintf("Revise a mudança `%s` antes da aprovação — a proposta, os deltas e o design em `%s/`. A pessoa ainda não a aprovou: o que você achar é o que ela corrige antes de aprovar.\n\n"+
		"Grave os achados em `%s`, exatamente neste formato — `severity` blocker, major ou minor; `kind` ambiguidade, contradição, não testável, lacuna ou escopo; sem achado, `findings` vazio:\n\n```json\n%s\n```\n\n"+
		"É a única escrita deste turno: não edite a mudança, a spec nem o código.\n",
		change, dir, file, review.Example)
}

// changeDir is the folder of an open change, as a turn is told where to
// read it.
func changeDir(root, change string) (string, error) {
	if dir, ok := contract.FindChange(root, change); ok {
		return dir, nil
	}
	return "", errors.New(i18n.T("change.not_found", change))
}
