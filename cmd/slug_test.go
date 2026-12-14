package cmd

import "testing"

func TestValidateSlug(t *testing.T) {
	valid := []string{
		"hello",
		"hello-world",
		"2026-12-14-security-hardening",
		"Go123-Test",
	}
	for _, s := range valid {
		if err := validateSlug(s); err != nil {
			t.Errorf("validateSlug(%q) unexpected error: %v", s, err)
		}
	}

	invalid := []string{
		"",
		".",
		"..",
		"../escape",
		"../../etc/passwd",
		"a/b",
		`a\b`,
		"-leading",
		"--option",
		"trailing-",
		"double--dash",
		"has space",
	}
	for _, s := range invalid {
		if err := validateSlug(s); err == nil {
			t.Errorf("validateSlug(%q) expected error, got nil", s)
		}
	}
}
