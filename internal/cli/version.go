package cli

import (
	"fmt"

	"github.com/spf13/cobra"
)

func newVersionCommand(root *RootCommand) *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print akalule version information",
		RunE: func(cmd *cobra.Command, _ []string) error {
			v := root.version
			root.render.Header(fmt.Sprintf("akalule %s", v.Version))
			root.render.Note(fmt.Sprintf("  commit: %s", v.Commit))
			root.render.Note(fmt.Sprintf("  built:  %s", v.Date))
			return nil
		},
	}
}
