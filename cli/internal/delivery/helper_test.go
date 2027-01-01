package delivery

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/joaoprofile/gofi/cli/internal/engine"
)

func writeFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// fakeSession is what every session of these tests is: it keeps the prompts
// it was sent.
type fakeSession struct{ prompts *[]string }

func (fakeSession) Cancel()      {}
func (fakeSession) Close() error { return nil }

// slowSession reads for a while before it ends: no tool, no text.
type slowSession struct {
	fakeSession
	wait time.Duration
}

func (s slowSession) Send(ctx context.Context, t engine.Turn) (<-chan engine.Event, error) {
	*s.prompts = append(*s.prompts, t.Prompt)
	ch := make(chan engine.Event, 1)
	go func() {
		defer close(ch)
		select {
		case <-time.After(s.wait):
			ch <- engine.Done{CostUSD: 0.01, Duration: s.wait}
		case <-ctx.Done():
			ch <- engine.Done{Cancelled: true}
		}
	}()
	return ch, nil
}
