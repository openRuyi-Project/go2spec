package main

import (
	"os"
	"strings"
	"testing"
)

// The flags that pack rejects together with -combine must be exactly the ones
// the English and Chinese docs list, and the code must really reject them.
func TestCombineFlagRestrictionsMatchDocs(t *testing.T) {
	conflicting := map[string][]string{
		"git_revision":         {"-git_revision", "v1.0.0"},
		"force_prerelease":     {"-force_prerelease"},
		"list":                 {"-list", "packages.go.mod"},
		"program_package_name": {"-program_package_name", "x"},
		"allow_unknown_hoster": {"-allow_unknown_hoster"},
		"provides":             {"-provides", "example.org/x"},
		"repo_url":             {"-repo_url", "https://example.org/x"},
		"conflicts":            {"-conflicts", "go-example-x"},
	}
	for name, flagArgs := range conflicting {
		args := append([]string{"-combine", "example.org/sdk"}, flagArgs...)
		if code := mainPack(args, func() {}); code != 1 {
			t.Errorf("mainPack(%v) = %d, want 1: -%s must be rejected with -combine", args, code, name)
		}
	}
	if code := mainPack([]string{"-combine", "example.org/sdk", "-type", "program"}, func() {}); code != 1 {
		t.Errorf("-combine with -type program = %d, want 1", code)
	}

	for _, doc := range []string{"docs/en/pack.en.md", "docs/zh/pack.zh.md"} {
		data, err := os.ReadFile(doc)
		if err != nil {
			t.Fatal(err)
		}
		text := string(data)
		for name := range conflicting {
			if !strings.Contains(text, "`-"+name+"`") {
				t.Errorf("%s does not mention -%s in the -combine restrictions", doc, name)
			}
		}
		// Both docs carry the same replace scope: canonical fixed versions,
		// local path replacements and version-only replacements.
		for _, want := range []string{"canonical", "./dir", "X v1.1.0"} {
			if !strings.Contains(strings.ToLower(text), strings.ToLower(want)) {
				t.Errorf("%s lacks replace scope marker %q", doc, want)
			}
		}
		for _, preserved := range []string{"-combine", "-package_name", "RENAME_NOREPLACE"} {
			if !strings.Contains(text, preserved) {
				t.Errorf("%s lost combine documentation marker %q", doc, preserved)
			}
		}
	}
}
