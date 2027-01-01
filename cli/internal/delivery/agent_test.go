package delivery

import (
	"context"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/joaoprofile/gofi/cli/internal/engine"
	"github.com/joaoprofile/gofi/cli/internal/host"
	"github.com/joaoprofile/gofi/cli/internal/i18n"
	"github.com/joaoprofile/gofi/cli/internal/loop"
)

// usageSession is an agent that calls two tools and says what it spent.
type usageSession struct{ fakeSession }

func (u usageSession) Send(_ context.Context, t engine.Turn) (<-chan engine.Event, error) {
	*u.prompts = append(*u.prompts, t.Prompt)
	ch := make(chan engine.Event, 4)
	ch <- engine.Meta{SessionID: "s-1", Model: "claude-sonnet"}
	ch <- engine.Message{Blocks: []engine.Block{{Kind: engine.BlockToolUse, Name: "Read"}, {Kind: engine.BlockToolUse, Name: "Edit"}}}
	ch <- engine.Usage{Total: true, Input: 10, Output: 20, CacheRead: 300}
	ch <- engine.Done{CostUSD: 0.01, Duration: time.Second}
	close(ch)
	return ch, nil
}

func TestATurnRecordsItsTokensAndToolCalls(t *testing.T) {
	var prompts []string
	open := func(string, string, string, host.Tier, []string, float64) engine.Session {
		return usageSession{fakeSession{prompts: &prompts}}
	}
	a := &engineAgent{root: t.TempDir(), run: "r-1", open: open, out: &strings.Builder{}, quiet: true}
	res, err := a.Run(context.Background(), loop.Turn{Node: "implement", Role: "gofi-eng", Iter: 1, Prompt: "p"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Usage == nil || *res.Usage != (loop.Usage{Input: 10, Output: 20, CacheRead: 300, Tools: 2}) {
		t.Errorf("usage = %+v", res.Usage)
	}
	// And the model that answered, as the engine names it.
	if res.Model != "claude-sonnet" {
		t.Errorf("model = %q", res.Model)
	}
}

func stillLine() string {
	return strings.TrimSpace(strings.TrimSuffix(i18n.T("turn.still", ""), "%!s(MISSING)"))
}

// A turn that reads at length says it is still going; one that is quiet
// (events mode) or has no heartbeat says nothing of its own.
func TestATurnWithoutEventsSaysItIsStillGoing(t *testing.T) {
	var prompts []string
	open := func(string, string, string, host.Tier, []string, float64) engine.Session {
		return slowSession{fakeSession{prompts: &prompts}, 120 * time.Millisecond}
	}
	var out strings.Builder
	a := &engineAgent{root: t.TempDir(), run: "r-1", open: open, out: &out, heartbeat: 20 * time.Millisecond}
	if _, err := a.Run(context.Background(), loop.Turn{Node: "review", Iter: 1, Prompt: "p"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), stillLine()) {
		t.Errorf("no heartbeat:\n%s", out.String())
	}
	out.Reset()
	a.heartbeat = 0
	if _, err := a.Run(context.Background(), loop.Turn{Node: "review", Iter: 1, Prompt: "p"}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), stillLine()) {
		t.Errorf("a heartbeat with none asked for:\n%s", out.String())
	}
}

type sharingSession struct {
	shared, sent *string
}

func (s sharingSession) Share(text string) bool { *s.shared = text; return true }

func (s sharingSession) Send(_ context.Context, t engine.Turn) (<-chan engine.Event, error) {
	*s.sent = t.Prompt
	ch := make(chan engine.Event, 2)
	ch <- engine.Delta{Kind: engine.DeltaText, Text: "ok"}
	ch <- engine.Done{}
	close(ch)
	return ch, nil
}

func (sharingSession) Cancel() {}

func (sharingSession) Close() error { return nil }

// An engine that shares gets the change apart and the rest as the prompt;
// the transcript keeps the turn whole, and the first answer warms the lenses.
func TestATurnGivesTheSharedWordsToTheEngineApart(t *testing.T) {
	var shared, sent string
	root := t.TempDir()
	a := &engineAgent{root: root, run: "r-1", out: io.Discard, quiet: true,
		open: func(_, _, _ string, _ host.Tier, _ []string, _ float64) engine.Session {
			return sharingSession{&shared, &sent}
		}}
	warmed := false
	_, err := a.Run(context.Background(), loop.Turn{Node: "audit", Iter: 1, Prompt: "Trabalhe.\n\nA MUDANÇA\n\nO papel.", Shared: "A MUDANÇA\n\n", Warmed: func() { warmed = true }})
	if err != nil {
		t.Fatal(err)
	}
	if shared != "A MUDANÇA\n\n" || sent != "Trabalhe.\n\nO papel." || !warmed {
		t.Errorf("shared %q, sent %q, warmed %v", shared, sent, warmed)
	}
	if b, _ := os.ReadFile(loop.Transcript(root, "r-1", "audit-1")); !strings.Contains(string(b), "A MUDANÇA") {
		t.Errorf("the transcript lost the change: %s", b)
	}
}
