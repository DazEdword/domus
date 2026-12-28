package cli

import (
	"fmt"

	"github.com/spf13/cobra"
)

func newVersionCommand(root *RootCommand) *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print domus version information",
		RunE: func(cmd *cobra.Command, _ []string) error {
			v := root.version
			root.render.Header(fmt.Sprintf("domus %s", v.Version))
			if v.Commit != "" {
				root.render.Note(fmt.Sprintf("  commit: %s", v.Commit))
			}
			if v.Date != "" {
				root.render.Note(fmt.Sprintf("  built:  %s", v.Date))
			}
			if v.BuiltBy != "" {
				root.render.Note(fmt.Sprintf("  built by: %s", v.BuiltBy))
			}
			return nil
		},
	}
}
