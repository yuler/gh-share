package pages

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yuler/gh-share/internal/crypto"
)

func TestBuildAndParsePrivateHTML(t *testing.T) {
	mk, err := crypto.DeriveMasterKey("master-pass", "yuler")
	if err != nil {
		t.Fatal(err)
	}
	dek, err := crypto.GenerateDEK()
	if err != nil {
		t.Fatal(err)
	}
	secretBody := `<p>Top secret plan</p><pre><code class="language-go">fmt.Println("hi")</code></pre>`
	env, err := crypto.BuildEnvelope([]byte(secretBody), dek, "yuler", mk, "")
	if err != nil {
		t.Fatal(err)
	}

	opts := CreateOptions{
		Title: "Secret Design",
		Date:  "2026-12-14",
		Theme: "dark",
		Lede:  "Internal notes",
		Tags:  []string{"arch", "draft"},
	}

	doc, err := BuildPrivateHTML(opts, "https://yuler.github.io/share/", env)
	if err != nil {
		t.Fatalf("BuildPrivateHTML: %v", err)
	}

	if strings.Contains(doc, "Top secret plan") {
		t.Fatalf("plaintext body leaked into private HTML")
	}
	if !strings.Contains(doc, `<meta name="referrer" content="no-referrer">`) {
		t.Fatalf("BuildPrivateHTML missing no-referrer meta tag")
	}
	if !IsPrivate(doc) {
		t.Fatalf("expected IsPrivate to return true")
	}

	meta := ParsePost(doc)
	if !meta.Private {
		t.Fatalf("expected meta.Private = true")
	}
	if meta.Title != "Secret Design" || meta.Theme != "dark" || meta.Lede != "Internal notes" {
		t.Fatalf("unexpected meta: %+v", meta)
	}
	if len(meta.Tags) != 2 || meta.Tags[0] != "arch" || meta.Tags[1] != "draft" {
		t.Fatalf("unexpected tags (should not include private badge): %v", meta.Tags)
	}

	parsedEnv, ok, err := ParseEncryptedEnvelope(doc)
	if err != nil || !ok {
		t.Fatalf("ParseEncryptedEnvelope failed: ok=%v err=%v", ok, err)
	}
	unwrappedDEK, err := crypto.UnwrapDEKWithMaster(parsedEnv, mk)
	if err != nil {
		t.Fatalf("UnwrapDEKWithMaster: %v", err)
	}
	decrypted, err := crypto.DecryptEnvelope(parsedEnv, unwrappedDEK)
	if err != nil {
		t.Fatalf("DecryptEnvelope: %v", err)
	}
	if string(decrypted) != secretBody {
		t.Fatalf("decrypted body mismatch: got %q, want %q", string(decrypted), secretBody)
	}
}

func TestDecryptMediaFilesInDir(t *testing.T) {
	dir := t.TempDir()
	dek, err := crypto.GenerateDEK()
	if err != nil {
		t.Fatal(err)
	}
	rawPNG := []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a, 42, 43}
	encPNG, err := crypto.EncryptMedia(dek, rawPNG)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "shot.png.enc"), encPNG, 0644); err != nil {
		t.Fatal(err)
	}

	body := BuildPrivateMediaHTML("./shot.png.enc", "image/png", "My Shot")
	publicBody, err := DecryptMediaFilesInDir(dir, body, dek)
	if err != nil {
		t.Fatalf("DecryptMediaFilesInDir: %v", err)
	}
	if !strings.Contains(publicBody, `src="./shot.png"`) || strings.Contains(publicBody, "data-enc-src") {
		t.Fatalf("unexpected public body: %s", publicBody)
	}
	if _, err := os.Stat(filepath.Join(dir, "shot.png.enc")); !os.IsNotExist(err) {
		t.Fatalf("expected shot.png.enc to be removed")
	}
	got, err := os.ReadFile(filepath.Join(dir, "shot.png"))
	if err != nil || !bytes.Equal(got, rawPNG) {
		t.Fatalf("decrypted shot.png mismatch: err=%v", err)
	}
}

func TestDecryptMediaFilesInDirRejectsTraversal(t *testing.T) {
	parentDir := t.TempDir()
	shareDir := filepath.Join(parentDir, "share")
	if err := os.MkdirAll(shareDir, 0755); err != nil {
		t.Fatal(err)
	}
	dek, err := crypto.GenerateDEK()
	if err != nil {
		t.Fatal(err)
	}
	enc, err := crypto.EncryptMedia(dek, []byte("secret-outside"))
	if err != nil {
		t.Fatal(err)
	}
	outsideEnc := filepath.Join(parentDir, "outside.png.enc")
	if err := os.WriteFile(outsideEnc, enc, 0644); err != nil {
		t.Fatal(err)
	}

	badAttrs := []string{
		`<img data-enc-src="../outside.png.enc" data-enc-mime="image/png">`,
		`<img data-enc-src="./../outside.png.enc" data-enc-mime="image/png">`,
		`<img data-enc-src="sub/file.png.enc" data-enc-mime="image/png">`,
		`<img data-enc-src="sub\file.png.enc" data-enc-mime="image/png">`,
		`<img data-enc-src="/etc/passwd.enc" data-enc-mime="image/png">`,
		`<img data-enc-src="...enc" data-enc-mime="image/png">`,
	}
	for _, body := range badAttrs {
		if _, err := DecryptMediaFilesInDir(shareDir, body, dek); err == nil {
			t.Errorf("DecryptMediaFilesInDir(%q) expected error, got nil", body)
		}
	}

	// Ensure outside file was neither deleted nor decrypted.
	if _, err := os.Stat(outsideEnc); err != nil {
		t.Fatalf("outside.png.enc should remain untouched: %v", err)
	}
	if _, err := os.Stat(filepath.Join(parentDir, "outside.png")); !os.IsNotExist(err) {
		t.Fatalf("outside.png should not have been created")
	}
}
