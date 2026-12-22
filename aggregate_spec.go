package main

import (
	"bytes"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

var specSourcePathPattern = regexp.MustCompile(`^[A-Za-z0-9._~+/@-]+$`)

func writeAggregateSpec(dir string, plan aggregatePlan) error {
	data, err := renderAggregateSpec(plan)
	if err != nil {
		return err
	}
	file, err := os.OpenFile(filepath.Join(dir, plan.Request.Name+".spec"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
	if err != nil {
		return err
	}
	_, writeErr := file.Write(data)
	closeErr := file.Close()
	if writeErr != nil {
		return writeErr
	}
	return closeErr
}

func renderAggregateSpec(plan aggregatePlan) ([]byte, error) {
	var b bytes.Buffer
	p := func(format string, args ...any) { fmt.Fprintf(&b, format, args...) }
	p("# SPDX-FileCopyrightText: (C) 2026 Institute of Software, Chinese Academy of Sciences (ISCAS)\n")
	p("# SPDX-FileCopyrightText: (C) 2026 openRuyi Project Contributors\n#\n")
	p("# SPDX-License-Identifier: MulanPSL-2.0\n\n")
	p("%%global go2spec_combine 1\n")
	p("%%global go_import_path %s\n", plan.Request.Root)
	p("\n%%global go_submodules %%{expand:\n")
	for _, source := range plan.Sources {
		p("%s %s\n", source.Module.Path, source.RPMVersion)
	}
	p("}\n")
	exact, globs := aggregateTestExclusions(plan.Request.SkipTests)
	if len(exact) != 0 || len(globs) != 0 {
		p("\n# %%check leaves out the tests of these packages.\n")
		if len(exact) != 0 {
			p("%%global go_test_exclude %s\n", strings.Join(exact, " "))
		}
		if len(globs) != 0 {
			p("%%global go_test_exclude_glob %s\n", strings.Join(globs, " "))
		}
	}
	p("\nName:           %s\n", plan.Request.Name)
	p("Version:        %s\n", plan.Request.Version)
	p("Release:        %%autorelease\n")
	p("Summary:        Go library sources for %s\n", plan.Request.Root)
	p("License:        %s\n", plan.License)
	p("URL:            %s\n", plan.Request.URL)
	collectsLicense := false
	for i, source := range plan.Sources {
		sourceURL, err := url.Parse(source.SourceURL)
		if !specSourcePathPattern.MatchString(source.FileName) || filepath.Base(source.FileName) != source.FileName ||
			!isValidSHA256(source.SHA256) || err != nil || sourceURL.Scheme != "https" || sourceURL.Host == "" || sourceURL.User != nil ||
			sourceURL.Fragment != "/"+source.FileName {
			return nil, fmt.Errorf("%s: invalid Source URL, filename or SHA256", source.Module.Path)
		}
		// The golangmodules %prep of go-rpm-macros only unpacks Sources whose
		// URL names a module proxy ZIP.
		if !moduleProxyZipPattern.MatchString(sourceURL.EscapedPath()) {
			return nil, fmt.Errorf("%s: Source URL is not a Go module proxy ZIP", source.Module.Path)
		}
		for _, license := range source.LicenseFiles {
			collectsLicense = collectsLicense || macroCollectsLicense(license)
		}
		p("# Module: %s@%s\n", source.Module.Path, source.Module.Version)
		p("#!RemoteAsset:  sha256:%s\n", source.SHA256)
		p("Source%d:        %s\n", i, source.SourceURL)
	}
	// %license below would match nothing and fail the build.
	if !collectsLicense {
		return nil, fmt.Errorf("no license file that go-rpm-macros collects; additional source material requires manual packaging")
	}
	p("\nBuildArch:      noarch\nBuildSystem:    golangmodules\n")
	if plan.Request.SkipVet {
		p("# Upstream code does not pass the go vet checks that go test runs.\n")
		p("BuildOption(check):  -vet=off\n")
	}
	p("\n")
	p("BuildRequires:  go >= %s\n", plan.GoVersion)
	p("BuildRequires:  go-rpm-macros >= 0.4\n")
	for _, dep := range plan.BuildDeps {
		p("BuildRequires:  go(%s)\n", dep)
	}
	if len(plan.PackagelessRoots) != 0 {
		p("\n# These module roots hold no Go package, so the macro does not generate them.\n")
		for _, source := range plan.Sources {
			if slices.Contains(plan.PackagelessRoots, source.Module.Path) {
				p("Provides:       go(%s) = %s\n", source.Module.Path, source.RPMVersion)
			}
		}
		if len(plan.RunDeps) != 0 {
			p("\n")
		}
	}
	for _, dep := range plan.RunDeps {
		p("Requires:       go(%s)\n", dep)
	}
	p("\n%%description\nGo library sources for the following independently versioned modules:\n")
	for _, source := range plan.Sources {
		p("- %s %s\n", source.Module.Path, source.Module.Version)
	}
	// go-rpm-macros 0.4 assembles the module ZIPs below %{go_import_path} in
	// %prep, installs them, generates Provides and runs the tests.
	p("\n%%files\n%%license _go_licenses/*\n%%{go_sys_gopath}/%%{go_import_path}\n")
	p("\n%%changelog\n%%autochangelog\n")
	return b.Bytes(), nil
}

// moduleProxyZipPattern matches what go-rpm-macros treats as a module ZIP.
var moduleProxyZipPattern = regexp.MustCompile(`/@v/[^/#]+\.zip$`)

// aggregateTestExclusions turns -skip_tests patterns into the exact and glob
// exclusion lists of the golangmodules %check. Import roots contain no glob
// characters, so a path is a glob that matches only itself. When both kinds
// are needed, only the glob list is used, so that one macro holds them all.
func aggregateTestExclusions(skips []string) (exact, globs []string) {
	for _, skip := range skips {
		if prefix, recursive := strings.CutSuffix(skip, "/..."); recursive {
			globs = append(globs, prefix, prefix+"/*")
		} else {
			exact = append(exact, skip)
		}
	}
	if len(globs) != 0 {
		return nil, append(exact, globs...)
	}
	return exact, nil
}

// macroCollectsLicense reports whether go-rpm-prep-modules copies this license
// file of a module to _go_licenses: it skips testdata, directories starting
// with an underscore, and Go files.
func macroCollectsLicense(file string) bool {
	if strings.HasSuffix(file, ".go") {
		return false
	}
	dirs := strings.Split(file, "/")
	for _, dir := range dirs[:len(dirs)-1] {
		if dir == "testdata" || strings.HasPrefix(dir, "_") {
			return false
		}
	}
	return true
}
