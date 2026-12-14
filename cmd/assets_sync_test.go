package cmd

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSyncPrivateAssets(t *testing.T) {
	dir := t.TempDir()

	changed, err := syncPrivateAssets(dir)
	if err != nil || !changed {
		t.Fatalf("first sync: changed=%v err=%v, want changed", changed, err)
	}

	changed, err = syncPrivateAssets(dir)
	if err != nil || changed {
		t.Fatalf("second sync: changed=%v err=%v, want unchanged", changed, err)
	}

	// A stale copy that already mentions the envelope must still be refreshed.
	js := filepath.Join(dir, "assets", "share.js")
	if err := os.WriteFile(js, []byte("// old gh-share-encrypted support"), 0644); err != nil {
		t.Fatal(err)
	}
	changed, err = syncPrivateAssets(dir)
	if err != nil || !changed {
		t.Fatalf("stale sync: changed=%v err=%v, want changed", changed, err)
	}
}

func TestCommitPaths(t *testing.T) {
	if got := commitPaths("a", false); len(got) != 1 {
		t.Fatalf("public post paths = %v", got)
	}
	got := commitPaths("a", true)
	if len(got) != 2 || got[1] != "assets" {
		t.Fatalf("private post must stage assets, got %v", got)
	}
}
