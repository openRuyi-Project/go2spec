package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/mod/module"
)

// writeNestedRoot writes a root Module whose own packages share the import
// path prefix with the independently released nested Module root/sdk.
func writeNestedRoot(t *testing.T, repoDir, rootMod string, gomod []string, proxy string, modules []module.Version) {
	t.Helper()
	for name, content := range map[string]string{
		"go.mod":              strings.Join(gomod, "\n"),
		"go.sum":              moduleSelectionFixtureGoSum(t, proxy, modules),
		"internal/own/own.go": "package own\n",
		"app.go": strings.Join([]string{
			"package root",
			"import (",
			`	_ "` + rootMod + `/internal/own"`,
			`	_ "` + rootMod + `/sdk/client"`,
			")",
			"",
		}, "\n"),
		"app_test.go": strings.Join([]string{
			"package root_test",
			"import _ \"" + rootMod + "/sdk/testutil\"",
			"",
		}, "\n"),
	} {
		aggregateWriteFile(t, filepath.Join(repoDir, name), []byte(content))
	}
}

func nestedProxyModule(t *testing.T, proxy, path, version string) module.Version {
	t.Helper()
	mod := module.Version{Path: path, Version: version}
	aggregateProxyModule(t, proxy, mod, map[string]string{
		"go.mod":               "module " + path + "\n\ngo 1.24\n",
		"client/client.go":     "package client\n",
		"testutil/testutil.go": "package testutil\n",
	})
	return mod
}

func TestFindDependenciesNestedModule(t *testing.T) {
	const root = "github.com/example/root"
	const nested = root + "/sdk"
	const fork = "github.com/example/sdk-fork"

	tests := []struct {
		name      string
		replace   []string // extra go.mod lines
		wantBuild []string
		wantRun   []string
	}{
		{
			// Same import path prefix, separate module: keep it as a dependency
			// while root's own internal package is not.
			name:      "require only",
			wantBuild: []string{"go(" + nested + ")"},
			wantRun:   []string{"go(" + nested + ")"},
		},
		{
			// The nested module is mapped to the remote replacement target.
			name:      "remote replace of nested module",
			replace:   []string{"replace " + nested + " => " + fork + " v1.0.1"},
			wantBuild: []string{"go(" + fork + ")"},
			wantRun:   []string{"go(" + fork + ")"},
		},
		{
			// Only an unrelated module is replaced: the nested module must still
			// be kept (the replace-aware path used to drop it by prefix).
			name:      "unrelated replace keeps nested module",
			replace:   []string{"replace github.com/other/lib => github.com/other/lib-fork v1.0.1"},
			wantBuild: []string{"go(" + nested + ")"},
			wantRun:   []string{"go(" + nested + ")"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			proxy := setReplaceTestProxy(t)
			modules := []module.Version{nestedProxyModule(t, proxy, nested, "v1.0.0")}
			modules = append(modules, nestedProxyModule(t, proxy, fork, "v1.0.1"))
			// The fork keeps declaring the original module path, like a real fork.
			aggregateProxyModule(t, proxy, module.Version{Path: fork, Version: "v1.0.1"}, map[string]string{
				"go.mod":               "module " + nested + "\n\ngo 1.24\n",
				"client/client.go":     "package client\n",
				"testutil/testutil.go": "package testutil\n",
			})
			if len(tt.replace) > 0 && strings.Contains(tt.replace[0], "other/lib") {
				other := module.Version{Path: "github.com/other/lib-fork", Version: "v1.0.1"}
				aggregateProxyModule(t, proxy, other, map[string]string{"go.mod": "module github.com/other/lib\n\ngo 1.24\n", "lib.go": "package lib\n"})
				modules = append(modules, other)
			}
			gopath := t.TempDir()
			repoDir := filepath.Join(gopath, "src", root)
			gomod := append([]string{
				"module " + root, "", "go 1.24", "",
				"require " + nested + " v1.0.0", "",
			}, tt.replace...)
			writeNestedRoot(t, repoDir, root, gomod, proxy, modules)

			u := &upstream{modulePath: root}
			if err := u.findDependencies(gopath, root); err != nil {
				t.Fatalf("findDependencies() error = %v", err)
			}
			// The test-only import of the nested module goes to BuildRequires
			// only; both views use the module path, not a truncated one.
			if got := convertDependenciesToRPM(u.repoDeps, u.exactModules); !slices.Equal(got, tt.wantBuild) {
				t.Fatalf("BuildRequires = %v, want %v", got, tt.wantBuild)
			}
			if got := convertDependenciesToRPM(u.repoRunDeps, u.exactModules); !slices.Equal(got, tt.wantRun) {
				t.Fatalf("Requires = %v, want %v", got, tt.wantRun)
			}
			for _, dep := range u.repoDeps {
				if strings.HasPrefix(dep, root+"/internal") {
					t.Fatalf("root module package %q reported as an external dependency", dep)
				}
			}
		})
	}
}

