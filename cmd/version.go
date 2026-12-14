package cmd

import (
	"fmt"

	"github.com/spf13/cobra"
)

// Version is overridden at link time with
// -ldflags "-X github.com/yuler/gh-share/cmd.Version=...".
var Version = "dev"

func init() {
	rootCmd.AddCommand(&cobra.Command{
		Use:   "version",
		Short: "Print version and exit",
		Args:  cobra.NoArgs,
		Run: func(cmd *cobra.Command, _ []string) {
			fmt.Fprintf(cmd.OutOrStdout(), "gh-share %s\n", Version)
		},
	})
}
