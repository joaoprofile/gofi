//go:build !windows

package sensor

import (
	"context"
	"testing"
	"time"

	"github.com/joaoprofile/gofi/cli/internal/pack"
)

// A stage cut by its timeout ends there: what the shell started — a test
// runner, here a sleep — is killed with it, and does not hold the run by the
// pipes it inherited.
func TestAStageCutEndsWhatItStarted(t *testing.T) {
	was := Timeout
	Timeout = 300 * time.Millisecond
	defer func() { Timeout = was }()
	r := Runner{Root: t.TempDir(), Commands: map[string]pack.Command{
		"test": {Run: "sleep 30; echo fim", Format: pack.FormatExit},
	}}
	started := time.Now()
	res := r.Run(context.Background(), []string{"test"})
	if took := time.Since(started); took > 10*time.Second {
		t.Fatalf("the stage held the run for %s after its timeout", took)
	}
	if len(res.Failed) != 1 || res.Failed[0] != "test" {
		t.Fatalf("a stage cut did not fail: %+v", res)
	}
	if ts := res.Timings; len(ts) != 1 || ts[0].Stage != "test" || ts[0].Seconds <= 0 {
		t.Errorf("timings: %+v", ts)
	}
}

// The run cancelled ends the stage in flight the same way.
func TestARunCancelledEndsTheStageInFlight(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	r := Runner{Root: t.TempDir(), Commands: map[string]pack.Command{
		"test": {Run: "sleep 30; echo fim", Format: pack.FormatExit},
	}}
	time.AfterFunc(300*time.Millisecond, cancel)
	started := time.Now()
	r.Run(ctx, []string{"test"})
	if took := time.Since(started); took > 10*time.Second {
		t.Fatalf("the stage held the run for %s after it was cancelled", took)
	}
}
