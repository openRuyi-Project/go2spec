package main

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGeneratesProvides(t *testing.T) {
	const github = "github.com/go2spec-fixtures/sdk"
	const vanity, vanityURL = "go.example.org/sdk", "https://git.example.org/sdk"
	lib := func(name string) string { return "package " + name + "\n" }
	for _, tt := range []struct {
		name       string
		importPath string // requested package
		modulePath string
		repoURL    string // default: the GitHub repository
		files      map[string]string
		want       bool
	}{
		{"module root", github, github, "", map[string]string{"go.mod": "", "sdk.go": lib("sdk")}, true},
		{"cgo", github, github, "", map[string]string{"go.mod": "", "sdk.go": "package sdk\n\nimport \"C\"\n"}, true},
		{"no go.mod", github, github, "", map[string]string{"sdk.go": lib("sdk")}, true},
		{"main", github, github, "", map[string]string{"go.mod": "", "main.go": lib("main")}, false},
		{"only tests", github, github, "", map[string]string{"go.mod": "", "sdk_test.go": lib("sdk")}, false},
		{"one architecture", github, github, "", map[string]string{"go.mod": "", "sdk_amd64.go": lib("sdk")}, false},
		{"other system", github, github, "", map[string]string{"go.mod": "", "sdk_windows.go": lib("sdk")}, false},
		{"does not load", github, github, "", map[string]string{"go.mod": "", "a.go": lib("a"), "b.go": lib("b")}, false},

		// The archive is installed at the requested path, so the requested
		// package ends up in leaf/leaf, as for client_golang/prometheus.
		{"package below a root without package", github + "/leaf", github, "", map[string]string{"go.mod": "", "leaf/leaf.go": lib("leaf")}, false},
		{"package below a root with package", github + "/leaf", github, "", map[string]string{"go.mod": "", "sdk.go": lib("sdk"), "leaf/leaf.go": lib("leaf")}, true},
		{"root without package", github, github, "", map[string]string{"go.mod": "", "leaf/leaf.go": lib("leaf")}, false},
		{"major version directory in archive", github + "/v2", github + "/v2", "", map[string]string{"go.mod": "module " + github + "\n", "v2/go.mod": "", "v2/sdk.go": lib("sdk")}, false},

		// Only the nested module is in its proxy ZIP.
		{"nested module", github + "/sub", github + "/sub", "", map[string]string{"go.mod": "module " + github + "\n", "sub/go.mod": "", "sub/sub.go": lib("sub")}, true},
		{"nested module without package", github + "/sub", github + "/sub", "", map[string]string{"go.mod": "module " + github + "\n", "sdk.go": lib("sdk"), "sub/go.mod": "", "sub/leaf/leaf.go": lib("leaf")}, false},
		{"nested module in another directory", github + "/sub/v3", github + "/sub/v3", "", map[string]string{"go.mod": "module " + github + "\n", "sub/go.mod": "", "sub/sub.go": lib("sub")}, true},
		{"nested module only in testdata", github + "/sub", github + "/sub", "", map[string]string{"go.mod": "module " + github + "\n", "testdata/sub/go.mod": "", "testdata/sub/sub.go": lib("sub")}, false},
		{"package below a nested module", github + "/sub/leaf", github + "/sub", "", map[string]string{"go.mod": "module " + github + "\n", "sub/go.mod": "", "sub/sub.go": lib("sub"), "sub/leaf/leaf.go": lib("leaf")}, false},

		// Other hosters have no archive URL, so Source0 is a proxy ZIP too.
		{"other hoster", vanity, vanity, vanityURL, map[string]string{"go.mod": "", "sdk.go": lib("sdk")}, true},
		{"other hoster without go.mod", vanity, vanity, vanityURL, map[string]string{"sdk.go": lib("sdk")}, true},
		{"package on other hoster", vanity + "/leaf", vanity, vanityURL, map[string]string{"go.mod": "", "sdk.go": lib("sdk"), "leaf/leaf.go": lib("leaf")}, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			repo := t.TempDir()
			for name, content := range tt.files {
				if content == "" { // the go.mod of the packaged module
					content = "module " + tt.modulePath + "\n"
				}
				aggregateWriteFile(t, filepath.Join(repo, filepath.FromSlash(name)), []byte(content))
			}
			u := &upstream{modulePath: tt.modulePath, repoURL: tt.repoURL}
			if u.repoURL == "" {
				u.repoURL = "https://" + github
			}
			got, err := u.generatesProvides(t.TempDir(), repo, tt.importPath)
			if err != nil || got != tt.want {
				t.Errorf("generatesProvides(%q) = %v, %v; want %v", tt.importPath, got, err, tt.want)
			}
		})
	}
}

