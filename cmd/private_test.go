package cmd

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/yuler/gh-share/internal/crypto"
	"github.com/yuler/gh-share/internal/pages"
)

func initTempShareRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	cmd := exec.Command("git", "init", dir)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git init failed: %s (%v)", string(out), err)
	}
	return dir
}

func initTempShareRepoWithRemote(t *testing.T) string {
	t.Helper()
	remote := t.TempDir()
	if out, err := exec.Command("git", "init", "--bare", remote).CombinedOutput(); err != nil {
		t.Fatalf("git init --bare failed: %s (%v)", string(out), err)
	}
	dir := initTempShareRepo(t)
	for _, args := range [][]string{
		{"config", "user.name", "Test User"},
		{"config", "user.email", "test@example.com"},
		{"remote", "add", "origin", remote},
	} {
		c := exec.Command("git", append([]string{"-C", dir}, args...)...)
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %s (%v)", args, string(out), err)
		}
	}
	// Create initial commit so git pull / push work cleanly
	readme := filepath.Join(dir, "README.md")
	if err := os.WriteFile(readme, []byte("# share\n"), 0644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"add", "README.md"},
		{"commit", "-m", "init"},
		{"push", "-u", "origin", "HEAD"},
	} {
		c := exec.Command("git", append([]string{"-C", dir}, args...)...)
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %s (%v)", args, string(out), err)
		}
	}
	return dir
}