// A package below the root path whose module cannot be determined must fail
// instead of being dropped silently.
func TestFindDependenciesNestedModuleUnknownOwnerFails(t *testing.T) {
	for _, withReplace := range []bool{false, true} {
		name := "no replace"
		if withReplace {
			name = "with replace"
		}
		t.Run(name, func(t *testing.T) {
			proxy := setReplaceTestProxy(t)
			const root = "github.com/example/root"
			gomod := []string{"module " + root, "", "go 1.24", ""}
			var modules []module.Version
			if withReplace {
				other := module.Version{Path: "github.com/other/lib-fork", Version: "v1.0.1"}
				aggregateProxyModule(t, proxy, other, map[string]string{"go.mod": "module github.com/other/lib\n\ngo 1.24\n", "lib.go": "package lib\n"})
				modules = append(modules, other)
				gomod = append(gomod, "require github.com/other/lib v1.0.0", "replace github.com/other/lib => github.com/other/lib-fork v1.0.1", "")
			}
			gopath := t.TempDir()
			repoDir := filepath.Join(gopath, "src", root)
			// root/sdk is neither a package of the root module nor required.
			writeNestedRoot(t, repoDir, root, gomod, proxy, modules)
			u := &upstream{modulePath: root}
			err := u.findDependencies(gopath, root)
			if err == nil || !strings.Contains(err.Error(), "nested module") {
				t.Fatalf("findDependencies() error = %v, want nested module ownership error", err)
			}
		})
	}
}

// The root module's own sub-packages are never external dependencies.
func TestFindDependenciesRootPackagesStayInternal(t *testing.T) {
	setOfflineGoHome(t)
	const root = "github.com/example/plain"
	gopath := t.TempDir()
	repoDir := filepath.Join(gopath, "src", root)
	for name, content := range map[string]string{
		"go.mod":              "module " + root + "\n\ngo 1.24\n",
		"lib.go":              "package plain\nimport _ \"" + root + "/internal/own\"\n",
		"lib_test.go":         "package plain_test\nimport _ \"" + root + "/internal/own\"\n",
		"internal/own/own.go": "package own\n",
	} {
		aggregateWriteFile(t, filepath.Join(repoDir, name), []byte(content))
	}
	u := &upstream{modulePath: root}
	if err := u.findDependencies(gopath, root); err != nil {
		t.Fatalf("findDependencies() error = %v", err)
	}
	if len(u.repoDeps) != 0 || len(u.repoRunDeps) != 0 || u.exactModules != nil {
		t.Fatalf("deps = %v / %v, exactModules = %v, want none", u.repoDeps, u.repoRunDeps, u.exactModules)
	}
}

