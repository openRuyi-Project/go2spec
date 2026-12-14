package main

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/mod/module"
)

func TestValidateRPMVersion(t *testing.T) {
	for _, v := range []string{"1.2.3", "1.2.3~rc1", "0+git20260101.abcdef1", "1.0+build.5", "2^post1"} {
		if err := validateRPMVersion(v); err != nil {
			t.Errorf("validateRPMVersion(%q) = %v, want nil", v, err)
		}
	}
	for _, v := range []string{"", "nightly", "v1.2.3", "1.2.3-foo", "1.2 3", "1.2.3%{x}", "1:2"} {
		if err := validateRPMVersion(v); err == nil {
			t.Errorf("validateRPMVersion(%q) = nil, want error", v)
		}
	}
}

// newTaggedRepo creates a repository with one commit carrying all tags and,
// when extraCommit is set, one later untagged commit on branch "dev".
func newTaggedRepo(t *testing.T, extraCommit bool, tags ...string) (dir, head string) {
	t.Helper()
	dir, head = createTestGitRepo(t, map[string]string{"go.mod": "module example.com/tags\n\ngo 1.24\n"}, "")
	for _, tag := range tags {
		runGit(t, dir, nil, "tag", tag)
	}
	if extraCommit {
		runGit(t, dir, nil, "checkout", "-b", "dev")
		aggregateWriteFile(t, filepath.Join(dir, "more.go"), []byte("package tags\n"))
		runGit(t, dir, nil, "add", ".")
		runGit(t, dir, []string{
			"GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@example.invalid",
			"GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@example.invalid",
		}, "commit", "-m", "second")
		head = strings.TrimSpace(runGit(t, dir, nil, "rev-parse", "HEAD"))
	}
	return dir, head
}

func TestPkgVersionFromGitTags(t *testing.T) {
	oldNow := packagingDateNow
	packagingDateNow = func() time.Time { return time.Date(2026, 10, 19, 0, 0, 0, 0, time.UTC) }
	t.Cleanup(func() { packagingDateNow = oldNow })

	tests := []struct {
		name      string
		tags      []string
		extra     bool   // add an untagged commit after the tags
		preferred string // "" means no preference; "HEAD" means the head commit
		force     bool
		want      string // exact version; ignored when wantPrefix is set
		wantErr   string // substring of the expected error
	}{
		{name: "explicit semver tag", tags: []string{"v1.2.3", "nightly"}, preferred: "v1.2.3", want: "1.2.3"},
		{name: "explicit semver without v", tags: []string{"v1.2.3"}, preferred: "1.2.3", want: "1.2.3"},
		{name: "explicit prerelease tag", tags: []string{"v1.2.3-rc1"}, preferred: "v1.2.3-rc1", want: "1.2.3~rc1"},
		{name: "explicit nightly tag is rejected", tags: []string{"v1.2.3", "nightly"}, preferred: "nightly", wantErr: `"nightly"`},
		{name: "explicit tag with dash suffix is rejected", tags: []string{"v1.2.3-foo"}, preferred: "v1.2.3-foo", wantErr: `"v1.2.3-foo"`},
		{name: "explicit tag without digits is rejected", tags: []string{"latest"}, preferred: "latest", wantErr: `"latest"`},
		{name: "implicit ignores nightly", tags: []string{"v1.2.3", "nightly"}, want: "1.2.3"},
		{name: "implicit nightly only falls back to snapshot", tags: []string{"nightly"}, want: "0+git20261019."},
		{name: "implicit unusable numbered tag falls back to snapshot", tags: []string{"build-1-foo"}, want: "0+git20261019."},
		{name: "force prerelease still snapshots", tags: []string{"v1.2.3"}, preferred: "v1.2.3", force: true, want: "0+git20261019."},
		{name: "commit ahead of tag", tags: []string{"v1.2.3"}, extra: true, preferred: "HEAD", want: "0+git20261019."},
		{name: "branch ahead of tag", tags: []string{"v1.2.3"}, extra: true, preferred: "dev", want: "0+git20261019."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir, head := newTaggedRepo(t, tt.extra, tt.tags...)
			preferred := tt.preferred
			if preferred == "HEAD" {
				preferred = head
			}
			var u upstream
			got, err := pkgVersionFromGit(dir, &u, preferred, tt.force)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("pkgVersionFromGit() = %q, %v; want error containing %q", got, err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("pkgVersionFromGit() error = %v", err)
			}
			if !strings.HasPrefix(got, tt.want) || (!strings.HasSuffix(tt.want, ".") && got != tt.want) {
				t.Fatalf("pkgVersionFromGit() = %q, want %q", got, tt.want)
			}
			if err := validateRPMVersion(got); err != nil {
				t.Fatalf("version %q is not a valid RPM Version: %v", got, err)
			}
			if got != u.version {
				t.Fatalf("returned version %q differs from u.version %q", got, u.version)
			}
		})
	}
}

