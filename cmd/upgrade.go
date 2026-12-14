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
	var yes bool
	var pr bool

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
				extCmd := exec.Command("gh", "extension", "upgrade", "share")
				extCmd.Stdout = cmd.OutOrStdout()
				extCmd.Stderr = cmd.ErrOrStderr()
				extCmd.Stdin = cmd.InOrStdin()
				if err := extCmd.Run(); err != nil {
					return err
				}
				if !noSync {
					runPostUpgradeSync(exePath, cmd.InOrStdin(), cmd.OutOrStdout(), cmd.ErrOrStderr(), yes, pr)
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
			} else {
				fmt.Fprintf(cmd.OutOrStdout(), "Upgraded gh-share %s → %s\n", res.FromVersion, res.ToVersion)
			}
			if !noSync {
				runPostUpgradeSync(exePath, cmd.InOrStdin(), cmd.OutOrStdout(), cmd.ErrOrStderr(), yes, pr)
			}
			return nil
		},
	}
	c.Flags().BoolVar(&force, "force", false, "Reinstall even if already on the latest version")
	c.Flags().BoolVar(&noSync, "no-sync", false, "Skip checking and syncing templates and assets to your local share repo")
	c.Flags().BoolVarP(&yes, "yes", "y", false, "Commit and push template/asset updates without prompting")
	c.Flags().BoolVar(&pr, "pr", false, "Open a pull request for template/asset updates instead of pushing directly")
	rootCmd.AddCommand(c)
}

// runPostUpgradeSync invokes the (newly upgraded) binary so it compares and writes its
// embedded assets/ and templates/ rather than the previous process's embedded copy.
func runPostUpgradeSync(exePath string, stdin io.Reader, stdout, stderr io.Writer, yes, pr bool) {
	args := []string{"sync", "--if-exists"}
	if repoFlag != "" {
		args = append(args, "--repo", repoFlag)
	}
	if dirFlag != "" {
		args = append(args, "--dir", dirFlag)
	}
	if yes {
		args = append(args, "--yes")
	}
	if pr {
		args = append(args, "--pr")
	}
	c := exec.Command(exePath, args...)
	c.Stdin = stdin
	c.Stdout = stdout
	c.Stderr = stderr
	if err := c.Run(); err != nil {
		fmt.Fprintf(stderr, "⚠️  Failed to sync share repo templates/assets: %v\n   Run 'gh share sync' manually to update templates and assets.\n", err)
	}
}
