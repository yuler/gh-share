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

func setupTestShareRepo(t *testing.T) (remoteDir, localDir string, cfg *config.Config) {
	t.Helper()
	tmp := t.TempDir()
	remoteDir = filepath.Join(tmp, "remote.git")
	localDir = filepath.Join(tmp, "local")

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

	cfg = &config.Config{
		Owner:    "yuler",
		RepoName: "share",
		FullRepo: "yuler/share",
		LocalDir: localDir,
	}
	return remoteDir, localDir, cfg
}

func TestDiffEmbeddedSyncFilesExcludesSkill(t *testing.T) {
	dir := t.TempDir()
	cfg := &config.Config{
		Owner:        "yuler",
		RepoName:     "notes",
		FullRepo:     "yuler/notes",
		BasePagesURL: "https://yuler.github.io/notes/",
		LocalDir:     dir,
	}
	changes, err := diffEmbeddedSyncFiles(dir, cfg)
	if err != nil {
		t.Fatalf("diffEmbeddedSyncFiles failed: %v", err)
	}
	var sawAsset, sawTemplate, saw404, sawIndex, sawWorkflow bool
	for _, c := range changes {
		if strings.HasPrefix(c.Path, "skill/") {
			t.Fatalf("unexpected skill file in sync diff: %s", c.Path)
		}
		if strings.HasPrefix(c.Path, "site/") {
			t.Fatalf("unexpected raw site/ path in sync diff: %s", c.Path)
		}
		if strings.HasPrefix(c.Path, "assets/") {
			sawAsset = true
		}
		if strings.HasPrefix(c.Path, "templates/") {
			sawTemplate = true
		}
		switch c.Path {
		case "404.html":
			saw404 = true
		case "index.html":
			sawIndex = true
		case ".github/workflows/secret-scan.yml":
			sawWorkflow = true
		}
	}
	if !sawAsset || !sawTemplate || !saw404 || !sawIndex || !sawWorkflow {
		t.Fatalf("expected assets, templates, 404.html, index.html, workflow in sync diff; got asset=%v template=%v 404=%v index=%v workflow=%v",
			sawAsset, sawTemplate, saw404, sawIndex, sawWorkflow)
	}
}

func TestDiffEmbeddedSyncFilesPreservesCustomIndexAndUpdates404(t *testing.T) {
	dir := t.TempDir()
	cfg := &config.Config{
		Owner:        "alice",
		RepoName:     "notes",
		FullRepo:     "alice/notes",
		BasePagesURL: "https://alice.github.io/notes/",
		LocalDir:     dir,
	}
	if err := extractEmbedded(dir, cfg); err != nil {
		t.Fatalf("extractEmbedded: %v", err)
	}

	// Custom index.html should be preserved, while stale 404.html should be updated.
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("<h1>custom landing</h1>"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "404.html"), []byte(`<link rel="stylesheet" href="/share/assets/share.css">`), 0644); err != nil {
		t.Fatal(err)
	}

	changes, err := diffEmbeddedSyncFiles(dir, cfg)
	if err != nil {
		t.Fatalf("diffEmbeddedSyncFiles: %v", err)
	}
	if len(changes) != 1 || changes[0].Path != "404.html" || changes[0].Status != "M" {
		t.Fatalf("expected only 404.html (M) in diff, got %+v", changes)
	}
}

func TestRunSyncIfExistsSkipsMissingRepo(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "nonexistent-share")
	cfg := &config.Config{
		Owner:    "yuler",
		RepoName: "share",
		FullRepo: "yuler/share",
		LocalDir: dir,
	}

	var out bytes.Buffer
	changed, err := runSync(cfg, syncOptions{IfExists: true, Yes: true, Out: &out})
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

func TestRunSyncDraftAndIdempotent(t *testing.T) {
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
	changed, err := runSync(cfg, syncOptions{Draft: true, IfExists: true, Out: &out})
	if err != nil || !changed {
		t.Fatalf("first draft sync: changed=%v err=%v", changed, err)
	}
	if !strings.Contains(out.String(), "draft mode") {
		t.Fatalf("expected draft mode message, got %q", out.String())
	}
	if _, err := os.Stat(filepath.Join(dir, "templates", "note", "index.html")); err != nil {
		t.Fatalf("expected templates/note/index.html to be written: %v", err)
	}

	out.Reset()
	changed, err = runSync(cfg, syncOptions{Draft: true, IfExists: false, Out: &out})
	if err != nil || changed {
		t.Fatalf("second draft sync: changed=%v err=%v", changed, err)
	}
	if !strings.Contains(out.String(), "already up to date") {
		t.Fatalf("expected up-to-date message, got %q", out.String())
	}
}

func TestRunSyncNonInteractivePrintsHintWithoutModifying(t *testing.T) {
	_, localDir, cfg := setupTestShareRepo(t)

	var out bytes.Buffer
	changed, err := runSync(cfg, syncOptions{
		IfExists:    true,
		Interactive: false,
		Out:         &out,
	})
	if err != nil {
		t.Fatalf("runSync failed: %v", err)
	}
	if changed {
		t.Fatalf("expected changed=false in non-interactive mode without --yes/--pr")
	}
	got := out.String()
	if !strings.Contains(got, "assets/share.js") || !strings.Contains(got, "gh share sync --yes") {
		t.Fatalf("expected outdated files and hint, got %q", got)
	}
	data, err := os.ReadFile(filepath.Join(localDir, "assets", "share.js"))
	if err != nil || string(data) != "// stale" {
		t.Fatalf("expected local share.js to remain untouched, got %q (err=%v)", string(data), err)
	}
}

