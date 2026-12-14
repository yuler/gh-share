package cmd

import (
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"
	"github.com/yuler/gh-share/internal/config"
	"github.com/yuler/gh-share/internal/git"
)

var (
	syncDraft    bool
	syncIfExists bool
)

var syncCmd = &cobra.Command{
	Use:   "sync",
	Short: "Sync embedded share.js and share.css into your share repository",
	Long: `Updates assets/share.js and assets/share.css in your share repository to match
the current gh-share version, then commits and pushes if anything changed.`,
	Args: cobra.NoArgs,
	RunE: func(cmd *cobra.Command, _ []string) error {
		cfg, err := config.Resolve(repoFlag, dirFlag)
		if err != nil {
			if syncIfExists {
				return nil
			}
			return err
		}

		_, err = runSyncAssets(cfg, syncDraft, syncIfExists, cmd.OutOrStdout())
		return err
	},
}

func runSyncAssets(cfg *config.Config, draft bool, ifExists bool, out io.Writer) (bool, error) {
	gitDir := filepath.Join(cfg.LocalDir, ".git")
	if ifExists {
		if _, err := os.Stat(gitDir); err != nil {
			return false, nil
		}
	} else {
		if err := git.EnsureRepo(cfg.LocalDir, cfg.FullRepo); err != nil {
			return false, err
		}
	}

	if !draft {
		if err := git.Pull(cfg.LocalDir); err != nil {
			return false, err
		}
	}

	changed, err := syncPrivateAssets(cfg.LocalDir)
	if err != nil {
		return false, fmt.Errorf("failed to sync assets: %w", err)
	}
	if !changed {
		if !ifExists {
			fmt.Fprintf(out, "Assets in %s are already up to date.\n", cfg.LocalDir)
		}
		return false, nil
	}

	if draft {
		fmt.Fprintf(out, "✨ Updated local assets/share.js and share.css in %s (draft mode, not pushed).\n", cfg.LocalDir)
		return true, nil
	}

	if err := git.AddPathsAndCommit(cfg.LocalDir, []string{"assets"}, "✨ assets: sync share.js and share.css"); err != nil {
		return false, err
	}
	if err := git.Push(cfg.LocalDir); err != nil {
		return false, err
	}
	fmt.Fprintf(out, "✨ Synced and pushed updated assets/share.js and share.css to %s.\n", cfg.FullRepo)
	return true, nil
}

func init() {
	syncCmd.Flags().BoolVar(&syncDraft, "draft", false, "Update local assets without pulling, committing, or pushing")
	syncCmd.Flags().BoolVar(&syncIfExists, "if-exists", false, "Skip silently if the local share repository does not exist")
	rootCmd.AddCommand(syncCmd)
}
