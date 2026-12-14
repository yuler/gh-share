package cmd

import (
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yuler/gh-share/embedded"
)

func TestSyncPrivateAssets(t *testing.T) {
	dir := t.TempDir()

	changed, err := syncPrivateAssets(dir)
	if err != nil || !changed {
		t.Fatalf("first sync: changed=%v err=%v, want changed", changed, err)
	}

	changed, err = syncPrivateAssets(dir)
	if err != nil || changed {
		t.Fatalf("second sync: changed=%v err=%v, want unchanged", changed, err)
	}

	// A stale copy that already mentions the envelope must still be refreshed.
	js := filepath.Join(dir, "assets", "share.js")
	if err := os.WriteFile(js, []byte("// old gh-share-encrypted support"), 0644); err != nil {
		t.Fatal(err)
	}
	changed, err = syncPrivateAssets(dir)
	if err != nil || !changed {
		t.Fatalf("stale sync: changed=%v err=%v, want changed", changed, err)
	}
}

func TestCommitPaths(t *testing.T) {
	if got := commitPaths("a", false); len(got) != 1 {
		t.Fatalf("public post paths = %v", got)
	}
	got := commitPaths("a", true)
	if len(got) != 2 || got[1] != "assets" {
		t.Fatalf("private post must stage assets, got %v", got)
	}
}

func TestShareJSSecurityGuards(t *testing.T) {
	data, err := fs.ReadFile(embedded.Content, "assets/share.js")
	if err != nil {
		t.Fatalf("read embedded share.js: %v", err)
	}
	src := string(data)

	if strings.Contains(src, "history.replaceState") {
		t.Errorf("share.js must not write DEK back to URL via history.replaceState")
	}
	if !strings.Contains(src, "sessionStorage.setItem") || !strings.Contains(src, "sessionStorage.getItem") {
		t.Errorf("share.js must persist unlocked DEK in sessionStorage for same-tab refresh")
	}
	if !strings.Contains(src, "s.integrity = HLJS_SRI") || !strings.Contains(src, `s.crossOrigin = "anonymous"`) {
		t.Errorf("share.js must enforce SRI integrity and crossOrigin on highlight.js CDN script")
	}
	if strings.Contains(src, "code.innerText") {
		t.Errorf("share.js addCopyButtons must not read code.innerText (pollutes <pre> without <code> with button text)")
	}
	if !strings.Contains(src, "cloneNode(true)") || !strings.Contains(src, `clone.querySelectorAll(".copy-btn")`) {
		t.Errorf("share.js addCopyButtons must clone target and strip .copy-btn before copying")
	}
	if !strings.Contains(src, "parseDecryptedPayload") || !strings.Contains(src, "applyDecryptedMetadata") {
		t.Errorf("share.js must support structured encrypted metadata payload")
	}

	if nodeBin, err := exec.LookPath("node"); err == nil {
		tmpJS := filepath.Join(t.TempDir(), "share.js")
		if err := os.WriteFile(tmpJS, data, 0644); err != nil {
			t.Fatal(err)
		}
		if out, err := exec.Command(nodeBin, "--check", tmpJS).CombinedOutput(); err != nil {
			t.Fatalf("node --check share.js failed: %s (%v)", string(out), err)
		}
	}
}

func TestShareJSCopyA11y(t *testing.T) {
	jsData, err := fs.ReadFile(embedded.Content, "assets/share.js")
	if err != nil {
		t.Fatalf("read embedded share.js: %v", err)
	}
	js := string(jsData)
	for _, want := range []string{
		`btn.setAttribute("aria-label", "Copy code snippet")`,
		`aria-live`,
		`"polite"`,
		`sr-only`,
	} {
		if !strings.Contains(js, want) {
			t.Errorf("share.js missing copy button a11y hook %q", want)
		}
	}

	cssData, err := fs.ReadFile(embedded.Content, "assets/share.css")
	if err != nil {
		t.Fatalf("read embedded share.css: %v", err)
	}
	if !strings.Contains(string(cssData), ".sr-only") {
		t.Errorf("share.css missing .sr-only utility class for accessible live status region")
	}
}