// Packing a pseudo-version: the spec gets an RPM-compatible snapshot Version,
// while Source0 stays pinned to the requested commit.
func TestPackPseudoVersionEndToEnd(t *testing.T) {
	oldNow := packagingDateNow
	packagingDateNow = func() time.Time { return time.Date(2026, 10, 19, 0, 0, 0, 0, time.UTC) }
	t.Cleanup(func() { packagingDateNow = oldNow })

	const fork = "github.com/go2spec-fixtures/tagged"
	for _, tt := range []struct {
		name       string
		base       string // pseudo-version up to the revision
		wantPrefix string // expected Version up to the short hash; empty: must fail
	}{
		{name: "no base tag", base: "v0.0.0-20260101000000-", wantPrefix: "0+git20261019."},
		{name: "after release", base: "v1.2.4-0.20260101000000-", wantPrefix: "1.2.4~git20261019."},
		{name: "after prerelease", base: "v1.2.3-rc.1.0.20260101000000-", wantPrefix: "1.2.3~rc.1.git20261019."},
		{name: "hyphenated prerelease is rejected", base: "v1.2.3-alpha-beta.0.20260101000000-"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			repo, hash := createTestGitRepo(t, map[string]string{
				"go.mod":    "module " + fork + "\n\ngo 1.24\n",
				"lib.go":    "package tagged\n",
				"LICENSE":   "MIT\n",
				"README.md": "Tagged.\n",
			}, "")
			installGitInsteadOfWrapper(t, "https://"+fork, repo)
			setUnindexedPkgsite(t)
			t.Chdir(t.TempDir())

			pseudo := tt.base + hash[:12]
			if !module.IsPseudoVersion(pseudo) {
				t.Fatalf("%q is not a pseudo-version", pseudo)
			}
			if tt.wantPrefix == "" {
				err := preflightPackRequests(context.Background(),
					[]packRequest{{arg: fork + "@" + pseudo, gopkg: fork, revision: pseudo}},
					packOptions{pkgType: typeLibrary})
				if err == nil || !strings.Contains(err.Error(), "to an RPM Version") || !strings.Contains(err.Error(), pseudo) {
					t.Fatalf("preflightPackRequests() error = %v, want conversion error naming %q", err, pseudo)
				}
				return
			}
			if code := mainPack([]string{"-type", "library", fork + "@" + pseudo}, nil); code != 0 {
				t.Fatalf("mainPack() = %d, want 0", code)
			}
			const rpmName = "go-github-go2spec-fixtures-tagged"
			data, err := os.ReadFile(filepath.Join(rpmName, rpmName+".spec"))
			if err != nil {
				t.Fatal(err)
			}
			spec := string(data)
			_, rest, found := strings.Cut(spec, "\nVersion:")
			line, _, _ := strings.Cut(rest, "\n")
			version := strings.TrimSpace(line)
			if err := validateRPMVersion(version); !found || err != nil {
				t.Fatalf("spec Version %q is invalid: %v\n%s", version, err, spec)
			}
			if want := tt.wantPrefix + hash[:7]; version != want {
				t.Fatalf("spec Version = %q, want %q", version, want)
			}
			if want := "/archive/" + hash[:12] + ".tar.gz#/"; !strings.Contains(spec, want) {
				t.Fatalf("Source0 is not pinned to the requested commit, missing %q:\n%s", want, spec)
			}
		})
	}
}

