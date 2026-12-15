package cmd

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/cli/go-gh/v2/pkg/api"
	"github.com/spf13/cobra"
	"github.com/yuler/gh-share/embedded"
	"github.com/yuler/gh-share/internal/config"
	"github.com/yuler/gh-share/internal/git"
)

const shareRepoDescription = "This repo hosts static shares on GitHub Pages. Powered by https://github.com/yuler/gh-share"

type repoAboutPatcher interface {
	Patch(path string, body io.Reader, resp interface{}) error
}

var initCmd = &cobra.Command{
	Use:   "init",
	Short: "Initialize the share repository on GitHub and local machine",
	Long:  "Creates <owner>/share as a public repo, sets About description/homepage, enables GitHub Pages, and sets up local clone and starter assets.",
	RunE: func(cmd *cobra.Command, args []string) error {
		cfg, err := config.Resolve(repoFlag, dirFlag)
		if err != nil {
			return err
		}

		fmt.Printf("🔍 Checking GitHub repository %s...\n", cfg.FullRepo)

		// 1. Check if repo exists
		client, err := api.DefaultRESTClient()
		if err != nil {
			return err
		}

		var repoResp struct {
			HTMLURL string `json:"html_url"`
		}
		repoExists := true
		if err := client.Get(fmt.Sprintf("repos/%s", cfg.FullRepo), &repoResp); err != nil {
			repoExists = false
		}

		if !repoExists {
			fmt.Printf("📦 Creating public repository %s on GitHub...\n", cfg.FullRepo)
			createCmd := exec.Command("gh", "repo", "create", cfg.FullRepo, "--public")
			var errBuf bytes.Buffer
			createCmd.Stderr = &errBuf
			if err := createCmd.Run(); err != nil {
				return fmt.Errorf("failed to create repo: %s (%w)", errBuf.String(), err)
			}
		}

		// 1b. Upsert About description + homepage (new and existing repos)
		fmt.Printf("📝 Setting repository About for %s...\n", cfg.FullRepo)
		if err := ensureRepoAbout(client, cfg.FullRepo, cfg.BasePagesURL); err != nil {
			fmt.Printf("⚠️  Warning: Failed to set repository About: %v\n", err)
		} else {
			fmt.Printf("✓ Repository About updated\n")
		}

		// 2. Ensure GitHub Pages is enabled
		fmt.Printf("🌐 Ensuring GitHub Pages is enabled for %s...\n", cfg.FullRepo)
		
		// Check if Pages is already enabled using API
		pagesCheckCmd := exec.Command("gh", "api", fmt.Sprintf("/repos/%s/pages", cfg.FullRepo))
		if err := pagesCheckCmd.Run(); err != nil {
			// Pages not enabled, enable it with correct JSON format
			enableCmd := exec.Command("gh", "api", "-X", "POST", fmt.Sprintf("/repos/%s/pages", cfg.FullRepo), "--input", "-")
			enableCmd.Stdin = strings.NewReader(`{"source":{"branch":"main","path":"/"}}`)
			if err := enableCmd.Run(); err != nil {
				fmt.Printf("⚠️  Warning: Failed to enable GitHub Pages: %v\n", err)
				fmt.Printf("   You may need to manually enable GitHub Pages in repository settings\n")
			} else {
				fmt.Printf("✓ GitHub Pages enabled successfully\n")
			}
		} else {
			fmt.Printf("✓ GitHub Pages already enabled\n")
		}

		// 3. Ensure local clone
		fmt.Printf("📂 Ensuring local repository at %s...\n", cfg.LocalDir)
		if err := git.EnsureRepo(cfg.LocalDir, cfg.FullRepo); err != nil {
			return err
		}

		// 4. Ensure starter files exist
		cssFile := filepath.Join(cfg.LocalDir, "assets", "share.css")
		if _, err := os.Stat(cssFile); os.IsNotExist(err) {
			fmt.Println("✨ Bootstrapping templates and assets into local repo...")
			if err := extractEmbedded(cfg.LocalDir, cfg); err != nil {
				return err
			}
			_ = git.AddAndCommit(cfg.LocalDir, ".", "🎉 init: starter templates and assets")
			_ = git.Push(cfg.LocalDir)
		}

		fmt.Printf("\n✅ Ready! Share site initialized.\n")
		fmt.Printf("   Local repo : %s\n", cfg.LocalDir)
		fmt.Printf("   Pages URL  : %s\n", cfg.BasePagesURL)
		fmt.Printf("   Command    : gh share post <file|text>\n\n")
		return nil
	},
}

func shareRepoHomepage(basePagesURL string) string {
	return strings.TrimRight(basePagesURL, "/")
}

func ensureRepoAbout(client repoAboutPatcher, fullRepo, basePagesURL string) error {
	payload, err := json.Marshal(map[string]string{
		"description": shareRepoDescription,
		"homepage":    shareRepoHomepage(basePagesURL),
	})
	if err != nil {
		return err
	}
	return client.Patch(fmt.Sprintf("repos/%s", fullRepo), bytes.NewReader(payload), nil)
}

func siteCSSHref(cfg *config.Config) string {
	if cfg != nil && cfg.BasePagesURL != "" {
		if u, err := url.Parse(cfg.BasePagesURL); err == nil {
			basePath := strings.TrimRight(u.Path, "/")
			return basePath + "/assets/share.css"
		}
	}
	if cfg != nil && cfg.RepoName != "" && !strings.EqualFold(cfg.RepoName, cfg.Owner+".github.io") {
		return "/" + strings.Trim(cfg.RepoName, "/") + "/assets/share.css"
	}
	return "/assets/share.css"
}

func extractEmbedded(destDir string, cfg *config.Config) error {
	err := fs.WalkDir(embedded.Content, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		if !strings.HasPrefix(path, "assets/") && !strings.HasPrefix(path, "templates/") {
			return nil
		}

		data, err := fs.ReadFile(embedded.Content, path)
		if err != nil {
			return err
		}

		outPath := filepath.Join(destDir, filepath.FromSlash(path))
		if err := os.MkdirAll(filepath.Dir(outPath), 0755); err != nil {
			return err
		}

		return os.WriteFile(outPath, data, 0644)
	})
	if err != nil {
		return err
	}

	var owner string
	if cfg != nil {
		owner = cfg.Owner
	}
	indexHTML, err := embedded.RenderSiteIndex(owner)
	if err != nil {
		return err
	}
	page404HTML, err := embedded.RenderSite404(siteCSSHref(cfg))
	if err != nil {
		return err
	}
	workflowYML, err := embedded.SiteSecretScanWorkflow()
	if err != nil {
		return err
	}

	siteFiles := []struct {
		rel  string
		data []byte
	}{
		{rel: "index.html", data: indexHTML},
		{rel: "404.html", data: page404HTML},
		{rel: ".github/workflows/secret-scan.yml", data: workflowYML},
	}
	for _, f := range siteFiles {
		outPath := filepath.Join(destDir, filepath.FromSlash(f.rel))
		if err := os.MkdirAll(filepath.Dir(outPath), 0755); err != nil {
			return err
		}
		if err := os.WriteFile(outPath, f.data, 0644); err != nil {
			return err
		}
	}
	return nil
}

func init() {
	rootCmd.AddCommand(initCmd)
}