func TestPrivatePostAppendPublicAndGuard(t *testing.T) {
	repoDir := initTempShareRepo(t)
	cfgDir := t.TempDir()
	t.Setenv("GH_SHARE_CONFIG_DIR", cfgDir)
	t.Setenv("GH_SHARE_MASTER_PASSWORD", "")

	// Save & restore global flags
	origRepo, origDir := repoFlag, dirFlag
	t.Cleanup(func() {
		repoFlag, dirFlag = origRepo, origDir
		postTitle, postSlug, postType, postTheme, postLede, postLang = "", "", "", "", "", ""
		postTags = nil
		postOpen, postCopy, postDraft, postPrivate = false, false, false, false
		postPassword = ""
		privateInitPassword, rotateNewPassword = "", ""
		privateInitYes = false
		rotateMasterDraftFlag = false
	})

	repoFlag = "yuler/share"
	dirFlag = repoDir

	// 1. Initialize MasterKey
	privateInitPassword = "my-master-secret"
	if err := privateInitCmd.RunE(privateInitCmd, nil); err != nil {
		t.Fatalf("private init failed: %v", err)
	}

	// 1b. Re-init without --yes in non-TTY must refuse
	if err := privateInitCmd.RunE(privateInitCmd, nil); err == nil {
		t.Fatalf("expected re-init to be refused without --yes")
	}
	privateInitYes = true
	if err := privateInitCmd.RunE(privateInitCmd, nil); err != nil {
		t.Fatalf("re-init with --yes failed: %v", err)
	}

	// 2. Post a private note in draft mode
	postTitle = "Secret Plan"
	postLede = "Eyes only summary"
	postTags = []string{"classified", "alpha"}
	postSlug = "2026-12-14-secret-plan"
	postType = "note"
	postDraft = true
	postPrivate = true
	if err := postCmd.RunE(postCmd, []string{"# Confidential\n\nLaunch codes are 42."}); err != nil {
		t.Fatalf("post --private failed: %v", err)
	}

	indexPath := filepath.Join(repoDir, "s", postSlug, "index.html")
	rawHTML, err := os.ReadFile(indexPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"Launch codes are 42", "Secret Plan", "Eyes only summary", "classified", "alpha"} {
		if strings.Contains(string(rawHTML), secret) {
			t.Fatalf("plaintext %q leaked into encrypted HTML", secret)
		}
	}

	// Verify assets/share.js was synced
	jsBytes, err := os.ReadFile(filepath.Join(repoDir, "assets", "share.js"))
	if err != nil || !strings.Contains(string(jsBytes), "gh-share-encrypted") {
		t.Fatalf("expected share.js to be synced with private decryption support")
	}

	// Capture original DEK
	env1, ok, err := pages.ParseEncryptedEnvelope(string(rawHTML))
	if err != nil || !ok {
		t.Fatalf("ParseEncryptedEnvelope failed: ok=%v err=%v", ok, err)
	}
	mk, err := crypto.LoadMasterKey("yuler")
	if err != nil {
		t.Fatal(err)
	}
	dek1, err := crypto.UnwrapDEKWithMaster(env1, mk)
	if err != nil {
		t.Fatal(err)
	}

	// 3. Append to private share — must preserve DEK, encrypted metadata, and append decrypted content
	err = runUpdateShared(updateRunnerOptions{
		slugInput:    postSlug,
		contentInput: "## Addendum\n\nSecond secret.",
		hasContent:   true,
		isAppend:     true,
		draft:        true,
	})
	if err != nil {
		t.Fatalf("append to private share failed: %v", err)
	}

	rawHTML2, err := os.ReadFile(indexPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"Second secret", "Secret Plan", "Eyes only summary", "classified"} {
		if strings.Contains(string(rawHTML2), secret) {
			t.Fatalf("plaintext %q leaked into encrypted HTML after append", secret)
		}
	}
	env2, ok, err := pages.ParseEncryptedEnvelope(string(rawHTML2))
	if err != nil || !ok {
		t.Fatalf("expected post to stay private after append")
	}
	decrypted2, err := crypto.DecryptEnvelope(env2, dek1)
	if err != nil {
		t.Fatalf("original DEK must still decrypt after append: %v", err)
	}
	payload2, structured2 := pages.ParsePrivatePayload(decrypted2)
	if !structured2 {
		t.Fatalf("expected structured payload after append")
	}
	if payload2.Title != "Secret Plan" || payload2.Lede != "Eyes only summary" || len(payload2.Tags) != 2 {
		t.Fatalf("encrypted metadata not preserved after append: %+v", payload2)
	}
	if !strings.Contains(payload2.Body, "Launch codes are 42") || !strings.Contains(payload2.Body, "Second secret") {
		t.Fatalf("decrypted body missing expected sections: %s", payload2.Body)
	}

	// 4. Rotate master key — old master fails, new master recovers same DEK
	rotateNewPassword = "new-master-secret"
	rotateMasterDraftFlag = true
	if err := privateRotateMasterCmd.RunE(privateRotateMasterCmd, nil); err != nil {
		t.Fatalf("rotate-master failed: %v", err)
	}
	rawHTMLRot, _ := os.ReadFile(indexPath)
	envRot, _, _ := pages.ParseEncryptedEnvelope(string(rawHTMLRot))
	if _, err := crypto.UnwrapDEKWithMaster(envRot, mk); err == nil {
		t.Fatalf("expected old master key to fail after rotation")
	}
	newMK, _ := crypto.LoadMasterKey("yuler")
	dekRot, err := crypto.UnwrapDEKWithMaster(envRot, newMK)
	if err != nil || !bytes.Equal(dekRot, dek1) {
		t.Fatalf("expected new master key to unwrap identical DEK")
	}

	// 5. Convert private share to public — restores real title, lede, tags, and content
	err = runUpdateShared(updateRunnerOptions{
		slugInput:  postSlug,
		makePublic: true,
		draft:      true,
	})
	if err != nil {
		t.Fatalf("update --public failed: %v", err)
	}
	pubHTML, _ := os.ReadFile(indexPath)
	if pages.IsPrivate(string(pubHTML)) {
		t.Fatalf("expected share to be public after --public")
	}
	for _, want := range []string{"<title>Secret Plan</title>", "Eyes only summary", `<span class="tag">classified</span>`, `<span class="tag">alpha</span>`, "Launch codes are 42", "Second secret"} {
		if !strings.Contains(string(pubHTML), want) {
			t.Fatalf("public HTML missing %q", want)
		}
	}

	// 6. Attempt to convert public share back to private — must be rejected
	err = runUpdateShared(updateRunnerOptions{
		slugInput:   postSlug,
		makePrivate: true,
		draft:       true,
	})
	if err == nil || !strings.Contains(err.Error(), "Git history") {
		t.Fatalf("expected public->private guard error, got: %v", err)
	}
}