// Modules in a repository subdirectory or on an unsupported hoster use the
// module proxy, which needs the full pseudo-version rather than a commit.
func TestPackPseudoVersionModuleProxySource(t *testing.T) {
	oldNow := packagingDateNow
	packagingDateNow = func() time.Time { return time.Date(2026, 10, 19, 0, 0, 0, 0, time.UTC) }
	t.Cleanup(func() { packagingDateNow = oldNow })

	for _, tt := range []struct {
		name, root, mod, repoURL, rpmName string
	}{
		{"repository subdirectory", "github.com/go2spec-fixtures/mono", "github.com/go2spec-fixtures/mono/sub",
			"https://github.com/go2spec-fixtures/mono", "go-github-go2spec-fixtures-mono-sub"},
		{"unsupported hoster", "golang.org/x/fixture", "golang.org/x/fixture",
			"https://go.googlesource.com/fixture", "go-golang-x-fixture"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			files := map[string]string{
				"go.mod":    "module " + tt.root + "\n\ngo 1.24\n",
				"lib.go":    "package lib\n",
				"LICENSE":   "MIT\n",
				"README.md": "Fixture.\n",
			}
			if tt.mod != tt.root {
				files["sub/go.mod"] = "module " + tt.mod + "\n\ngo 1.24\n"
				files["sub/sub.go"] = "package sub\n"
			}
			repo, hash := createTestGitRepo(t, files, "")
			installGitInsteadOfWrapper(t, tt.repoURL, repo)
			pseudo := "v1.2.4-0.20260101000000-" + hash[:12]
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if strings.HasPrefix(r.URL.Path, "/package/") {
					fmt.Fprintf(w, `{"path":%q,"modulePath":%q,"version":%q,"name":"lib","synopsis":"Fixture"}`, tt.mod, tt.mod, pseudo)
					return
				}
				fmt.Fprintf(w, `{"path":%q,"version":%q,"repoUrl":%q}`, tt.mod, pseudo, tt.repoURL)
			}))
			t.Cleanup(srv.Close)
			oldBase, oldClient, oldCache := pkgsiteAPIBase, pkgsiteHTTPClient, pkgsiteInfoCache
			pkgsiteAPIBase, pkgsiteHTTPClient, pkgsiteInfoCache = srv.URL, srv.Client(), make(map[string]*pkgsiteInfo)
			t.Cleanup(func() {
				pkgsiteAPIBase, pkgsiteHTTPClient, pkgsiteInfoCache = oldBase, oldClient, oldCache
			})

			t.Chdir(t.TempDir())
			if code := mainPack([]string{"-type", "library", tt.mod + "@" + pseudo}, nil); code != 0 {
				t.Fatalf("mainPack() = %d, want 0", code)
			}
			data, err := os.ReadFile(filepath.Join(tt.rpmName, tt.rpmName+".spec"))
			if err != nil {
				t.Fatal(err)
			}
			for _, want := range []string{
				"\nVersion:        1.2.4~git20261019." + hash[:7] + "\n",
				"\nSource0:        https://proxy.golang.org/" + tt.mod + "/@v/" + pseudo + ".zip#/%{_name}-%{version}.zip\n",
			} {
				if !strings.Contains(string(data), want) {
					t.Errorf("missing %q in spec:\n%s", want, data)
				}
			}
		})
	}
}

