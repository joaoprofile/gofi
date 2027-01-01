package cli

import (
	"fmt"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/joaoprofile/gofi/cli/internal/stage"
	"github.com/joaoprofile/gofi/cli/internal/surface"
)

func newIntegrityCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:    "integrity",
		Short:  "Check that a run did not win by cheating (the loop's integrity stage)",
		Hidden: true,
		Args:   cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, root, err := loadProjectConfig()
			if err != nil {
				return err
			}
			run, _ := cmd.Flags().GetString("run")
			report, _ := cmd.Flags().GetString("report")
			tree, err := surface.TreeOf(cfg)
			if err != nil {
				return err
			}
			found, err := stage.CheckIntegrity(cmd.Context(), root, run, tree)
			if err != nil {
				return err
			}
			if report != "" {
				if err := stage.WriteSARIF(filepath.Join(root, filepath.FromSlash(report)), "gofi-integrity", found); err != nil {
					return err
				}
			}
			for _, f := range found {
				fmt.Fprintf(cmd.OutOrStdout(), "  %s:%d %s\n", f.URI, f.Line, f.Message)
			}
			if len(found) > 0 {
				return &ExitCodeError{Code: 1, Err: fmt.Errorf("%d violações de integridade", len(found))}
			}
			return nil
		},
	}
	cmd.Flags().String("run", "", "the run whose changes are checked")
	cmd.Flags().String("report", "", "where to write the violations, as SARIF")
	return cmd
}
