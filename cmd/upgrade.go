package cmd

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"time"

	"github.com/spf13/cobra"
	"github.com/yuler/gh-share/internal/upgrade"
)

func init() {
	var force bool

	c := &cobra.Command{
		Use:   "upgrade",
		Short: "Upgrade gh-share to the latest GitHub Release",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			exePath, err := os.Executable()
			if err != nil {
				return fmt.Errorf("resolve executable path: %w", err)
			}
			if upgrade.IsGHExtension(exePath) {
				if _, lookErr := exec.LookPath("gh"); lookErr != nil {
					return fmt.Errorf("gh-share is installed as a gh extension; run `gh extension upgrade share`")
				}
				c := exec.Command("gh", "extension", "upgrade", "share")
				c.Stdout = cmd.OutOrStdout()
				c.Stderr = cmd.ErrOrStderr()
				c.Stdin = cmd.InOrStdin()
				return c.Run()
			}

			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			defer cancel()

			res, err := upgrade.Run(ctx, upgrade.Options{
				CurrentVersion: Version,
				Force:          force,
				ExecutablePath: exePath,
			})
			if err != nil {
				return err
			}
			if !res.Upgraded {
				fmt.Fprintf(cmd.OutOrStdout(), "gh-share is already up to date (%s)\n", res.ToVersion)
				return nil
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Upgraded gh-share %s → %s\n", res.FromVersion, res.ToVersion)
			return nil
		},
	}
	c.Flags().BoolVar(&force, "force", false, "Reinstall even if already on the latest version")
	rootCmd.AddCommand(c)
}