// Packing with explicit tags: valid ones give a spec with a proper Version,
// unusable ones fail before any output is written.
func TestPackExplicitTagVersionEndToEnd(t *testing.T) {
	const fork = "github.com/go2spec-fixtures/tagged"
	for _, tt := range []struct {
		tag         string
		wantVersion string // empty: packing must fail
	}{
		{tag: "v1.2.3", wantVersion: "1.2.3"},
		{tag: "nightly"},
		{tag: "v1.2.3-foo"},
	} {
		t.Run(tt.tag, func(t *testing.T) {
			repo, _ := createTestGitRepo(t, map[string]string{
				"go.mod":    "module " + fork + "\n\ngo 1.24\n",
				"lib.go":    "package tagged\n",
				"LICENSE":   "MIT\n",
				"README.md": "Tagged.\n",
			}, "")
			runGit(t, repo, nil, "tag", "v1.2.3")
			runGit(t, repo, nil, "tag", "nightly")
			runGit(t, repo, nil, "tag", "v1.2.3-foo")
			installGitInsteadOfWrapper(t, "https://"+fork, repo)
			// Without a pkg.go.dev entry the Git source fallback is used.
			setUnindexedPkgsite(t)

			t.Chdir(t.TempDir())
			if tt.wantVersion == "" {
				// mainPack exits the process on errors, so check the preflight
				// that rejects the package request before anything is written.
				err := preflightPackRequests(context.Background(),
					[]packRequest{{arg: fork + "@" + tt.tag, gopkg: fork, revision: tt.tag}},
					packOptions{pkgType: typeLibrary, providesPath: fork})
				if err == nil || !strings.Contains(err.Error(), "cannot be converted to a valid RPM Version") || !strings.Contains(err.Error(), tt.tag) {
					t.Fatalf("preflightPackRequests() error = %v, want explicit RPM Version error naming %q", err, tt.tag)
				}
				if entries, _ := os.ReadDir("."); len(entries) != 0 {
					t.Fatalf("failed pack left output behind: %v", entries)
				}
				return
			}
			if code := mainPack([]string{"-type", "library", "-provides", fork, fork + "@" + tt.tag}, nil); code != 0 {
				t.Fatalf("mainPack() = %d, want 0", code)
			}
			const rpmName = "go-github-go2spec-fixtures-tagged"
			spec, err := os.ReadFile(filepath.Join(rpmName, rpmName+".spec"))
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(spec), "\nVersion:        "+tt.wantVersion+"\n") {
				t.Fatalf("spec lacks Version %q:\n%s", tt.wantVersion, spec)
			}
		})
	}
}

// setUnindexedPkgsite makes every pkg.go.dev API request answer 404.
func setUnindexedPkgsite(t *testing.T) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, `{"code":404,"message":"not found"}`)
	}))
	t.Cleanup(srv.Close)
	oldBase, oldClient, oldCache := pkgsiteAPIBase, pkgsiteHTTPClient, pkgsiteInfoCache
	pkgsiteAPIBase, pkgsiteHTTPClient, pkgsiteInfoCache = srv.URL, srv.Client(), make(map[string]*pkgsiteInfo)
	t.Cleanup(func() {
		pkgsiteAPIBase, pkgsiteHTTPClient, pkgsiteInfoCache = oldBase, oldClient, oldCache
	})
}

