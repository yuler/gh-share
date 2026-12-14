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