// A requested package below a module root without package must keep its explicit
// Provides, because the macro finds it one directory deeper.
func TestPackPackageBelowEmptyRootKeepsProvides(t *testing.T) {
	const modulePath = "github.com/go2spec-fixtures/client"
	const requested = modulePath + "/metrics"
	repo, _ := createTestGitRepo(t, map[string]string{
		"go.mod":             "module " + modulePath + "\n\ngo 1.18\n",
		"metrics/metrics.go": "package metrics\n",
		"LICENSE":            "MIT\n",
	}, "v1.0.0")
	installGitInsteadOfWrapper(t, "https://"+modulePath, repo)
	oldClient := http.DefaultClient
	http.DefaultClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 404, Body: io.NopCloser(strings.NewReader("")), Header: make(http.Header)}, nil
	})}
	t.Cleanup(func() { http.DefaultClient = oldClient })

	info := &pkgsiteInfo{
		Package: pkgsitePackage{ModulePath: modulePath, Path: requested, Name: "metrics", Version: "v1.0.0"},
		Module:  pkgsiteModule{Path: modulePath, Version: "v1.0.0", RepoURL: "https://" + modulePath},
	}
	u, err := makeUpstreamSourceTarball(requested, "v1.0.0", false, info, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Remove(u.tarPath) })
	u.metadata = &specMetadata{}
	dir := t.TempDir()
	if err := writeSpec(dir, requested, "go-metrics", "go-metrics", "metrics", u.version, typeLibrary, u, "", nil, false); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "go-metrics.spec"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "\nProvides:       go("+requested+") = %{version}\n") {
		t.Fatalf("missing explicit Provides:\n%s", data)
	}
}

func TestWriteSpecProvides(t *testing.T) {
	const importPath, custom = "example.test/sdk", "example.test/fork"
	line := func(p string) string { return "Provides:       go(" + p + ") = %{version}\n" }
	for _, tt := range []struct {
		name     string
		pkgType  packageType
		auto     bool
		provides string
		want     string
	}{
		{"generated", typeLibrary, true, "", ""},
		{"generated and named", typeLibrary, true, importPath, ""},
		{"custom", typeLibrary, true, custom, line(custom)},
		{"no package", typeLibrary, false, "", line(importPath)},
		// These spec types do not use the golangmodules BuildSystem.
		{"library+program", typeLibraryProgram, true, "", line(importPath)},
		{"program+library", typeProgramLibrary, true, "", line(importPath)},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			u := &upstream{repoURL: "https://example.test/sdk", metadata: &specMetadata{}, autoProvides: tt.auto}
			if err := writeSpec(dir, importPath, "go-sdk", "go-sdk", "sdk", "1.0.0", tt.pkgType, u, tt.provides, nil, false); err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(filepath.Join(dir, "go-sdk.spec"))
			if err != nil {
				t.Fatal(err)
			}
			var got string
			for _, l := range strings.SplitAfter(string(data), "\n") {
				if strings.HasPrefix(l, "Provides:") {
					got += l
				}
			}
			if got != tt.want {
				t.Errorf("Provides = %q, want %q", got, tt.want)
			}
			note := strings.Contains(string(data), "so the macro does not generate it")
			if note != (tt.name == "no package") {
				t.Errorf("comment present = %v:\n%s", note, data)
			}
		})
	}
}

// BuildSystem golang installs only the program, so specs that also ship the
// library must install it with the macro that records its imports.
func TestWriteSpecInstallsLibrary(t *testing.T) {
	const install = "\n\n%generate_buildrequires_go\n\n%install -a\n" +
		"# The program is already installed; keep it out of the library source.\n" +
		"rm -f %{_name}\n%buildsystem_golangmodules_install\n\n%files\n"
	for name, tt := range map[string]struct {
		pkgType packageType
		want    bool
	}{
		"library":         {typeLibrary, false},
		"program":         {typeProgram, false},
		"library+program": {typeLibraryProgram, true},
		"program+library": {typeProgramLibrary, true},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			u := &upstream{repoURL: "https://example.test/sdk", metadata: &specMetadata{}, autoProvides: true}
			if err := writeSpec(dir, "example.test/sdk", "go-sdk", "go-sdk", "sdk", "1.0.0", tt.pkgType, u, "", nil, false); err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(filepath.Join(dir, "go-sdk.spec"))
			if err != nil {
				t.Fatal(err)
			}
			if got := strings.Contains(string(data), install); got != tt.want || strings.Contains(string(data), "%install") != tt.want {
				t.Errorf("library installed = %v, want %v:\n%s", got, tt.want, data)
			}
		})
	}
}