// Without a requested revision the clone stays at HEAD, while pkg.go.dev may
// name an earlier commit; the packaged tree must be the one Version and
// Source0 refer to.
func TestPackImplicitPseudoVersionUsesSelectedCommit(t *testing.T) {
	const mod = "github.com/go2spec-fixtures/moved"
	repo, selected := createTestGitRepo(t, map[string]string{
		"go.mod":               "module " + mod + "\n\ngo 1.24\n",
		"lib.go":               "package moved\n\nimport _ \"example.invalid/old\"\n",
		"vendor/dep/vendor.go": "package dep\n",
	}, "")
	aggregateWriteFile(t, filepath.Join(repo, "lib.go"), []byte("package moved\n\nimport _ \"example.invalid/new\"\n"))
	aggregateWriteFile(t, filepath.Join(repo, "head.go"), []byte("package moved\n"))
	runGit(t, repo, nil, "rm", "-r", "vendor")
	runGit(t, repo, nil, "add", ".")
	runGit(t, repo, nil, "-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "-m", "later")
	head := strings.TrimSpace(runGit(t, repo, nil, "rev-parse", "HEAD"))
	installGitInsteadOfWrapper(t, "https://"+mod, repo)

	info := &pkgsiteInfo{
		Package: pkgsitePackage{Path: mod, ModulePath: mod, Name: "moved", Version: "v0.0.0-20260101000000-" + selected[:12]},
		Module:  pkgsiteModule{Path: mod, RepoURL: "https://" + mod},
	}
	for _, tt := range []struct {
		name        string
		force       bool
		commit, dep string
		wantHead    bool
	}{
		{name: "latest pseudo-version", commit: selected, dep: "example.invalid/old"},
		{name: "forced prerelease", force: true, commit: head, dep: "example.invalid/new", wantHead: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			u, err := makeUpstreamSourceTarball(mod, "", tt.force, info, "")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { os.Remove(u.tarPath) })
			if !strings.HasSuffix(u.version, "."+tt.commit[:7]) || !strings.HasPrefix(tt.commit, u.commitIsh) {
				t.Errorf("version = %q, commitIsh = %q, want commit %q", u.version, u.commitIsh, tt.commit)
			}
			if len(u.repoDeps) != 1 || u.repoDeps[0] != tt.dep {
				t.Errorf("repoDeps = %q, want [%q]", u.repoDeps, tt.dep)
			}
			out, err := exec.Command("tar", "tf", u.tarPath).CombinedOutput()
			if err != nil {
				t.Fatalf("tar: %v\n%s", err, out)
			}
			if got := strings.Contains(string(out), "moved/head.go"); got != tt.wantHead {
				t.Errorf("archive has HEAD-only file = %v, want %v:\n%s", got, tt.wantHead, out)
			}
			if strings.Contains(string(out), "/vendor/") {
				t.Errorf("archive contains vendor files:\n%s", out)
			}
		})
	}
}

