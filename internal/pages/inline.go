package pages

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var (
	localCSSReg = regexp.MustCompile(`<link\s+[^>]*?rel=["']stylesheet["'][^>]*?href=["'](\.{0,2}/?[^"':]+\.css)["'][^>]*?/?>|<link\s+[^>]*?href=["'](\.{0,2}/?[^"':]+\.css)["'][^>]*?rel=["']stylesheet["'][^>]*?/?>`)
	localJSReg  = regexp.MustCompile(`<script\s+[^>]*?src=["'](\.{0,2}/?[^"':]+\.js)["'][^>]*?>\s*</script>`)
)

// InlineLocalAssets replaces local `<link rel="stylesheet" href="./x.css">` and
// `<script src="./x.js"></script>` tags with inline <style>/<script> blocks, reading
// files relative to baseDir. References that are absolute URLs, outside baseDir, or
// missing are left untouched. This turns a multi-file static page into one HTML document.
func InlineLocalAssets(html, baseDir string) string {
	read := func(rel string) (string, bool) {
		full := filepath.Join(baseDir, filepath.FromSlash(rel))
		if r, err := filepath.Rel(baseDir, full); err != nil || strings.HasPrefix(r, "..") {
			return "", false
		}
		data, err := os.ReadFile(full)
		if err != nil {
			return "", false
		}
		return string(data), true
	}

	html = localCSSReg.ReplaceAllStringFunc(html, func(tag string) string {
		m := localCSSReg.FindStringSubmatch(tag)
		rel := m[1]
		if rel == "" {
			rel = m[2]
		}
		css, ok := read(rel)
		if !ok {
			return tag
		}
		return "<style>\n" + strings.ReplaceAll(css, "</style", `<\/style`) + "\n</style>"
	})

	return localJSReg.ReplaceAllStringFunc(html, func(tag string) string {
		m := localJSReg.FindStringSubmatch(tag)
		js, ok := read(m[1])
		if !ok {
			return tag
		}
		return "<script>\n" + strings.ReplaceAll(js, "</script", `<\/script`) + "\n</script>"
	})
}
