package cmd

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yuler/gh-share/internal/config"
)

func runGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
	}
	return strings.TrimSpace(string(out))
}

func TestRunSyncAssetsIfExistsSkipsMissingRepo(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "nonexistent-share")
	cfg := &config.Config{
		Owner:    "yuler",
		RepoName: "share",
		FullRepo: "yuler/share",
		LocalDir: dir,
	}

	var out bytes.Buffer
	changed, err := runSyncAssets(cfg, false, true, &out)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if changed {
		t.Fatalf("expected changed=false for missing repo")
	}
	if out.Len() != 0 {
		t.Fatalf("expected silent skip, got %q", out.String())
	}
}

func TestRunSyncAssetsDraftAndIdempotent(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, ".git"), 0755); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{
		Owner:    "yuler",
		RepoName: "share",
		FullRepo: "yuler/share",
		LocalDir: dir,
	}

	var out bytes.Buffer
	changed, err := runSyncAssets(cfg, true, true, &out)
	if err != nil || !changed {
		t.Fatalf("first draft sync: changed=%v err=%v", changed, err)
	}
	if !strings.Contains(out.String(), "draft mode") {
		t.Fatalf("expected draft mode message, got %q", out.String())
	}

	out.Reset()
	changed, err = runSyncAssets(cfg, true, false, &out)
	if err != nil || changed {
		t.Fatalf("second draft sync: changed=%v err=%v", changed, err)
	}
	if !strings.Contains(out.String(), "already up to date") {
		t.Fatalf("expected up-to-date message, got %q", out.String())
	}
}

func TestRunSyncAssetsCommitsAndPushesToRemote(t *testing.T) {
	tmp := t.TempDir()
	remoteDir := filepath.Join(tmp, "remote.git")
	localDir := filepath.Join(tmp, "local")

	if err := os.MkdirAll(remoteDir, 0755); err != nil {
		t.Fatal(err)
	}
	runGit(t, remoteDir, "init", "--bare", "-b", "main")

	if err := os.MkdirAll(localDir, 0755); err != nil {
		t.Fatal(err)
	}
	runGit(t, localDir, "init", "-b", "main")
	runGit(t, localDir, "config", "user.email", "test@example.com")
	runGit(t, localDir, "config", "user.name", "Test User")
	runGit(t, localDir, "remote", "add", "origin", remoteDir)

	if err := os.MkdirAll(filepath.Join(localDir, "assets"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(localDir, "assets", "share.js"), []byte("// stale"), 0644); err != nil {
		t.Fatal(err)
	}
	runGit(t, localDir, "add", ".")
	runGit(t, localDir, "commit", "-m", "initial stale assets")
	runGit(t, localDir, "push", "-u", "origin", "main")

	cfg := &config.Config{
		Owner:    "yuler",
		RepoName: "share",
		FullRepo: "yuler/share",
		LocalDir: localDir,
	}

	var out bytes.Buffer
	changed, err := runSyncAssets(cfg, false, true, &out)
	if err != nil {
		t.Fatalf("runSyncAssets failed: %v", err)
	}
	if !changed {
		t.Fatalf("expected changed=true for stale assets")
	}
	if !strings.Contains(out.String(), "Synced and pushed") {
		t.Fatalf("unexpected output: %q", out.String())
	}

	lastMsg := runGit(t, remoteDir, "log", "-1", "--pretty=%s", "main")
	if lastMsg != "✨ assets: sync share.js and share.css" {
		t.Fatalf("remote latest commit = %q, want sync commit", lastMsg)
	}

	// Second run should be a quiet no-op when ifExists=true.
	out.Reset()
	changed, err = runSyncAssets(cfg, false, true, &out)
	if err != nil || changed {
		t.Fatalf("second sync: changed=%v err=%v", changed, err)
	}
	if out.Len() != 0 {
		t.Fatalf("expected silent no-op on second ifExists sync, got %q", out.String())
	}
}
