package embedded

import (
	"bytes"
	"html/template"
	"io/fs"
	"strings"
)

// RenderSiteIndex renders the share repository root index.html for the given GitHub owner.
func RenderSiteIndex(owner string) ([]byte, error) {
	tmpl, err := template.ParseFS(Content, "site/index.html")
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	err = tmpl.Execute(&buf, struct {
		Owner string
	}{
		Owner: strings.TrimSpace(owner),
	})
	if err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// RenderSite404 renders the share repository 404.html with the computed stylesheet href.
func RenderSite404(cssHref string) ([]byte, error) {
	if strings.TrimSpace(cssHref) == "" {
		cssHref = "/assets/share.css"
	}
	tmpl, err := template.ParseFS(Content, "site/404.html")
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	err = tmpl.Execute(&buf, struct {
		CSSHref string
	}{
		CSSHref: cssHref,
	})
	if err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// SiteSecretScanWorkflow returns the embedded gitleaks GitHub Actions workflow template.
func SiteSecretScanWorkflow() ([]byte, error) {
	return fs.ReadFile(Content, "site/workflows/secret-scan.yml")
}
