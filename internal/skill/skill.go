package skill

import (
	"bytes"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	DefaultRawBase = "https://raw.githubusercontent.com/yuler/gh-share"
	DefaultRef     = "main"
	skillRepoPath  = "skills/share/SKILL.md"
	defaultTimeout = 15 * time.Second
)

// maxSkillBytes caps the downloaded SKILL.md size (1 MB).
// Declared as a var so unit tests can override it without allocating 1 MB.
var maxSkillBytes int64 = 1 << 20

// InstallOptions configures where SKILL.md is fetched from and installed to.
type InstallOptions struct {
	Force      bool
	Ref        string
	RawBase    string       // defaults to DefaultRawBase; injectable for tests
	HTTPClient *http.Client // defaults to a 15s-timeout client
	HomeDir    string       // defaults to os.UserHomeDir()
}

type LocationStatus struct {
	Name      string
	Path      string
	Installed bool
	Target    string // if symlink
	Note      string
}

// GetLocations returns candidate skill install targets.
func GetLocations() ([]LocationStatus, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	return getLocations(home), nil
}

func getLocations(home string) []LocationStatus {
	targets := []struct {
		name string
		path string
	}{
		{name: "Agents System (~/.agents/skills/share)", path: filepath.Join(home, ".agents", "skills", "share")},
		{name: "Antigravity / Gemini CLI (~/.gemini/config/skills/share)", path: filepath.Join(home, ".gemini", "config", "skills", "share")},
		{name: "Claude Code (~/.claude/skills/share)", path: filepath.Join(home, ".claude", "skills", "share")},
	}

	var statuses []LocationStatus
	for _, t := range targets {
		st := LocationStatus{
			Name: t.name,
			Path: t.path,
		}

		lstat, err := os.Lstat(t.path)
		if err == nil {
			st.Installed = true
			if lstat.Mode()&os.ModeSymlink != 0 {
				linkTarget, _ := os.Readlink(t.path)
				st.Target = linkTarget
				st.Note = fmt.Sprintf("symlink -> %s", linkTarget)
			} else {
				st.Note = "directory"
			}
		} else {
			parent := filepath.Dir(t.path)
			if _, pErr := os.Stat(parent); pErr == nil {
				st.Note = "parent dir exists, ready to install"
			} else {
				st.Note = "parent dir not found"
			}
		}
		statuses = append(statuses, st)
	}

	return statuses
}

// Install downloads SKILL.md from GitHub raw and installs it to ~/.agents with symlinks to agent platforms.
func Install(opts InstallOptions) ([]LocationStatus, error) {
	home := opts.HomeDir
	if home == "" {
		var err error
		home, err = os.UserHomeDir()
		if err != nil {
			return nil, err
		}
	}

	skillData, err := fetchSkill(opts)
	if err != nil {
		return nil, err
	}

	// Primary location: ~/.agents/skills/share/SKILL.md
	primaryDir := filepath.Join(home, ".agents", "skills", "share")
	if err := os.MkdirAll(primaryDir, 0755); err != nil {
		return nil, fmt.Errorf("failed to create %s: %w", primaryDir, err)
	}

	primaryFile := filepath.Join(primaryDir, "SKILL.md")
	if err := os.WriteFile(primaryFile, skillData, 0644); err != nil {
		return nil, fmt.Errorf("failed to write %s: %w", primaryFile, err)
	}

	// Secondary locations (symlinks pointing to primaryDir)
	secondaryParents := []string{
		filepath.Join(home, ".gemini", "config", "skills"),
		filepath.Join(home, ".claude", "skills"),
	}

	for _, parent := range secondaryParents {
		if _, err := os.Stat(parent); err == nil {
			targetLink := filepath.Join(parent, "share")
			lstat, lerr := os.Lstat(targetLink)
			if lerr == nil {
				if opts.Force {
					_ = os.RemoveAll(targetLink)
					_ = os.Symlink(primaryDir, targetLink)
				} else if lstat.Mode()&os.ModeSymlink == 0 {
					// directory already exists; write file inside
					_ = os.WriteFile(filepath.Join(targetLink, "SKILL.md"), skillData, 0644)
				}
			} else {
				_ = os.Symlink(primaryDir, targetLink)
			}
		}
	}

	return getLocations(home), nil
}

