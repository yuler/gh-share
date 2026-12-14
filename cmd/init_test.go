package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yuler/gh-share/internal/config"
)

func TestExtractEmbeddedWritesSiteFilesAndWorkflow(t *testing.T) {
	dir := t.TempDir()
	cfg := &config.Config{
		Owner:        "alice",
		RepoName:     "notes",
		FullRepo:     "alice/notes",
		BasePagesURL: "https://alice.github.io/notes/",
		LocalDir:     dir,
	}

	if err := extractEmbedded(dir, cfg); err != nil {
		t.Fatalf("extractEmbedded failed: %v", err)
	}

	if _, err := os.Stat(filepath.Join(dir, "site")); !os.IsNotExist(err) {
		t.Fatalf("extractEmbedded must not create a site/ directory in share repo")
	}

	indexBytes, err := os.ReadFile(filepath.Join(dir, "index.html"))
	if err != nil {
		t.Fatalf("read index.html: %v", err)
	}
	indexStr := string(indexBytes)
	if !strings.Contains(indexStr, `<meta name="referrer" content="no-referrer">`) ||
		!strings.Contains(indexStr, `https://github.com/alice`) {
		t.Errorf("unexpected index.html contents:\n%s", indexStr)
	}

	page404Bytes, err := os.ReadFile(filepath.Join(dir, "404.html"))
	if err != nil {
		t.Fatalf("read 404.html: %v", err)
	}
	page404Str := string(page404Bytes)
	if !strings.Contains(page404Str, `href="/notes/assets/share.css"`) ||
		!strings.Contains(page404Str, `this.href='/assets/share.css'`) {
		t.Errorf("404.html missing dynamic project path or fallback:\n%s", page404Str)
	}
	if strings.Contains(page404Str, "/share/assets/share.css") {
		t.Errorf("404.html must not contain hardcoded /share/ path:\n%s", page404Str)
	}

	wfBytes, err := os.ReadFile(filepath.Join(dir, ".github", "workflows", "secret-scan.yml"))
	if err != nil {
		t.Fatalf("read secret-scan.yml: %v", err)
	}
	if !strings.Contains(string(wfBytes), "gitleaks/gitleaks-action@v2") {
		t.Errorf("secret-scan.yml missing gitleaks action")
	}

	if _, err := os.Stat(filepath.Join(dir, "assets", "share.css")); err != nil {
		t.Fatalf("expected assets/share.css: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "templates", "note", "index.html")); err != nil {
		t.Fatalf("expected templates/note/index.html: %v", err)
	}
}

func TestSiteCSSHref(t *testing.T) {
	tests := []struct {
		name string
		cfg  *config.Config
		want string
	}{
		{
			name: "project pages URL",
			cfg:  &config.Config{Owner: "alice", RepoName: "my-shares", BasePagesURL: "https://alice.github.io/my-shares/"},
			want: "/my-shares/assets/share.css",
		},
		{
			name: "user root pages URL",
			cfg:  &config.Config{Owner: "alice", RepoName: "alice.github.io", BasePagesURL: "https://alice.github.io/"},
			want: "/assets/share.css",
		},
		{
			name: "custom domain root URL",
			cfg:  &config.Config{Owner: "alice", RepoName: "share", BasePagesURL: "https://share.example.com/"},
			want: "/assets/share.css",
		},
		{
			name: "fallback from repo name when BasePagesURL empty",
			cfg:  &config.Config{Owner: "alice", RepoName: "notes"},
			want: "/notes/assets/share.css",
		},
		{
			name: "nil config",
			cfg:  nil,
			want: "/assets/share.css",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := siteCSSHref(tc.cfg); got != tc.want {
				t.Errorf("siteCSSHref() = %q, want %q", got, tc.want)
			}
		})
	}
}
