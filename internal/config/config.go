package config

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/cli/go-gh/v2/pkg/api"
)

var validRepoSegmentReg = regexp.MustCompile(`^[a-zA-Z0-9._-]+$`)

// ParseFullRepo validates and splits an "owner/repo" string.
func ParseFullRepo(fullRepo string) (string, string, error) {
	parts := strings.Split(fullRepo, "/")
	if len(parts) != 2 {
		return "", "", fmt.Errorf("invalid repository format '%s', expected 'owner/repo'", fullRepo)
	}
	owner, repo := parts[0], parts[1]
	if !isValidRepoSegment(owner) || !isValidRepoSegment(repo) {
		return "", "", fmt.Errorf("invalid repository '%s': owner and repo must only contain letters, digits, '.', '_', or '-'", fullRepo)
	}
	return owner, repo, nil
}

func isValidRepoSegment(s string) bool {
	if s == "" || s == "." || s == ".." {
		return false
	}
	return validRepoSegmentReg.MatchString(s)
}

type Config struct {
	Owner       string
	RepoName    string
	FullRepo    string // "owner/repo"
	BasePagesURL string // "https://owner.github.io/repo/"
	LocalDir    string // path to local checkout
}

// Resolve resolves the target repo and local directory
func Resolve(repoFlag string, dirFlag string) (*Config, error) {
	cfg := &Config{}

	fullRepo := repoFlag
	if fullRepo == "" {
		fullRepo = os.Getenv("GH_SHARE_REPO")
	}

	if fullRepo == "" {
		// Detect current GitHub user
		client, err := api.DefaultRESTClient()
		if err != nil {
			return nil, fmt.Errorf("failed to create GitHub API client: %w (are you logged in with 'gh auth login'?)", err)
		}
		var userResp struct {
			Login string `json:"login"`
		}
		if err := client.Get("user", &userResp); err != nil {
			return nil, fmt.Errorf("failed to fetch current GitHub user: %w", err)
		}
		if userResp.Login == "" {
			return nil, fmt.Errorf("could not determine GitHub username")
		}
		owner, repo, err := ParseFullRepo(fmt.Sprintf("%s/%s", userResp.Login, "share"))
		if err != nil {
			return nil, err
		}
		cfg.Owner = owner
		cfg.RepoName = repo
		cfg.FullRepo = fmt.Sprintf("%s/%s", cfg.Owner, cfg.RepoName)
	} else {
		owner, repo, err := ParseFullRepo(fullRepo)
		if err != nil {
			return nil, err
		}
		cfg.Owner = owner
		cfg.RepoName = repo
		cfg.FullRepo = fmt.Sprintf("%s/%s", owner, repo)
	}

	// Calculate base GitHub Pages URL
	if strings.EqualFold(cfg.RepoName, cfg.Owner+".github.io") {
		cfg.BasePagesURL = fmt.Sprintf("https://%s.github.io/", cfg.Owner)
	} else {
		cfg.BasePagesURL = fmt.Sprintf("https://%s.github.io/%s/", cfg.Owner, cfg.RepoName)
	}

	// Resolve local directory
	if dirFlag != "" {
		abs, err := filepath.Abs(dirFlag)
		if err != nil {
			return nil, err
		}
		cfg.LocalDir = abs
		return cfg, nil
	}

	// Check current directory
	if isRepoMatch(cfg.FullRepo, ".") {
		cwd, _ := os.Getwd()
		cfg.LocalDir = cwd
		return cfg, nil
	}

	// Check ~/Projects/<repo>
	home, err := os.UserHomeDir()
	if err == nil {
		candidate := filepath.Join(home, "Projects", cfg.RepoName)
		if isRepoMatch(cfg.FullRepo, candidate) {
			cfg.LocalDir = candidate
			return cfg, nil
		}
	}

	// Default candidate path in ~/Projects/<repo>
	if home != "" {
		cfg.LocalDir = filepath.Join(home, "Projects", cfg.RepoName)
	} else {
		cfg.LocalDir = filepath.Join(".", cfg.RepoName)
	}

	return cfg, nil
}

func isRepoMatch(expectedFullRepo string, dir string) bool {
	cmd := exec.Command("git", "-C", dir, "remote", "get-url", "origin")
	out, err := cmd.Output()
	if err != nil {
		return false
	}
	url := strings.TrimSpace(string(out))
	expected := strings.ToLower(expectedFullRepo)
	urlLower := strings.ToLower(url)

	// e.g. https://github.com/owner/repo.git or git@github.com:owner/repo.git
	return strings.Contains(urlLower, "/"+expected+".git") ||
		strings.Contains(urlLower, "/"+expected) ||
		strings.Contains(urlLower, ":"+expected+".git") ||
		strings.Contains(urlLower, ":"+expected)
}
