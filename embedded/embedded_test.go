package embedded

import (
	"io/fs"
	"strings"
	"testing"
)

func TestTemplatesIncludeNoReferrerMeta(t *testing.T) {
	const want = `<meta name="referrer" content="no-referrer">`
	templates := []string{
		"templates/chat/index.html",
		"templates/code/index.html",
		"templates/media/index.html",
		"templates/note/index.html",
		"site/index.html",
		"site/404.html",
	}
	for _, p := range templates {
		data, err := fs.ReadFile(Content, p)
		if err != nil {
			t.Fatalf("read %s: %v", p, err)
		}
		if !strings.Contains(string(data), want) {
			t.Errorf("%s missing %s", p, want)
		}
	}
}

func TestRenderSiteIndex(t *testing.T) {
	withOwner, err := RenderSiteIndex("alice")
	if err != nil {
		t.Fatalf("RenderSiteIndex(alice): %v", err)
	}
	got := string(withOwner)
	for _, want := range []string{
		`<meta name="robots" content="noindex, nofollow">`,
		`<meta name="referrer" content="no-referrer">`,
		`<link rel="stylesheet" href="assets/share.css">`,
		`<h1>share</h1>`,
		`Nothing to browse here — shares are only reachable by link.`,
		`<a href="https://github.com/alice">@alice</a>`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("RenderSiteIndex(alice) missing %q\ngot:\n%s", want, got)
		}
	}

	withoutOwner, err := RenderSiteIndex("")
	if err != nil {
		t.Fatalf("RenderSiteIndex empty: %v", err)
	}
	if !strings.Contains(string(withoutOwner), `shared via <a href="https://github.com/yuler/gh-share">gh-share</a>`) {
		t.Errorf("RenderSiteIndex empty missing fallback footer:\n%s", string(withoutOwner))
	}
}

func TestRenderSite404(t *testing.T) {
	projectHTML, err := RenderSite404("/my-notes/assets/share.css")
	if err != nil {
		t.Fatalf("RenderSite404 project: %v", err)
	}
	got := string(projectHTML)
	for _, want := range []string{
		`<meta name="robots" content="noindex, nofollow">`,
		`<meta name="referrer" content="no-referrer">`,
		`href="/my-notes/assets/share.css"`,
		`onerror="if(!this.dataset.fb){this.dataset.fb=1;this.href='/assets/share.css'}"`,
		`<h1>404</h1>`,
		`This share doesn't exist`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("RenderSite404 project missing %q\ngot:\n%s", want, got)
		}
	}
	if strings.Contains(got, "/share/assets/share.css") {
		t.Errorf("RenderSite404 must not hardcode /share/ path:\n%s", got)
	}

	rootHTML, err := RenderSite404("")
	if err != nil {
		t.Fatalf("RenderSite404 empty: %v", err)
	}
	if !strings.Contains(string(rootHTML), `href="/assets/share.css"`) {
		t.Errorf("RenderSite404 empty should default to /assets/share.css:\n%s", string(rootHTML))
	}
}

func TestSiteSecretScanWorkflow(t *testing.T) {
	data, err := SiteSecretScanWorkflow()
	if err != nil {
		t.Fatalf("SiteSecretScanWorkflow: %v", err)
	}
	got := string(data)
	for _, want := range []string{
		"gitleaks/gitleaks-action@v2",
		"fetch-depth: 0",
		"GITHUB_TOKEN",
		"push:",
		"pull_request:",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("secret-scan.yml missing %q", want)
		}
	}
}

func TestPrivateUnlockSubmitAssets(t *testing.T) {
	js, err := fs.ReadFile(Content, "assets/share.js")
	if err != nil {
		t.Fatalf("read share.js: %v", err)
	}
	for _, want := range []string{
		`field.className = "private-field"`,
		`input.enterKeyHint = "go"`,
		`submit.type = "submit"`,
		`submit.className = "private-submit"`,
		`submit.setAttribute("aria-label", "Unlock")`,
	} {
		if !strings.Contains(string(js), want) {
			t.Errorf("share.js missing %q", want)
		}
	}

	css, err := fs.ReadFile(Content, "assets/share.css")
	if err != nil {
		t.Fatalf("read share.css: %v", err)
	}
	for _, want := range []string{
		`.private-field`,
		`.private-field .private-input`,
		`.private-submit`,
		`.private-submit:disabled`,
	} {
		if !strings.Contains(string(css), want) {
			t.Errorf("share.css missing %q", want)
		}
	}
}