func TestPrivateDefaultRandomSlug(t *testing.T) {
	repoDir := initTempShareRepo(t)
	cfgDir := t.TempDir()
	t.Setenv("GH_SHARE_CONFIG_DIR", cfgDir)
	t.Setenv("GH_SHARE_MASTER_PASSWORD", "slug-master-pass")

	origRepo, origDir := repoFlag, dirFlag
	t.Cleanup(func() {
		repoFlag, dirFlag = origRepo, origDir
		postTitle, postSlug, postType, postTheme, postLede, postLang = "", "", "", "", "", ""
		postTags = nil
		postOpen, postCopy, postDraft, postPrivate = false, false, false, false
		postPassword = ""
	})

	repoFlag = "yuler/share"
	dirFlag = repoDir

	postTitle = "Super Secret Project Phoenix"
	postSlug = ""
	postType = "note"
	postDraft = true
	postPrivate = true
	if err := postCmd.RunE(postCmd, []string{"Top secret body"}); err != nil {
		t.Fatalf("post --private failed: %v", err)
	}

	entries, err := os.ReadDir(filepath.Join(repoDir, "s"))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("expected 1 share directory, got %d", len(entries))
	}
	slug := entries[0].Name()
	re := regexp.MustCompile(`^\d{4}-\d{2}-\d{2}-[0-9a-f]{8}$`)
	if !re.MatchString(slug) {
		t.Fatalf("expected random slug YYYY-MM-DD-<8-hex>, got %q", slug)
	}
	if strings.Contains(strings.ToLower(slug), "phoenix") || strings.Contains(strings.ToLower(slug), "secret") {
		t.Fatalf("random slug %q leaked title words", slug)
	}
}

func TestPrivateMediaPostAndMakePublic(t *testing.T) {
	repoDir := initTempShareRepo(t)
	cfgDir := t.TempDir()
	t.Setenv("GH_SHARE_CONFIG_DIR", cfgDir)
	t.Setenv("GH_SHARE_MASTER_PASSWORD", "media-master-pass")

	origRepo, origDir := repoFlag, dirFlag
	t.Cleanup(func() {
		repoFlag, dirFlag = origRepo, origDir
		postTitle, postSlug, postType, postTheme, postLede, postLang = "", "", "", "", "", ""
		postTags = nil
		postOpen, postCopy, postDraft, postPrivate = false, false, false, false
		postPassword = ""
	})

	repoFlag = "yuler/share"
	dirFlag = repoDir

	srcPNG := filepath.Join(t.TempDir(), "diagram.png")
	rawPNG := []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a, 10, 20, 30, 40}
	if err := os.WriteFile(srcPNG, rawPNG, 0644); err != nil {
		t.Fatal(err)
	}

	postTitle = "Private Diagram"
	postSlug = "2026-12-14-private-diagram"
	postType = "media"
	postDraft = true
	postPrivate = true
	if err := postCmd.RunE(postCmd, []string{srcPNG}); err != nil {
		t.Fatalf("post --private media failed: %v", err)
	}

	postDir := filepath.Join(repoDir, "s", postSlug)
	if _, err := os.Stat(filepath.Join(postDir, "diagram.png")); !os.IsNotExist(err) {
		t.Fatalf("plaintext diagram.png should not exist in private share dir")
	}
	if _, err := os.Stat(filepath.Join(postDir, "diagram.png.enc")); !os.IsNotExist(err) {
		t.Fatalf("original filename diagram.png.enc should not be leaked in private share dir")
	}

	// Find the random m-<16-hex>.enc file
	entries, err := os.ReadDir(postDir)
	if err != nil {
		t.Fatal(err)
	}
	encRe := regexp.MustCompile(`^m-[0-9a-f]{16}\.enc$`)
	var encFile string
	for _, e := range entries {
		if encRe.MatchString(e.Name()) {
			encFile = e.Name()
		}
	}
	if encFile == "" {
		t.Fatalf("expected random m-<16-hex>.enc media file in %s", postDir)
	}

	// Make public -> decrypts m-<hex>.enc to m-<hex>.png
	if err := runUpdateShared(updateRunnerOptions{
		slugInput:  postSlug,
		makePublic: true,
		draft:      true,
	}); err != nil {
		t.Fatalf("make public media failed: %v", err)
	}

	expectedPlain := strings.TrimSuffix(encFile, ".enc") + ".png"
	gotPNG, err := os.ReadFile(filepath.Join(postDir, expectedPlain))
	if err != nil || !bytes.Equal(gotPNG, rawPNG) {
		t.Fatalf("decrypted %s mismatch: err=%v", expectedPlain, err)
	}
	if _, err := os.Stat(filepath.Join(postDir, encFile)); !os.IsNotExist(err) {
		t.Fatalf("expected %s to be removed after --public", encFile)
	}
}

