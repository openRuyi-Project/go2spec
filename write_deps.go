package main

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/mod/modfile"
)

// findNestedModules returns the directories below repoDir that hold another
// module than the one of importPath. go-rpm-macros builds in GOPATH mode, which
// does not stop at go.mod files, so it scans their packages as well.
func findNestedModules(repoDir, importPath string) ([]string, error) {
	var dirs []string
	err := filepath.WalkDir(repoDir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			// The go command ignores these directories.
			if name := entry.Name(); path != repoDir && (name == "testdata" || strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_")) {
				return filepath.SkipDir
			}
			return nil
		}
		dir := filepath.Dir(path)
		if entry.Name() != "go.mod" || dir == repoDir {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if importWithin(importPath, modfile.ModulePath(data)) {
			return nil // the packaged module itself
		}
		rel, err := filepath.Rel(repoDir, dir)
		if err != nil {
			return err
		}
		dirs = append(dirs, rel)
		return nil
	})
	slices.Sort(dirs)
	return dirs, err
}

// checkNewDepsFile reports an existing file before any work is done for it.
func checkNewDepsFile(path string) error {
	if _, err := os.Lstat(path); err == nil {
		return fmt.Errorf("-write_deps file %q already exists; refusing to replace it", path)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// writeDepsFile lists the dependencies that go-rpm-macros will generate, in the
// syntax of a spec, so that repo-query --spec can check them before the build.
func writeDepsFile(path, name string, buildDeps, runDeps []string) error {
	var b bytes.Buffer
	fmt.Fprintf(&b, "# Dependencies of %s found by go2spec pack, for repo-query --spec.\n", name)
	fmt.Fprintf(&b, "# go-rpm-macros generates them during the build; do not copy them into the spec.\n")
	for _, dep := range buildDeps {
		fmt.Fprintf(&b, "BuildRequires:  go(%s)\n", dep)
	}
	for _, dep := range runDeps {
		fmt.Fprintf(&b, "Requires:       go(%s)\n", dep)
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
	if err != nil {
		return err
	}
	if _, err := f.Write(b.Bytes()); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}
