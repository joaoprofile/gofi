package delivery

import (
	"encoding/json"
	"fmt"
	"io"

	"github.com/joaoprofile/gofi/cli/internal/loop"
)

// humanReport prints a run as it goes, for a person at a terminal.
func humanReport(out io.Writer) func(loop.Event) {
	return func(e loop.Event) {
		switch e.Ev {
		case "node.start":
			fmt.Fprintf(out, "\n● %s\n", e.Node)
		case "edge":
			fmt.Fprintf(out, "  → %s  (%s)\n", e.To, e.Why)
		case "node.failed", "run.end", "run.cancelled", "land.conflict":
			fmt.Fprintf(out, "  %s %s\n", e.Ev, e.Why)
		}
	}
}

// eventReport writes each event as one JSON line.
func eventReport(out io.Writer) func(loop.Event) {
	enc := json.NewEncoder(out)
	return func(e loop.Event) { _ = enc.Encode(e) }
}
