package pages

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/yuler/gh-share/internal/crypto"
)

func TestGenerateRandomSlug(t *testing.T) {
	re := regexp.MustCompile(`^\d{4}-\d{2}-\d{2}-[0-9a-f]{8}$`)
	s1, err := GenerateRandomSlug()
	if err != nil {
		t.Fatalf("GenerateRandomSlug: %v", err)
	}
	s2, err := GenerateRandomSlug()
	if err != nil {
		t.Fatalf("GenerateRandomSlug (2nd): %v", err)
	}
	if !re.MatchString(s1) {
		t.Fatalf("slug %q does not match YYYY-MM-DD-<8-hex>", s1)
	}
	if !re.MatchString(s2) {
		t.Fatalf("slug %q does not match YYYY-MM-DD-<8-hex>", s2)
	}
	if s1 == s2 {
		t.Fatalf("expected two random slugs to differ, both were %q", s1)
	}
}

func TestGenerateRandomMediaFilename(t *testing.T) {
	re := regexp.MustCompile(`^m-[0-9a-f]{16}\.enc$`)
	f1, err := GenerateRandomMediaFilename()
	if err != nil {
		t.Fatalf("GenerateRandomMediaFilename: %v", err)
	}
	f2, err := GenerateRandomMediaFilename()
	if err != nil {
		t.Fatalf("GenerateRandomMediaFilename (2nd): %v", err)
	}
	if !re.MatchString(f1) {
		t.Fatalf("media filename %q does not match m-<16-hex>.enc", f1)
	}
	if f1 == f2 {
		t.Fatalf("expected two random media filenames to differ, both were %q", f1)
	}
}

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
	payloadBytes, err := MarshalPrivatePayload(PrivatePayload{
		Title: "Secret Design",
		Lede:  "Internal notes",
		Tags:  []string{"arch", "draft"},
		Body:  secretBody,
	})
	if err != nil {
		t.Fatal(err)
	}
	env, err := crypto.BuildEnvelope(payloadBytes, dek, "yuler", mk, "")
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

	for _, secret := range []string{"Top secret plan", "Secret Design", "Internal notes", ">arch<", ">draft<"} {
		if strings.Contains(doc, secret) {
			t.Fatalf("plaintext %q leaked into private HTML", secret)
		}
	}
	for _, metaTag := range []string{`name="description"`, `property="og:title"`, `property="og:description"`} {
		if strings.Contains(doc, metaTag) {
			t.Fatalf("private HTML must omit %s meta tag", metaTag)
		}
	}
	if !strings.Contains(doc, `<title>Private Share</title>`) || !strings.Contains(doc, `<h1>Private Share</h1>`) {
		t.Fatalf("expected generic Private Share placeholder in outer HTML")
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
	if meta.Title != PrivatePlaceholderTitle || meta.Theme != "dark" || meta.Lede != "" || len(meta.Tags) != 0 {
		t.Fatalf("unexpected outer meta: %+v", meta)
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
	payload, structured := ParsePrivatePayload(decrypted)
	if !structured {
		t.Fatalf("expected structured PrivatePayload")
	}
	if payload.Version != PrivatePayloadVersion || payload.Title != "Secret Design" || payload.Lede != "Internal notes" {
		t.Fatalf("unexpected decrypted payload metadata: %+v", payload)
	}
	if len(payload.Tags) != 2 || payload.Tags[0] != "arch" || payload.Tags[1] != "draft" {
		t.Fatalf("unexpected decrypted payload tags: %v", payload.Tags)
	}
	if payload.Body != secretBody {
		t.Fatalf("decrypted body mismatch: got %q, want %q", payload.Body, secretBody)
	}
}

func TestParsePrivatePayloadLegacyRawHTML(t *testing.T) {
	legacyHTML := `<p>Legacy private body</p>`
	payload, structured := ParsePrivatePayload([]byte(legacyHTML))
	if structured {
		t.Fatalf("expected legacy HTML not to be detected as structured payload")
	}
	if payload.Body != legacyHTML {
		t.Fatalf("got body %q, want %q", payload.Body, legacyHTML)
	}

	nonPayloadJSON := `{"not_a_payload": true}`
	payload2, structured2 := ParsePrivatePayload([]byte(nonPayloadJSON))
	if structured2 {
		t.Fatalf("expected JSON without body string not to be detected as structured payload")
	}
	if payload2.Body != nonPayloadJSON {
		t.Fatalf("got body %q, want %q", payload2.Body, nonPayloadJSON)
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

func TestDecryptMediaFilesInDirRandomFilenameDerivesExtension(t *testing.T) {
	dir := t.TempDir()
	dek, err := crypto.GenerateDEK()
	if err != nil {
		t.Fatal(err)
	}
	rawPNG := []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a, 7, 8, 9}
	encPNG, err := crypto.EncryptMedia(dek, rawPNG)
	if err != nil {
		t.Fatal(err)
	}
	encName := "m-0123456789abcdef.enc"
	if err := os.WriteFile(filepath.Join(dir, encName), encPNG, 0644); err != nil {
		t.Fatal(err)
	}

	body := BuildPrivateMediaHTML("./"+encName, "image/png", "Secret Shot")
	publicBody, err := DecryptMediaFilesInDir(dir, body, dek)
	if err != nil {
		t.Fatalf("DecryptMediaFilesInDir: %v", err)
	}
	if !strings.Contains(publicBody, `src="./m-0123456789abcdef.png"`) || strings.Contains(publicBody, "data-enc-src") {
		t.Fatalf("unexpected public body: %s", publicBody)
	}
	if _, err := os.Stat(filepath.Join(dir, encName)); !os.IsNotExist(err) {
		t.Fatalf("expected %s to be removed", encName)
	}
	got, err := os.ReadFile(filepath.Join(dir, "m-0123456789abcdef.png"))
	if err != nil || !bytes.Equal(got, rawPNG) {
		t.Fatalf("decrypted m-0123456789abcdef.png mismatch: err=%v", err)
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

func TestListSharesWithMasterKey(t *testing.T) {
	repoDir := t.TempDir()
	mk, err := crypto.DeriveMasterKey("list-master-pass", "yuler")
	if err != nil {
		t.Fatal(err)
	}
	wrongMK, err := crypto.DeriveMasterKey("wrong-master-pass", "yuler")
	if err != nil {
		t.Fatal(err)
	}
	dek1, err := crypto.GenerateDEK()
	if err != nil {
		t.Fatal(err)
	}
	dek2, err := crypto.GenerateDEK()
	if err != nil {
		t.Fatal(err)
	}

	// 1. Private share with master slot
	p1, err := MarshalPrivatePayload(PrivatePayload{
		Title: "Secret Roadmap",
		Lede:  "Q4 confidential",
		Tags:  []string{"roadmap"},
		Body:  "<p>hidden</p>",
	})
	if err != nil {
		t.Fatal(err)
	}
	env1, err := crypto.BuildEnvelope(p1, dek1, "yuler", mk, "")
	if err != nil {
		t.Fatal(err)
	}
	doc1, err := BuildPrivateHTML(CreateOptions{Date: "2026-12-14"}, "https://yuler.github.io/share/", env1)
	if err != nil {
		t.Fatal(err)
	}
	slug1 := "2026-12-14-aaaaaaaa"
	if err := os.MkdirAll(filepath.Join(repoDir, "s", slug1), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repoDir, "s", slug1, "index.html"), []byte(doc1), 0644); err != nil {
		t.Fatal(err)
	}

	// 2. Password-only private share (no master slot)
	p2, err := MarshalPrivatePayload(PrivatePayload{
		Title: "Password Only Secret",
		Body:  "<p>pw only</p>",
	})
	if err != nil {
		t.Fatal(err)
	}
	env2, err := crypto.BuildEnvelope(p2, dek2, "yuler", nil, "post-pass")
	if err != nil {
		t.Fatal(err)
	}
	doc2, err := BuildPrivateHTML(CreateOptions{Date: "2026-12-13"}, "https://yuler.github.io/share/", env2)
	if err != nil {
		t.Fatal(err)
	}
	slug2 := "2026-12-13-bbbbbbbb"
	if err := os.MkdirAll(filepath.Join(repoDir, "s", slug2), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repoDir, "s", slug2, "index.html"), []byte(doc2), 0644); err != nil {
		t.Fatal(err)
	}

	// With valid master key: slug1 decrypts title & lede; slug2 falls back to Private Share
	items, err := ListSharesWithMasterKey(repoDir, "https://yuler.github.io/share/", mk)
	if err != nil {
		t.Fatalf("ListSharesWithMasterKey: %v", err)
	}
	if len(items) != 2 {
		t.Fatalf("expected 2 shares, got %d", len(items))
	}
	if items[0].Slug != slug1 || items[0].Title != "Secret Roadmap" || items[0].Lede != "Q4 confidential" {
		t.Fatalf("expected decrypted title/lede for %s, got %+v", slug1, items[0])
	}
	if items[1].Slug != slug2 || items[1].Title != PrivatePlaceholderTitle || !items[1].PasswordProtected {
		t.Fatalf("expected fallback placeholder for password-only %s, got %+v", slug2, items[1])
	}

	// With nil or wrong master key: both fall back cleanly to Private Share
	for _, key := range [][]byte{nil, wrongMK} {
		fallbackItems, err := ListSharesWithMasterKey(repoDir, "https://yuler.github.io/share/", key)
		if err != nil {
			t.Fatalf("ListSharesWithMasterKey fallback: %v", err)
		}
		if fallbackItems[0].Title != PrivatePlaceholderTitle {
			t.Fatalf("expected fallback title %q, got %q", PrivatePlaceholderTitle, fallbackItems[0].Title)
		}
	}
}
