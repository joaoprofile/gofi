package cli

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/joaoprofile/gofi/cli/internal/delivery"
	"github.com/joaoprofile/gofi/cli/internal/i18n"
)

func newReportCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "report <run>",
		Short: i18n.T("cmd.report.short"),
		Long: `Show what a run delivered: the outcome, the trace of every requirement to its
code and its tests, what the code graph says changed and what depends on it,
the audit, and what each turn cost. Written when an accepted run ends; for a
run that did not get there, assembled from its state, without the trace.`,
		Example: `gofi report r-20261103-141753`,
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			root, err := findProjectRoot()
			if err != nil {
				return err
			}
			text, err := delivery.Report(root, args[0])
			if err != nil {
				return err
			}
			_, err = fmt.Fprint(cmd.OutOrStdout(), text)
			return err
		},
	}
}
