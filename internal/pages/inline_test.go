package pages

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInlineLocalAssets(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "screens"), 0755); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"a.css":           "body{color:red}",
		"screens/home.js": "console.log('</script>')",
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0644); err != nil {
			t.Fatal(err)
		}
	}

	in := `<link rel="stylesheet" href="./a.css" />
<link rel="stylesheet" href="https://cdn.example.com/x.css">
<script src="./screens/home.js"></script>
<script src="./missing.js"></script>
<script src="../outside.js"></script>
<script src="https://cdn.example.com/x.js"></script>`

	out := InlineLocalAssets(in, dir)

	for _, want := range []string{
		"<style>\nbody{color:red}\n</style>",
		`console.log('<\/script>')`,
		`href="https://cdn.example.com/x.css"`,
		`src="./missing.js"`,
		`src="../outside.js"`,
		`src="https://cdn.example.com/x.js"`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q\n%s", want, out)
		}
	}
	if strings.Contains(out, `href="./a.css"`) || strings.Contains(out, `src="./screens/home.js"`) {
		t.Errorf("local references were not inlined\n%s", out)
	}
}
