package cmd

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yuler/gh-share/internal/config"
)

type fakeRepoAboutPatcher struct {
	path string
	body []byte
	err  error
}

func (f *fakeRepoAboutPatcher) Patch(path string, body io.Reader, resp interface{}) error {
	f.path = path
	data, err := io.ReadAll(body)
	if err != nil {
		return err
	}
	f.body = data
	return f.err
}

func TestShareRepoHomepage(t *testing.T) {
	if got := shareRepoHomepage("https://alice.github.io/share/"); got != "https://alice.github.io/share" {
		t.Errorf("shareRepoHomepage() = %q", got)
	}
	if got := shareRepoHomepage("https://alice.github.io/"); got != "https://alice.github.io" {
		t.Errorf("shareRepoHomepage() = %q", got)
	}
}

func TestEnsureRepoAbout(t *testing.T) {
	client := &fakeRepoAboutPatcher{}
	if err := ensureRepoAbout(client, "alice/share", "https://alice.github.io/share/"); err != nil {
		t.Fatalf("ensureRepoAbout: %v", err)
	}
	if client.path != "repos/alice/share" {
		t.Errorf("path = %q, want repos/alice/share", client.path)
	}
	var payload map[string]string
	if err := json.Unmarshal(client.body, &payload); err != nil {
		t.Fatalf("unmarshal body: %v", err)
	}
	if payload["description"] != shareRepoDescription {
		t.Errorf("description = %q", payload["description"])
	}
	if payload["homepage"] != "https://alice.github.io/share" {
		t.Errorf("homepage = %q", payload["homepage"])
	}
	if !strings.Contains(payload["description"], "https://github.com/yuler/gh-share") {
		t.Errorf("description missing gh-share link: %q", payload["description"])
	}
}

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
