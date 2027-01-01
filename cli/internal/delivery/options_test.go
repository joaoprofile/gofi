package delivery

import (
	"slices"
	"testing"

	"github.com/joaoprofile/gofi/cli/internal/config"
)

// The config refuses a loop.audit by a list of its own: held here to the
// modes the run takes.
func TestTheConfigNamesTheAuditsTheRunTakes(t *testing.T) {
	if !slices.Equal(config.LoopAudits, []string{AuditLenses, AuditSingle}) {
		t.Errorf("loop.audit: the config takes %v, the run %s and %s", config.LoopAudits, AuditLenses, AuditSingle)
	}
}
