package config

import (
	"testing"
)

func TestParseFullRepo(t *testing.T) {
	valid := []struct {
		input string
		owner string
		repo  string
	}{
		{"yuler/share", "yuler", "share"},
		{"my-org/my_repo.github.io", "my-org", "my_repo.github.io"},
		{"a/b", "a", "b"},
	}
	for _, tc := range valid {
		owner, repo, err := ParseFullRepo(tc.input)
		if err != nil {
			t.Errorf("ParseFullRepo(%q) unexpected error: %v", tc.input, err)
			continue
		}
		if owner != tc.owner || repo != tc.repo {
			t.Errorf("ParseFullRepo(%q) = (%q, %q), want (%q, %q)", tc.input, owner, repo, tc.owner, tc.repo)
		}
	}

	invalid := []string{
		"",
		"noslash",
		"a/b/c",
		"/repo",
		"owner/",
		"./share",
		"../share",
		"owner/..",
		"owner/share;id",
		"owner/$(whoami)",
		"owner/`id`",
		"owner/share | cat",
		"owner/share\nrm",
		"owner/share with space",
	}
	for _, input := range invalid {
		if _, _, err := ParseFullRepo(input); err == nil {
			t.Errorf("ParseFullRepo(%q) expected error, got nil", input)
		}
	}
}
