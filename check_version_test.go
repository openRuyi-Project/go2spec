package main

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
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

// Pseudo-versions keep their existing form; they are checked separately from
// RPM Version rules by the caller.
func TestPkgVersionFromGitPseudoVersionUnchanged(t *testing.T) {
	dir, head := newTaggedRepo(t, false, "v1.2.3")
	pseudo := "v0.0.0-20260101000000-" + head[:12]
	if !module.IsPseudoVersion(pseudo) {
		t.Fatalf("%q is not a pseudo-version", pseudo)
	}
	var u upstream
	got, err := pkgVersionFromGit(dir, &u, pseudo, false)
	if err != nil || got != strings.TrimPrefix(pseudo, "v") {
		t.Fatalf("pkgVersionFromGit() = %q, %v", got, err)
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