func TestRunSyncInteractiveSkipLeavesRepoUntouched(t *testing.T) {
	_, localDir, cfg := setupTestShareRepo(t)

	var out bytes.Buffer
	changed, err := runSync(cfg, syncOptions{
		IfExists:    true,
		Interactive: true,
		In:          strings.NewReader("s\n"),
		Out:         &out,
	})
	if err != nil {
		t.Fatalf("runSync failed: %v", err)
	}
	if changed {
		t.Fatalf("expected changed=false when user skips")
	}
	if !strings.Contains(out.String(), "Skipped") {
		t.Fatalf("expected skip confirmation, got %q", out.String())
	}
	data, err := os.ReadFile(filepath.Join(localDir, "assets", "share.js"))
	if err != nil || string(data) != "// stale" {
		t.Fatalf("expected local share.js to remain untouched, got %q (err=%v)", string(data), err)
	}
}

func TestRunSyncInteractiveDefaultCommitsAndPushesToRemote(t *testing.T) {
	remoteDir, localDir, cfg := setupTestShareRepo(t)

	var out bytes.Buffer
	changed, err := runSync(cfg, syncOptions{
		IfExists:    true,
		Interactive: true,
		In:          strings.NewReader("\n"),
		Out:         &out,
	})
	if err != nil {
		t.Fatalf("runSync failed: %v", err)
	}
	if !changed {
		t.Fatalf("expected changed=true for stale assets/templates")
	}
	if !strings.Contains(out.String(), "Synced and pushed") {
		t.Fatalf("unexpected output: %q", out.String())
	}

	lastMsg := runGit(t, remoteDir, "log", "-1", "--pretty=%s", "main")
	if !strings.HasPrefix(lastMsg, "✨ [templates] Sync templates and assets") {
		t.Fatalf("remote latest commit = %q, want templates sync commit", lastMsg)
	}
	if _, err := os.Stat(filepath.Join(localDir, "templates", "note", "index.html")); err != nil {
		t.Fatalf("expected templates/note/index.html to be synced: %v", err)
	}

	// Second run should be a quiet no-op when ifExists=true.
	out.Reset()
	changed, err = runSync(cfg, syncOptions{
		IfExists:    true,
		Interactive: true,
		In:          strings.NewReader("\n"),
		Out:         &out,
	})
	if err != nil || changed {
		t.Fatalf("second sync: changed=%v err=%v", changed, err)
	}
	if out.Len() != 0 {
		t.Fatalf("expected silent no-op on second ifExists sync, got %q", out.String())
	}
}

func TestRunSyncInteractivePROpensPRAndRestoresBranch(t *testing.T) {
	remoteDir, localDir, cfg := setupTestShareRepo(t)
	mainHeadBefore := runGit(t, remoteDir, "rev-parse", "main")

	var gotRepo, gotBranch, gotTitle, gotBody string
	var out bytes.Buffer
	changed, err := runSync(cfg, syncOptions{
		IfExists:    true,
		Interactive: true,
		In:          strings.NewReader("p\n"),
		Out:         &out,
		CreatePR: func(_, fullRepo, headBranch, title, body string) (string, error) {
			gotRepo = fullRepo
			gotBranch = headBranch
			gotTitle = title
			gotBody = body
			return "https://github.com/yuler/share/pull/42", nil
		},
	})
	if err != nil {
		t.Fatalf("runSync PR failed: %v", err)
	}
	if !changed {
		t.Fatalf("expected changed=true for PR mode")
	}
	if gotRepo != "yuler/share" {
		t.Fatalf("PR repo = %q, want yuler/share", gotRepo)
	}
	if !strings.HasPrefix(gotBranch, "chore/sync-templates-") {
		t.Fatalf("PR branch = %q, want chore/sync-templates-*", gotBranch)
	}
	if !strings.HasPrefix(gotTitle, "✨ [templates] Sync templates and assets") {
		t.Fatalf("PR title = %q", gotTitle)
	}
	if !strings.Contains(gotBody, "assets/share.js") || !strings.Contains(gotBody, "templates/note/index.html") {
		t.Fatalf("PR body missing expected files: %q", gotBody)
	}
	if !strings.Contains(out.String(), "https://github.com/yuler/share/pull/42") {
		t.Fatalf("expected PR URL in output, got %q", out.String())
	}

	// Local repo must be restored to main and remote main must be untouched.
	if cur := runGit(t, localDir, "rev-parse", "--abbrev-ref", "HEAD"); cur != "main" {
		t.Fatalf("local branch = %q, want main", cur)
	}
	if mainHeadAfter := runGit(t, remoteDir, "rev-parse", "main"); mainHeadAfter != mainHeadBefore {
		t.Fatalf("remote main should not change in PR mode")
	}
	if branchMsg := runGit(t, remoteDir, "log", "-1", "--pretty=%s", gotBranch); branchMsg != gotTitle {
		t.Fatalf("remote PR branch commit = %q, want %q", branchMsg, gotTitle)
	}
}

func TestRunSyncAbortsOnDirtyTargetPaths(t *testing.T) {
	_, localDir, cfg := setupTestShareRepo(t)
	if err := os.WriteFile(filepath.Join(localDir, "assets", "share.js"), []byte("// uncommitted local edit"), 0644); err != nil {
		t.Fatal(err)
	}

	var out bytes.Buffer
	_, err := runSync(cfg, syncOptions{
		IfExists: true,
		Yes:      true,
		Out:      &out,
	})
	if err == nil {
		t.Fatalf("expected error when assets/share.js has uncommitted changes")
	}
	if !strings.Contains(err.Error(), "uncommitted") && !strings.Contains(err.Error(), "git pull failed") {
		t.Fatalf("unexpected error: %v", err)
	}
}