// Uninstall removes the skill from all known locations.
func Uninstall() ([]LocationStatus, error) {
	statuses, err := GetLocations()
	if err != nil {
		return nil, err
	}

	for _, st := range statuses {
		if st.Installed {
			_ = os.RemoveAll(st.Path)
		}
	}

	return GetLocations()
}

func fetchSkill(opts InstallOptions) ([]byte, error) {
	if err := validateRef(opts.Ref); err != nil {
		return nil, err
	}

	rawBase := opts.RawBase
	allowLoopbackHTTP := false
	if rawBase == "" {
		rawBase = DefaultRawBase
	} else {
		allowLoopbackHTTP = isLoopbackHTTPURL(rawBase)
	}

	skillURL := fmt.Sprintf("%s/%s/%s", strings.TrimRight(rawBase, "/"), opts.Ref, skillRepoPath)
	if err := validateDownloadURL(skillURL, allowLoopbackHTTP); err != nil {
		return nil, err
	}

	client := opts.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: defaultTimeout}
	}

	req, err := http.NewRequest(http.MethodGet, skillURL, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to build skill request: %w", err)
	}
	req.Header.Set("User-Agent", "gh-share")

	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to download skill from %s: %w", skillURL, err)
	}
	defer resp.Body.Close()

	if resp.Request != nil && resp.Request.URL != nil {
		if err := validateDownloadURL(resp.Request.URL.String(), allowLoopbackHTTP); err != nil {
			return nil, err
		}
	}

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("failed to download skill from %s: HTTP %d", skillURL, resp.StatusCode)
	}

	data, err := readAllLimited(resp.Body, maxSkillBytes)
	if err != nil {
		return nil, fmt.Errorf("failed to read skill from %s: %w", skillURL, err)
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, fmt.Errorf("downloaded skill from %s is empty", skillURL)
	}
	return data, nil
}

func validateRef(ref string) error {
	if ref == "" {
		return fmt.Errorf("invalid ref: must not be empty")
	}
	if len(ref) > 256 {
		return fmt.Errorf("invalid ref %q: too long", ref)
	}
	if strings.HasPrefix(ref, "/") || strings.HasSuffix(ref, "/") ||
		strings.HasPrefix(ref, ".") || strings.HasSuffix(ref, ".") ||
		strings.HasPrefix(ref, "-") ||
		strings.Contains(ref, "..") || strings.Contains(ref, "//") {
		return fmt.Errorf("invalid ref %q", ref)
	}
	for _, r := range ref {
		if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') ||
			r == '.' || r == '_' || r == '-' || r == '/') {
			return fmt.Errorf("invalid ref %q: contains disallowed character %q", ref, r)
		}
	}
	return nil
}

func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func isLoopbackHTTPURL(rawURL string) bool {
	u, err := url.Parse(rawURL)
	if err != nil {
		return false
	}
	return strings.EqualFold(u.Scheme, "http") && isLoopbackHost(u.Hostname())
}

func validateDownloadURL(rawURL string, allowLoopbackHTTP bool) error {
	u, err := url.Parse(rawURL)
	if err != nil {
		return fmt.Errorf("invalid download URL %q: %w", rawURL, err)
	}
	if u.Host == "" {
		return fmt.Errorf("invalid download URL %q: missing host", rawURL)
	}
	switch strings.ToLower(u.Scheme) {
	case "https":
		return nil
	case "http":
		if allowLoopbackHTTP && isLoopbackHost(u.Hostname()) {
			return nil
		}
	}
	return fmt.Errorf("refusing non-HTTPS download URL: %s", rawURL)
}

func readAllLimited(r io.Reader, limit int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("size exceeds maximum allowed limit of %d bytes", limit)
	}
	return data, nil
}
