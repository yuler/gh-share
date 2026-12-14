package skill

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInstallSuccessWithCustomRef(t *testing.T) {
	const wantBody = "---\nname: share\n---\n# share\n"
	const customRef = "v1.2.3"

	var gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(wantBody))
	}))
	defer srv.Close()

	home := t.TempDir()
	geminiSkills := filepath.Join(home, ".gemini", "config", "skills")
	claudeSkills := filepath.Join(home, ".claude", "skills")
	if err := os.MkdirAll(geminiSkills, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(claudeSkills, 0755); err != nil {
		t.Fatal(err)
	}

	statuses, err := Install(InstallOptions{
		Ref:        customRef,
		RawBase:    srv.URL,
		HTTPClient: srv.Client(),
		HomeDir:    home,
	})
	if err != nil {
		t.Fatalf("Install failed: %v", err)
	}

	wantPath := "/" + customRef + "/skills/share/SKILL.md"
	if gotPath != wantPath {
		t.Fatalf("requested path = %q, want %q", gotPath, wantPath)
	}

	primaryDir := filepath.Join(home, ".agents", "skills", "share")
	data, err := os.ReadFile(filepath.Join(primaryDir, "SKILL.md"))
	if err != nil {
		t.Fatalf("read installed SKILL.md: %v", err)
	}
	if string(data) != wantBody {
		t.Fatalf("installed SKILL.md = %q, want %q", string(data), wantBody)
	}

	for _, linkPath := range []string{
		filepath.Join(geminiSkills, "share"),
		filepath.Join(claudeSkills, "share"),
	} {
		target, err := os.Readlink(linkPath)
		if err != nil {
			t.Fatalf("expected symlink at %s: %v", linkPath, err)
		}
		if target != primaryDir {
			t.Fatalf("symlink %s -> %q, want %q", linkPath, target, primaryDir)
		}
	}

	if len(statuses) != 3 {
		t.Fatalf("len(statuses) = %d, want 3", len(statuses))
	}
	for _, st := range statuses {
		if !st.Installed {
			t.Errorf("expected %s to be installed", st.Name)
		}
	}
}

func TestInstallNon200Response(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "not found", http.StatusNotFound)
	}))
	defer srv.Close()

	_, err := Install(InstallOptions{
		Ref:        DefaultRef,
		RawBase:    srv.URL,
		HTTPClient: srv.Client(),
		HomeDir:    t.TempDir(),
	})
	if err == nil {
		t.Fatal("expected error for HTTP 404 response")
	}
	if !strings.Contains(err.Error(), "HTTP 404") {
		t.Fatalf("expected HTTP 404 in error, got: %v", err)
	}
}

func TestInstallEnforcesSizeLimit(t *testing.T) {
	origLimit := maxSkillBytes
	maxSkillBytes = 64
	defer func() { maxSkillBytes = origLimit }()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(bytes.Repeat([]byte("a"), 128))
	}))
	defer srv.Close()

	_, err := Install(InstallOptions{
		Ref:        DefaultRef,
		RawBase:    srv.URL,
		HTTPClient: srv.Client(),
		HomeDir:    t.TempDir(),
	})
	if err == nil {
		t.Fatal("expected error when response exceeds size limit")
	}
	if !strings.Contains(err.Error(), "exceeds maximum allowed limit") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestInstallRejectsInvalidRef(t *testing.T) {
	invalidRefs := []string{
		"",
		"../etc/passwd",
		"main/../../secret",
		"/main",
		"main/",
		"main//foo",
		"-main",
		".main",
		"main.",
		"main?foo=bar",
		"main#frag",
		"main%2f..",
		"main branch",
	}

	home := t.TempDir()
	for _, ref := range invalidRefs {
		_, err := Install(InstallOptions{
			Ref:     ref,
			RawBase: "https://raw.githubusercontent.com/yuler/gh-share",
			HomeDir: home,
		})
		if err == nil {
			t.Errorf("expected error for invalid ref %q", ref)
		}
	}
}

func TestInstallRejectsNonHTTPSURL(t *testing.T) {
	badBases := []string{
		"http://raw.githubusercontent.com/yuler/gh-share",
		"http://example.com/yuler/gh-share",
		"ftp://example.com/yuler/gh-share",
		"file:///etc/passwd",
	}

	home := t.TempDir()
	for _, base := range badBases {
		_, err := Install(InstallOptions{
			Ref:     DefaultRef,
			RawBase: base,
			HomeDir: home,
		})
		if err == nil {
			t.Errorf("expected error for non-HTTPS base %q", base)
		}
		if !strings.Contains(err.Error(), "non-HTTPS") && !strings.Contains(err.Error(), "missing host") {
			t.Errorf("unexpected error for %q: %v", base, err)
		}
	}
}