func TestPrivateCommitMessagesRedacted(t *testing.T) {
	repoDir := initTempShareRepoWithRemote(t)
	cfgDir := t.TempDir()
	t.Setenv("GH_SHARE_CONFIG_DIR", cfgDir)
	t.Setenv("GH_SHARE_MASTER_PASSWORD", "commit-master-pass")

	origRepo, origDir := repoFlag, dirFlag
	t.Cleanup(func() {
		repoFlag, dirFlag = origRepo, origDir
		postTitle, postSlug, postType, postTheme, postLede, postLang = "", "", "", "", "", ""
		postTags = nil
		postOpen, postCopy, postDraft, postPrivate = false, false, false, false
		postPassword = ""
	})

	repoFlag = "yuler/share"
	dirFlag = repoDir

	secretTitle := "TopSecretMergerDeal"
	postTitle = secretTitle
	postSlug = "2026-12-14-aabbccdd"
	postType = "note"
	postDraft = false
	postPrivate = true
	if err := postCmd.RunE(postCmd, []string{"Confidential details"}); err != nil {
		t.Fatalf("post --private failed: %v", err)
	}

	if err := runUpdateShared(updateRunnerOptions{
		slugInput:    postSlug,
		contentInput: "Updated confidential details",
		hasContent:   true,
		draft:        false,
	}); err != nil {
		t.Fatalf("update private failed: %v", err)
	}

	if err := runUpdateShared(updateRunnerOptions{
		slugInput:    postSlug,
		contentInput: "Appended confidential details",
		hasContent:   true,
		isAppend:     true,
		draft:        false,
	}); err != nil {
		t.Fatalf("append private failed: %v", err)
	}

	out, err := exec.Command("git", "-C", repoDir, "log", "-n", "3", "--format=%s").CombinedOutput()
	if err != nil {
		t.Fatalf("git log failed: %s (%v)", string(out), err)
	}
	logStr := string(out)
	if strings.Contains(logStr, secretTitle) {
		t.Fatalf("secret title leaked into git commit history:\n%s", logStr)
	}
	lines := strings.Split(strings.TrimSpace(logStr), "\n")
	want := []string{
		"🔒 share: append private post",
		"🔒 share: update private post",
		"🔒 share: private post",
	}
	if len(lines) != len(want) {
		t.Fatalf("unexpected commit count: got %v, want %v", lines, want)
	}
	for i := range want {
		if lines[i] != want[i] {
			t.Errorf("commit[%d] = %q, want %q", i, lines[i], want[i])
		}
	}
}
