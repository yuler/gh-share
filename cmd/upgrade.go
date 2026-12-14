package cmd

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"time"

	"github.com/spf13/cobra"
	"github.com/yuler/gh-share/internal/upgrade"
)

func init() {
	var force bool
	var noSync bool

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
				if err := c.Run(); err != nil {
					return err
				}
				if !noSync {
					runPostUpgradeSync(exePath, cmd.OutOrStdout(), cmd.ErrOrStderr())
				}
				return nil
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
			if !noSync {
				runPostUpgradeSync(exePath, cmd.OutOrStdout(), cmd.ErrOrStderr())
			}
			return nil
		},
	}
	c.Flags().BoolVar(&force, "force", false, "Reinstall even if already on the latest version")
	c.Flags().BoolVar(&noSync, "no-sync", false, "Skip syncing assets/share.js and share.css to your local share repo after upgrading")
	rootCmd.AddCommand(c)
}

// runPostUpgradeSync invokes the newly upgraded binary so it writes its new embedded
// assets/share.js and assets/share.css rather than the old process's embedded copy.
func runPostUpgradeSync(exePath string, stdout, stderr io.Writer) {
	args := []string{"sync", "--if-exists"}
	if repoFlag != "" {
		args = append(args, "--repo", repoFlag)
	}
	if dirFlag != "" {
		args = append(args, "--dir", dirFlag)
	}
	c := exec.Command(exePath, args...)
	c.Stdout = stdout
	c.Stderr = stderr
	if err := c.Run(); err != nil {
		fmt.Fprintf(stderr, "⚠️  Upgraded binary, but failed to sync share repo assets: %v\n   Run 'gh share sync' manually to update assets/share.js and share.css.\n", err)
	}
}
