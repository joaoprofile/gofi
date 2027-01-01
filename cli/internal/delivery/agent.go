package delivery

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/joaoprofile/gofi/cli/internal/engine"
	"github.com/joaoprofile/gofi/cli/internal/i18n"
	"github.com/joaoprofile/gofi/cli/internal/loop"
)

// engineAgent runs a role's turn in a fresh engine session and keeps what
// the agent did in agents/<node>-<iter>.ndjson.
type engineAgent struct {
	root, run string
	work      string // where the session runs: the run's worktree, or root
	open      Opener
	out       io.Writer
	quiet     bool // events mode: the transcript holds the tool calls
	// transcript, when set, is where the turn is recorded instead of the
	// run's agents folder: a turn outside a run.
	transcript string
	// heartbeat, when set, says the turn is still going after that long
	// without an event — a model reading at length calls no tool, and a
	// silent terminal reads as a hung one.
	heartbeat time.Duration
}

func (a *engineAgent) Run(ctx context.Context, t loop.Turn) (loop.TurnResult, error) {
	chosen := t.Role
	if t.Raised {
		chosen = ""
	}
	dir := a.work
	if t.Dir != "" {
		dir = t.Dir
	}
	s := a.open(dir, t.Side, chosen, t.Tier, t.Tools, t.BudgetUSD)
	defer s.Close()
	id := t.Agent
	if id == "" {
		id = loop.AgentID(t.Node, t.Iter)
	}
	path := a.transcript
	if path == "" {
		path = loop.Transcript(a.root, a.run, id)
	}
	_ = os.MkdirAll(filepath.Dir(path), 0o755)
	transcript, err := os.Create(path)
	if err != nil {
		return loop.TurnResult{}, err
	}
	defer transcript.Close()
	record := func(kind, text string) {
		line, _ := json.Marshal(map[string]string{"t": time.Now().UTC().Format(time.RFC3339), "kind": kind, "text": text})
		_, _ = transcript.Write(append(line, '\n'))
	}
	record("prompt", t.Prompt)

	// What every turn of the run opens with goes where the engine's sessions
	// share a cache, when it has such a place; the transcript keeps it whole.
	prompt := t.Prompt
	if sh, ok := s.(interface{ Share(string) bool }); ok && t.Shared != "" && sh.Share(t.Shared) {
		prompt = t.Unshared()
	}
	events, err := s.Send(ctx, engine.Turn{Prompt: prompt})
	if err != nil {
		return loop.TurnResult{}, err
	}
	var res loop.TurnResult
	var failure error
	model := ""
	usage := &loop.Usage{}
	start, last := time.Now(), time.Now()
	var beat <-chan time.Time
	if a.heartbeat > 0 && !a.quiet {
		ticker := time.NewTicker(a.heartbeat)
		defer ticker.Stop()
		beat = ticker.C
	}
	for {
		var e engine.Event
		select {
		case now := <-beat:
			if now.Sub(last) >= a.heartbeat {
				fmt.Fprintf(a.out, "  · %s\n", i18n.T("turn.still", time.Since(start).Round(time.Second)))
			}
			continue
		case got, ok := <-events:
			if !ok {
				return a.finish(res, usage, model, failure)
			}
			e, last = got, time.Now()
		}
		if t.Warmed != nil {
			switch e.(type) {
			case engine.Delta, engine.Message, engine.Usage:
				t.Warmed()
				t.Warmed = nil
			}
		}
		switch ev := e.(type) {
		case engine.Meta:
			if ev.Model != "" {
				model = ev.Model
			}
		case engine.Usage:
			if ev.Total {
				usage.Input, usage.Output, usage.CacheRead, usage.CacheWrite = ev.Input, ev.Output, ev.CacheRead, ev.CacheWrite
			}
		case engine.Message:
			for _, b := range ev.Blocks {
				switch b.Kind {
				case engine.BlockText:
					record("text", b.Text)
				case engine.BlockToolUse:
					usage.Tools++
					record("tool", b.Name+" "+string(b.Input))
					if !a.quiet {
						fmt.Fprintf(a.out, "  · %s\n", b.Name)
					}
				}
			}
		case engine.Done:
			res = loop.TurnResult{CostUSD: ev.CostUSD, Seconds: ev.Duration.Seconds()}
			record("done", fmt.Sprintf("%.1fs $%.3f", ev.Duration.Seconds(), ev.CostUSD))
			if ev.IsError {
				failure = errors.New(ev.Err)
			} else if ev.Cancelled {
				failure = context.Canceled
			}
		case engine.Failure:
			failure = errors.New(ev.Message)
			record("failure", ev.Message)
		}
	}
}

// finish is the turn's result once its events end.
func (a *engineAgent) finish(res loop.TurnResult, usage *loop.Usage, model string, failure error) (loop.TurnResult, error) {
	if *usage != (loop.Usage{}) {
		res.Usage = usage
	}
	res.Model = model
	return res, failure
}
