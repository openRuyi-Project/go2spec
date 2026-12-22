package main

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"golang.org/x/mod/modfile"
)

// generatesProvides reports whether go-rpm-macros generates go(importPath) for
// a spec whose Source is taken from repoDir. The macro scans the installed tree,
// not the repository: %install copies the whole Source to go_import_path, so the
// package at importPath is the one in the top directory of the Source. It must
// be importable, which excludes main packages and directories without non-test
// Go files. All architectures must agree, because a noarch RPM is built on any
// one of them.
func (u *upstream) generatesProvides(work, repoDir, importPath string) (bool, error) {
	dir, err := u.sourceTopDir(repoDir, importPath)
	if err != nil || dir == "" {
		return false, err
	}
	for _, arch := range []string{"amd64", "riscv64"} {
		bc, _, err := aggregateBuildContext(context.TODO(), work, arch)
		if err != nil {
			return false, err
		}
		// A package that does not load is an error for the macro as well.
		pkg, err := bc.ImportDir(dir, 0)
		if err != nil || !isImportable(pkg) {
			return false, nil
		}
	}
	return true, nil
}

// sourceTopDir returns the directory in repoDir that becomes the top directory
// of Source0, or "" if the macro cannot install Source0 at importPath.
func (u *upstream) sourceTopDir(repoDir, importPath string) (string, error) {
	// A module taken directly from Git is always at the repository root.
	if u.importPath != "" {
		return repoDir, nil
	}
	// As in sourceURLForSpec: hoster archives hold the whole repository, and
	// module proxy ZIPs hold one module.
	if !moduleUsesRepoSubdir(u.modulePath, u.repoURL) {
		if _, err := u.tarballURLForRef("", "gz"); !errors.Is(err, errUnsupportedHoster) {
			return repoDir, nil
		}
	}
	// The macro unpacks a ZIP only if its module is not above go_import_path.
	if importPath != u.modulePath {
		return "", nil
	}
	dir := ""
	err := filepath.WalkDir(repoDir, func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			if name != repoDir && skippedByPatterns(entry.Name()) {
				return filepath.SkipDir
			}
			return nil
		}
		if entry.Name() != "go.mod" || !entry.Type().IsRegular() {
			return nil
		}
		data, err := os.ReadFile(name)
		if err != nil {
			return err
		}
		if modfile.ModulePath(data) == u.modulePath {
			dir = filepath.Dir(name)
			return filepath.SkipAll
		}
		return nil
	})
	if err != nil || dir != "" {
		return dir, err
	}
	// Sources from before Go modules have no go.mod.
	if _, err := os.Stat(filepath.Join(repoDir, "go.mod")); errors.Is(err, fs.ErrNotExist) && !moduleUsesRepoSubdir(u.modulePath, u.repoURL) {
		return repoDir, nil
	}
	return "", nil
}
