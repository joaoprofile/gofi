package delivery

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/joaoprofile/gofi/cli/internal/config"
	"github.com/joaoprofile/gofi/cli/internal/contract"
	"github.com/joaoprofile/gofi/cli/internal/i18n"
	"github.com/joaoprofile/gofi/cli/internal/role"
	"github.com/joaoprofile/gofi/cli/internal/surface"
	"github.com/joaoprofile/gofi/cli/internal/worktree"
)

// commitApproved commits the folders of approved changes before a run in a
// worktree, which starts from what git holds: the seal the person just gave
// is not theirs to commit by hand (0004, O11). The caller has checked that
// each is sealed as it is.
func commitApproved(ctx context.Context, root string, changes ...string) (bool, error) {
	committed, err := worktree.CommitChanges(ctx, root, "docs(specs): approve "+strings.Join(changes, ", "), changes...)
	if err != nil {
		return false, errors.New(i18n.T("run.contract.not_committed", strings.Join(changes, ", "), err))
	}
	return committed, nil
}

// changeFacts are what holds about a change before its run starts: the
// surfaces it touches, as its proposal declares them — or, declaring none,
// the project's backend, else its one other surface.
func changeFacts(cfg *config.GofiConfig, root, change string) (role.Facts, error) {
	surfaces, err := surface.Touched(cfg, root, change)
	if err != nil {
		return nil, err
	}
	facts := role.Facts{}
	if cfg.Loop != nil && cfg.Loop.Plan == "layers" {
		facts["loop.plan(layers)"] = true
	}
	for _, s := range surfaces {
		facts["change.surface("+s+")"] = true
	}
	return facts, nil
}

// sealedChange checks that a change is open and sealed, and returns the
// context its verdict is about: the first its proposal names.
func sealedChange(root, change string) (string, error) {
	all, err := contract.Docs(root)
	if err != nil {
		return "", err
	}
	for _, c := range contract.Changes(all) {
		if c.ID != change {
			continue
		}
		if !c.Sealed {
			return "", errors.New(i18n.T("run.not_sealed", change, change))
		}
		if len(c.Contexts) == 0 {
			return "", fmt.Errorf("a mudança %s não nomeia contexto", change)
		}
		return c.Contexts[0], nil
	}
	return "", errors.New(i18n.T("change.not_found", change))
}
