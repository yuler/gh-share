package cmd

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"
	"github.com/yuler/gh-share/internal/config"
	"github.com/yuler/gh-share/internal/pages"
)

var openCmd = &cobra.Command{
	Use:     "open [slug]",
	Aliases: []string{"view"},
	Short:   "Open a share in your default web browser",
	RunE: func(cmd *cobra.Command, args []string) error {
		cfg, err := config.Resolve(repoFlag, dirFlag)
		if err != nil {
			return err
		}

		targetURL := cfg.BasePagesURL
		if len(args) > 0 {
			slug, err := pages.FindSlug(cfg.LocalDir, args[0])
			if err != nil {
				slug = pages.CleanSlug(args[0])
				if err := pages.ValidateSafeSlugSegment(slug); err != nil {
					return err
				}
			}
			indexPath := filepath.Join(cfg.LocalDir, "s", slug, "index.html")
			if raw, err := os.ReadFile(indexPath); err == nil {
				targetURL = resolveShareURL(cfg.BasePagesURL, slug, string(raw), cfg.Owner)
			} else {
				targetURL = fmt.Sprintf("%ss/%s/", strings.TrimRight(cfg.BasePagesURL, "/")+"/", slug)
			}
		}

		fmt.Printf("🌐 Opening: %s\n", targetURL)
		openBrowser(targetURL)
		return nil
	},
}

func init() {
	rootCmd.AddCommand(openCmd)
}