// Source0 of a release points at the hoster archive, which still contains the
// vendor directories removed from the analysed checkout, so the spec itself
// must remove them before the source is built or installed.
func TestPackReleaseWithVendorRemovesVendorInPrep(t *testing.T) {
	const mod = "github.com/go2spec-fixtures/vendored"
	const programRm = "rm -rf sub/vendor vendor %{_builddir}/go/src/%{go_import_path}/sub/vendor %{_builddir}/go/src/%{go_import_path}/vendor\n"
	for _, tt := range []struct {
		name, pkgType, rpmName string
		vendor                 bool
		wantRm                 string
	}{
		{name: "library", pkgType: "library", rpmName: "go-github-go2spec-fixtures-vendored", vendor: true,
			wantRm: "rm -rf sub/vendor vendor\n"},
		{name: "program", pkgType: "program", rpmName: "vendored", vendor: true,
			wantRm: programRm},
		{name: "library+program", pkgType: "library+program", rpmName: "go-github-go2spec-fixtures-vendored", vendor: true,
			wantRm: programRm},
		{name: "program+library", pkgType: "program+library", rpmName: "vendored", vendor: true,
			wantRm: programRm},
		{name: "without vendor", pkgType: "library", rpmName: "go-github-go2spec-fixtures-vendored"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			files := map[string]string{
				"go.mod":    "module " + mod + "\n\ngo 1.24\n",
				"lib.go":    "package vendored\n",
				"LICENSE":   "MIT\n",
				"README.md": "Vendored.\n",
			}
			if strings.HasPrefix(tt.pkgType, "program") {
				files["lib.go"] = "package main\n\nfunc main() {}\n"
			}
			if tt.vendor {
				files["vendor/modules.txt"] = "# example.invalid/dep v1.0.0\n"
				files["vendor/example.invalid/dep/dep.go"] = "package dep\n"
				// Nested in vendor/: removed together with it.
				files["vendor/example.invalid/dep/vendor/inner/inner.go"] = "package inner\n"
				files["sub/vendor/inner/inner.go"] = "package inner\n"
				// A test fixture, not vendored dependencies: kept.
				files["internal/testdata/proj/vendor/x/x.go"] = "package x\n"
			}
			repo, _ := createTestGitRepo(t, files, "v1.0.0")
			installGitInsteadOfWrapper(t, "https://"+mod, repo)
			setUnindexedPkgsite(t)
			// Keep the test offline: the hoster download fails and the local
			// archive is used, while Source0 still names the hoster archive.
			oldHTTPClient := http.DefaultClient
			http.DefaultClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: http.StatusNotFound, Body: io.NopCloser(strings.NewReader("")), Header: make(http.Header)}, nil
			})}
			t.Cleanup(func() { http.DefaultClient = oldHTTPClient })
			t.Chdir(t.TempDir())

			if code := mainPack([]string{"-type", tt.pkgType, mod + "@v1.0.0"}, nil); code != 0 {
				t.Fatalf("mainPack() = %d, want 0", code)
			}
			data, err := os.ReadFile(filepath.Join(tt.rpmName, tt.rpmName+".spec"))
			if err != nil {
				t.Fatal(err)
			}
			spec := string(data)
			if !strings.Contains(spec, "\nSource0:        https://"+mod+"/archive/v%{version}.tar.gz") {
				t.Fatalf("Source0 is not the hoster archive:\n%s", spec)
			}
			// "%prep -a" only appends to the %prep of a BuildSystem. Without one,
			// the source is never unpacked and rm -rf silently removes nothing.
			buildSystem := "golang"
			if tt.pkgType == "library" {
				buildSystem = "golangmodules"
			}
			if want := "\nBuildSystem:    " + buildSystem + "\n"; strings.Count(spec, "\nBuildSystem:") != 1 || !strings.Contains(spec, want) {
				t.Fatalf("spec lacks a single %q:\n%s", want, spec)
			}
			prep := "\n%prep -a\n"
			if got := strings.Contains(spec, prep); got != tt.vendor {
				t.Fatalf("spec has %q = %v, want %v:\n%s", prep, got, tt.vendor, spec)
			}
			if !tt.vendor {
				return
			}
			_, rest, _ := strings.Cut(spec, prep)
			section, _, _ := strings.Cut(rest, "\n%files")
			if !strings.Contains(section, "\n"+tt.wantRm) {
				t.Fatalf("%%prep -a lacks %q:\n%s", tt.wantRm, section)
			}
			if p, f := strings.Index(spec, prep), strings.Index(spec, "\n%files"); p > f {
				t.Fatalf("%%prep -a is written after %%files:\n%s", spec)
			}
		})
	}
}

func TestSpecVendorDirs(t *testing.T) {
	got := specVendorDirs([]string{"vendor/a/vendor", "z/vendor", "vendor", "pkg/testdata/vendor", "testdata/vendor", "a/vendor"})
	if want := []string{"a/vendor", "vendor", "z/vendor"}; !slices.Equal(got, want) {
		t.Fatalf("specVendorDirs() = %q, want %q", got, want)
	}
	for path, want := range map[string]string{
		"sub/vendor":    "sub/vendor",
		"my dir/vendor": "'my dir/vendor'",
		"it's/vendor":   `'it'\''s/vendor'`,
		"100%/vendor":   "'100%%/vendor'",
	} {
		if got := specShellPath(path); got != want {
			t.Errorf("specShellPath(%q) = %q, want %q", path, got, want)
		}
	}
}