// End to end: pack a root Module that requires its own nested Module, which a
// remote replace redirects to a fork. The spec depends on the fork only.
func TestPackNestedModuleWithRemoteReplaceEndToEnd(t *testing.T) {
	proxy := setReplaceTestProxy(t)

	const app = "github.com/go2spec-fixtures/monorepo"
	const nested = app + "/sdk"
	const fork = "github.com/go2spec-fixtures/sdk-fork"
	const forkVersion = "v1.0.1"
	forkModule := module.Version{Path: fork, Version: forkVersion}
	aggregateProxyModule(t, proxy, forkModule, map[string]string{
		"go.mod":           "module " + nested + "\n\ngo 1.24\n",
		"client/client.go": "package client\n",
	})
	repo, _ := createTestGitRepo(t, map[string]string{
		"go.mod": strings.Join([]string{
			"module " + app, "", "go 1.24", "",
			"require " + nested + " v1.0.0", "",
			"replace " + nested + " => " + fork + " " + forkVersion, "",
		}, "\n"),
		"go.sum":              moduleSelectionFixtureGoSum(t, proxy, []module.Version{forkModule}),
		"internal/own/own.go": "package own\n",
		"app.go":              "package monorepo\nimport (\n\t_ \"" + app + "/internal/own\"\n\t_ \"" + nested + "/client\"\n)\n",
		"LICENSE":             "MIT\n",
		"README.md":           "Monorepo root.\n",
	}, "v0.1.0")
	archive := runGit(t, repo, nil, "archive", "--format=tar.gz", "--prefix=monorepo-0.1.0/", "v0.1.0")
	installGitInsteadOfWrapper(t, "https://"+app, repo)

	oldHTTPClient := http.DefaultClient
	http.DefaultClient = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.String() == "https://"+app+"/archive/v0.1.0.tar.gz" {
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(archive)), Header: make(http.Header)}, nil
		}
		return &http.Response{StatusCode: 404, Body: io.NopCloser(strings.NewReader("")), Header: make(http.Header)}, nil
	})}
	t.Cleanup(func() { http.DefaultClient = oldHTTPClient })

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/package/") {
			_, _ = io.WriteString(w, `{"path":"`+app+`","modulePath":"`+app+`","version":"v0.1.0","name":"monorepo","synopsis":"Monorepo"}`)
			return
		}
		_, _ = io.WriteString(w, `{"path":"`+app+`","version":"v0.1.0","repoUrl":"https://`+app+`","readme":{"filepath":"README.md","contents":"Monorepo."},"licenses":[{"filePath":"LICENSE","types":["MIT"]}]}`)
	}))
	t.Cleanup(srv.Close)
	oldBase, oldClient, oldCache := pkgsiteAPIBase, pkgsiteHTTPClient, pkgsiteInfoCache
	pkgsiteAPIBase, pkgsiteHTTPClient, pkgsiteInfoCache = srv.URL, srv.Client(), make(map[string]*pkgsiteInfo)
	t.Cleanup(func() {
		pkgsiteAPIBase, pkgsiteHTTPClient, pkgsiteInfoCache = oldBase, oldClient, oldCache
	})

	t.Chdir(t.TempDir())
	if code := mainPack([]string{"-type", "library", app + "@v0.1.0"}, nil); code != 0 {
		t.Fatalf("mainPack() = %d, want 0", code)
	}
	const rpmName = "go-github-go2spec-fixtures-monorepo"
	data, err := os.ReadFile(filepath.Join(rpmName, rpmName+".spec"))
	if err != nil {
		t.Fatal(err)
	}
	spec := string(data)
	for _, want := range []string{
		"BuildRequires:  go(" + fork + ")\n",
		"Requires:       go(" + fork + ")\n",
	} {
		if strings.Count(spec, want) != 1 {
			t.Fatalf("expected exactly one %q in spec:\n%s", want, spec)
		}
	}
	// Neither the original nested module nor the root itself is a dependency.
	if strings.Contains(spec, "go("+nested+")") || strings.Contains(spec, "BuildRequires:  go("+app+")") || strings.Contains(spec, "Requires:       go("+app+")") {
		t.Fatalf("spec has an unexpected dependency on the nested original or the root module:\n%s", spec)
	}
}
