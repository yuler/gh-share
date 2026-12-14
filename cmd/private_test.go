package cmd

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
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
	if strings.Contains(string(rawHTML), "Launch codes are 42") {
		t.Fatalf("plaintext leaked into encrypted HTML")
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

	// 3. Append to private share — must preserve DEK and append decrypted content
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
	if strings.Contains(string(rawHTML2), "Second secret") {
		t.Fatalf("appended plaintext leaked into encrypted HTML")
	}
	env2, ok, err := pages.ParseEncryptedEnvelope(string(rawHTML2))
	if err != nil || !ok {
		t.Fatalf("expected post to stay private after append")
	}
	decrypted2, err := crypto.DecryptEnvelope(env2, dek1)
	if err != nil {
		t.Fatalf("original DEK must still decrypt after append: %v", err)
	}
	if !strings.Contains(string(decrypted2), "Launch codes are 42") || !strings.Contains(string(decrypted2), "Second secret") {
		t.Fatalf("decrypted body missing expected sections: %s", string(decrypted2))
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

	// 5. Convert private share to public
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
	if !strings.Contains(string(pubHTML), "Launch codes are 42") || !strings.Contains(string(pubHTML), "Second secret") {
		t.Fatalf("public HTML missing decrypted content")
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
	if _, err := os.Stat(filepath.Join(postDir, "diagram.png.enc")); err != nil {
		t.Fatalf("expected encrypted diagram.png.enc: %v", err)
	}

	// Make public -> decrypts diagram.png.enc back to diagram.png
	if err := runUpdateShared(updateRunnerOptions{
		slugInput:  postSlug,
		makePublic: true,
		draft:      true,
	}); err != nil {
		t.Fatalf("make public media failed: %v", err)
	}

	gotPNG, err := os.ReadFile(filepath.Join(postDir, "diagram.png"))
	if err != nil || !bytes.Equal(gotPNG, rawPNG) {
		t.Fatalf("decrypted diagram.png mismatch: err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(postDir, "diagram.png.enc")); !os.IsNotExist(err) {
		t.Fatalf("expected diagram.png.enc to be removed after --public")
	}
}
