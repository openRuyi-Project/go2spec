package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
)

type specAssetFiles struct {
	licenseFiles []string
	readmeFile   string
}

func cleanSpecAssetPath(path string) string {
	path = filepath.ToSlash(strings.TrimSpace(path))
	path = strings.TrimLeft(path, "/")
	if path == "" || strings.HasPrefix(path, "../") || strings.Contains(path, "/../") || path == ".." {
		return ""
	}
	return path
}

func pkgsiteLicenseFilePaths(licenses []pkgsiteLicense) []string {
	topLevel := make([]pkgsiteLicense, 0, len(licenses))
	for _, license := range licenses {
		if !strings.Contains(strings.Trim(license.FilePath, "/"), "/") {
			topLevel = append(topLevel, license)
		}
	}
	if len(topLevel) > 0 {
		licenses = topLevel
	}

	seen := make(map[string]bool)
	paths := make([]string, 0, len(licenses))
	for _, license := range licenses {
		path := cleanSpecAssetPath(license.FilePath)
		if path == "" || seen[path] {
			continue
		}
		seen[path] = true
		paths = append(paths, path)
	}
	sort.Strings(paths)
	return paths
}

func getSpecAssetFilesForGopkg(gopkg string) (specAssetFiles, error) {
	info, err := getPkgsiteInfo(context.TODO(), gopkg)
	if err != nil {
		return specAssetFiles{}, err
	}

	licenses := info.Module.Licenses
	if len(licenses) == 0 {
		licenses = info.Package.Licenses
	}

	assets := specAssetFiles{
		licenseFiles: pkgsiteLicenseFilePaths(licenses),
	}
	if info.Module.Readme != nil {
		assets.readmeFile = cleanSpecAssetPath(info.Module.Readme.Filepath)
	}
	return assets, nil
}

func writeSpec(dir, gopkg, openRuyiSrc, openRuyiLib, openRuyiProgram, version string,
	pkgType packageType, u *upstream, providesPath string, conflicts []string, explicitRepoURL bool) error {

	importPath := gopkg
	if u.importPath != "" {
		importPath = u.importPath
	}
	var metadata specMetadata
	if u.metadata != nil {
		metadata = *u.metadata
	} else {
		metadata = readSpecMetadata(gopkg, "")
	}
	description, license := metadata.description, metadata.license
	longdescription := convertLongDescriptionForRPM(metadata.longDescription)

	f, err := os.Create(filepath.Join(dir, "", openRuyiSrc+".spec"))
	if err != nil {
		return err
	}
	defer f.Close()

	upstreamName := filepath.Base(gopkg)
	if regexp.MustCompile(`^v\d+$`).MatchString(upstreamName) {
		upstreamName = filepath.Base(filepath.Dir(gopkg))
	}
	repoURL := u.repoURL
	if repoURL == "" {
		repoURL = "TODO"
	}

	// BuildSystem golangmodules generates the Provides of a library package. Only
	// a custom capability, or a path that the macro skips, is written out.
	providesNote := ""
	if providesPath == "" || providesPath == importPath {
		providesPath = importPath
		if pkgType == typeLibrary {
			if u.autoProvides {
				providesPath = ""
			} else {
				providesNote = "# No importable Go package is installed at this path, so the macro does not generate it.\n"
			}
		}
	}

	// Write the spec file content

	// SPDX header
	fmt.Fprintf(f, "# SPDX-FileCopyrightText: (C) 2026 Institute of Software, Chinese Academy of Sciences (ISCAS)\n")
	fmt.Fprintf(f, "# SPDX-FileCopyrightText: (C) 2026 openRuyi Project Contributors\n")
	fmt.Fprintf(f, "#\n")
	fmt.Fprintf(f, "# SPDX-License-Identifier: MulanPSL-2.0\n")
	fmt.Fprintf(f, "\n")

	// Macros
	fmt.Fprintf(f, "%%define _name           %s\n", upstreamName)
	fmt.Fprintf(f, "%%define go_import_path  %s\n", importPath)

	if u.commitID != "" {
		fmt.Fprintf(f, "%%define commit_id %s\n", u.commitID)
	}
	fmt.Fprintf(f, "\n")

	// A library with a custom capability, such as a fork, must not provide the
	// original path as well, or it is ambiguous which package satisfies it.
	customProvides := pkgType != typeProgram && providesPath != "" && providesPath != importPath
	excludedRequires := u.replacedRegs
	if len(excludedRequires) > 0 {
		fmt.Fprintf(f, "# Upstream replaces these modules in go.mod. Imports still name the original paths.\n")
	}
	if customProvides {
		own := capabilityRegexp(importPath) + "[/)]"
		fmt.Fprintf(f, "# Provide only the path below, not the import path that other packages may own.\n")
		fmt.Fprintf(f, "%%global __provides_exclude %s\n", capabilityFilter([]string{own}))
		// Its packages import each other by the path that is no longer provided.
		excludedRequires = append(slices.Clone(excludedRequires), own)
	}
	if len(excludedRequires) > 0 {
		fmt.Fprintf(f, "%%global __requires_exclude %s\n\n", capabilityFilter(excludedRequires))
	}

	// Header
	fmt.Fprintf(f, "Name:           %s\n", openRuyiSrc)

	// Program packages may need manual naming cleanup; keep the library-form
	// name visible as a second Name line until that workflow is redesigned.
	switch pkgType {
	case typeProgram:
		fmt.Fprintf(f, "Name:           %s\n", openRuyiLib)
	}

	fmt.Fprintf(f, "Version:        %s\n", version)
	fmt.Fprintf(f, "Release:        %%autorelease\n")
	fmt.Fprintf(f, "Summary:        %s\n", description)
	fmt.Fprintf(f, "License:        %s\n", license)
	fmt.Fprintf(f, "URL:            %s\n", repoURL)
	if u.sha256 != "" {
		fmt.Fprintf(f, "#!RemoteAsset:  sha256:%s\n", u.sha256)
	} else {
		fmt.Fprintf(f, "#!RemoteAsset\n")
	}
	sourceModulePath := u.modulePath
	if sourceModulePath == "" {
		sourceModulePath = gopkg
	}
	if u.importPath != "" && (explicitRepoURL || u.importPath != sourceModulePath) {
		// The module proxy may serve other source than -repo_url, and rejects
		// forks whose go.mod declares another path.
		sourceModulePath = ""
	}
	sourceURL, err := u.sourceURLForSpec(sourceModulePath)
	if err != nil {
		log.Printf("Could not determine remote source URL for %q: %v\n", gopkg, err)
		sourceURL = "TODO"
	}
	fmt.Fprintf(f, "Source0:        %s\n", sourceURL)

	switch pkgType {
	case typeLibrary:
		fmt.Fprintf(f, "BuildArch:      noarch\n")
		fmt.Fprintf(f, "BuildSystem:    golangmodules\n")
		fmt.Fprintf(f, "\n")
	case typeProgram, typeLibraryProgram, typeProgramLibrary:
		// Its %prep unpacks the source and copies it to the GOPATH, which the
		// generated "%prep -a" section relies on.
		fmt.Fprintf(f, "BuildSystem:    golang\n")
		fmt.Fprintf(f, "\n")
	}

	fmt.Fprintf(f, "BuildRequires:  go\n")
	fmt.Fprintf(f, "BuildRequires:  go-rpm-macros >= %s\n", minGoRPMMacros)
	// go-rpm-macros generates the dependencies from the imports. It cannot see
	// that go.mod replaces a module, so name the replacements here.
	rpmBuildDeps := convertDependenciesToRPM(u.replacedOnly(u.repoDeps), u.exactModules)
	if len(rpmBuildDeps) > 0 {
		fmt.Fprintf(f, "# Upstream replaces the original modules with these.\n")
	}
	for _, dep := range rpmBuildDeps {
		fmt.Fprintf(f, "BuildRequires:  %s\n", dep)
	}
	staticRunDeps := u.replacedOnly(u.repoRunDeps)
	if customProvides {
		// __requires_exclude also drops modules released separately below importPath.
		for _, dep := range u.repoRunDeps {
			if importWithin(dep, importPath) && !slices.Contains(staticRunDeps, dep) {
				staticRunDeps = append(staticRunDeps, dep)
			}
		}
	}
	rpmRuntimeDeps := convertDependenciesToRPM(staticRunDeps, u.exactModules)

	// For different package types, write different sections
	switch pkgType {
	case typeLibrary:
		writeRPMLibraryPackage(f, providesPath, providesNote, openRuyiLib, longdescription, rpmRuntimeDeps, conflicts)
	case typeProgram:
		log.Printf("Nothing to do for program package.\n")
		if len(conflicts) > 0 {
			fmt.Fprintf(f, "\n")
			writeRPMConflicts(f, conflicts)
		}
	// TODO: what can this be used for? ExclusiveArch %%{go_arches}?
	//	writeRPMProgramPackage(f, gopkg, openRuyiProgram, longdescription)
	case typeLibraryProgram:
		writeRPMLibraryPackage(f, providesPath, providesNote, openRuyiLib, longdescription, rpmRuntimeDeps, conflicts)
		writeRPMProgramSubpackage(f, gopkg, openRuyiProgram, openRuyiSrc, description)
	case typeProgramLibrary:
		//writeRPMProgramPackage(f, gopkg, openRuyiProgram, longdescription)
		writeRPMLibrarySubpackage(f, gopkg, providesPath, openRuyiLib, openRuyiSrc, longdescription, rpmRuntimeDeps, conflicts)
	default:
		log.Fatalf("Invalid pkgType %d in writeRPMSpec(), aborting", pkgType)
	}

	if pkgType != typeLibrary {
		fmt.Fprintf(f, "\n")
	}
	fmt.Fprintf(f, "%%description\n")
	fmt.Fprintf(f, "%s\n\n", strings.TrimRight(longdescription, "\n"))

	writeRPMVendorRemoval(f, specVendorDirs(u.vendorDirs), pkgType != typeLibrary)
	if len(u.replacedRegs) > 0 {
		fmt.Fprintf(f, filteredBuildRequiresSection, capabilityFilter(u.replacedRegs))
	} else {
		fmt.Fprintf(f, "%s", generateBuildRequiresSection)
	}
	if pkgType == typeLibraryProgram || pkgType == typeProgramLibrary {
		fmt.Fprintf(f, "%s", installLibrarySection)
	}

	// %files
	writeRPMFilesSection(f, openRuyiSrc, openRuyiLib, openRuyiProgram, pkgType, metadata.assetFiles)

	// %changelog
	fmt.Fprintf(f, "%%changelog\n")
	fmt.Fprintf(f, "%%autochangelog\n\n")

	return nil
}

// minGoRPMMacros is the first go-rpm-macros version that generates go(...)
// BuildRequires and Requires.
const minGoRPMMacros = "0.5"

// This macro of go-rpm-macros expands to a %generate_buildrequires section. The
// Open Build Service recognizes the line by the beginning of its name.
const generateBuildRequiresSection = "%generate_buildrequires_go\n\n"

// filteredBuildRequiresSection drops the original paths of replaced modules.
// pipefail keeps a failure of the generator visible.
const filteredBuildRequiresSection = `%%generate_buildrequires
set -o pipefail
%%{go_generate_buildrequires} | sed -E '\@%s@d'

`

// capabilityFilter joins patterns for go(...) capabilities into one extended
// regular expression.
func capabilityFilter(patterns []string) string {
	if len(patterns) == 1 {
		return "^go[(]" + patterns[0]
	}
	return "^go[(](" + strings.Join(patterns, "|") + ")"
}

// BuildSystem golang installs only the program. This macro installs the library
// source as well and writes the .goipath files that go-rpm-macros generates its
// Provides and Requires from.
const installLibrarySection = `%install -a
# The program is already installed; keep it out of the library source.
rm -f %{_name}
%buildsystem_golangmodules_install

`

// replacedOnly returns the dependencies that are replacement paths.
func (u *upstream) replacedOnly(deps []string) []string {
	var out []string
	for _, dep := range deps {
		if u.replacedDeps[dep] {
			out = append(out, dep)
		}
	}
	return out
}

// specVendorDirs returns the vendor directories to remove in the spec, as
// sorted slash-separated paths relative to the source root. Directories below
// testdata are test fixtures and are kept; a vendor directory inside another
// one is covered by removing the outer one.
func specVendorDirs(dirs []string) []string {
	var out []string
	for _, dir := range dirs {
		dir = filepath.ToSlash(filepath.Clean(dir))
		if dir == "." || slices.Contains(strings.Split(dir, "/"), "testdata") {
			continue
		}
		out = append(out, dir)
	}
	sort.Strings(out)
	kept := out[:0]
	for _, dir := range out {
		if len(kept) > 0 && strings.HasPrefix(dir, kept[len(kept)-1]+"/") {
			continue
		}
		kept = append(kept, dir)
	}
	return kept
}

// specShellPath quotes path for the shell when needed and escapes "%" so
// that RPM does not expand it as a macro.
func specShellPath(path string) string {
	path = strings.ReplaceAll(path, "%", "%%")
	if regexp.MustCompile(`^[A-Za-z0-9._/+-]+$`).MatchString(path) {
		return path
	}
	return "'" + strings.ReplaceAll(path, "'", `'\''`) + "'"
}

// writeRPMVendorRemoval removes the vendor directories that go2spec found and
// left out of the dependency analysis. Source0 names the upstream archive,
// which still contains them; the Go macros build in GOPATH mode, where any
// vendor directory takes effect, and the golangmodules BuildSystem installs the
// whole source tree. Program builds also clean the GOPATH copy that the golang
// BuildSystem makes during %prep, as openRuyi specs do by hand.
func writeRPMVendorRemoval(f *os.File, dirs []string, program bool) {
	if len(dirs) == 0 {
		return
	}
	paths := make([]string, 0, 2*len(dirs))
	for _, dir := range dirs {
		paths = append(paths, specShellPath(dir))
	}
	if program {
		for _, dir := range dirs {
			paths = append(paths, "%{_builddir}/go/src/%{go_import_path}/"+specShellPath(dir))
		}
	}
	fmt.Fprintf(f, "%%prep -a\n")
	fmt.Fprintf(f, "# Use the distribution-provided dependencies instead of the vendored copies.\n")
	fmt.Fprintf(f, "rm -rf %s\n\n", strings.Join(paths, " "))
}

func writeRPMConflicts(f *os.File, conflicts []string) {
	for _, pkg := range conflicts {
		fmt.Fprintf(f, "# Conflicts with %s.\n", pkg)
		fmt.Fprintf(f, "# TODO: Explain why these packages cannot coexist.\n")
		fmt.Fprintf(f, "Conflicts:      %s\n", pkg)
	}
}

// For library package
func writeRPMLibraryPackage(f *os.File, providesPath, providesNote, openRuyiLib, longdesc string, deps, conflicts []string) {
	fmt.Fprintf(f, "\n")
	if providesPath != "" {
		fmt.Fprintf(f, "%sProvides:       go(%s) = %%{version}\n", providesNote, providesPath)
		fmt.Fprintf(f, "\n")
	}
	if len(conflicts) > 0 {
		writeRPMConflicts(f, conflicts)
		fmt.Fprintf(f, "\n")
	}
	// 库包的运行时依赖
	if len(deps) > 0 {
		for _, dep := range deps {
			fmt.Fprintf(f, "Requires:       %s\n", dep)
		}
		fmt.Fprintf(f, "\n")
	}
}

// For library subpackage
func writeRPMLibrarySubpackage(f *os.File, gopkg, providesPath, openRuyiLib, openRuyiSrc, longdesc string, deps, conflicts []string) {
	fmt.Fprintf(f, "\n")
	fmt.Fprintf(f, "%%package -n %s\n", openRuyiLib)
	fmt.Fprintf(f, "Summary:        Development files of %s\n", filepath.Base(gopkg))
	fmt.Fprintf(f, "Provides:       go(%s) = %%{version}\n", providesPath)
	fmt.Fprintf(f, "BuildArch:      noarch\n")
	if len(conflicts) > 0 {
		writeRPMConflicts(f, conflicts)
	}
	for _, dep := range deps {
		fmt.Fprintf(f, "Requires:       %s\n", dep)
	}
	if len(deps) == 0 {
		fmt.Fprintf(f, "\n")
	}
	fmt.Fprintf(f, "%%description -n %s\n", openRuyiLib)
	fmt.Fprintf(f, "%s\n", longdesc)
	fmt.Fprintf(f, "\n")
	fmt.Fprintf(f, "This package provides the Go source files of %s for development.\n", gopkg)
}

// For program subpackage
func writeRPMProgramSubpackage(f *os.File, gopkg, openRuyiProgram, openRuyiSrc, description string) {
	fmt.Fprintf(f, "\n")
	fmt.Fprintf(f, "%%package -n %s\n", openRuyiProgram)
	fmt.Fprintf(f, "Summary:        Executable of %s\n", filepath.Base(gopkg))
	fmt.Fprintf(f, "\n")
	fmt.Fprintf(f, "%%description -n %s\n", openRuyiProgram)
	fmt.Fprintf(f, "%s\n", description)
	fmt.Fprintf(f, "\n")
	fmt.Fprintf(f, "This package contains the %s executable.\n", filepath.Base(gopkg))
}

func writeLicenseAndDocFiles(f *os.File, assetFiles specAssetFiles, includeDoc bool) {
	if includeDoc && assetFiles.readmeFile != "" {
		fmt.Fprintf(f, "%%doc %s\n", assetFiles.readmeFile)
	}
	licenseFiles := append([]string(nil), assetFiles.licenseFiles...)
	sort.Strings(licenseFiles)
	for _, licenseFile := range licenseFiles {
		fmt.Fprintf(f, "%%license %s\n", licenseFile)
	}
}

func writeRPMFilesSection(f *os.File, openRuyiSrc, openRuyiLib, openRuyiProgram string, pkgType packageType, assetFiles specAssetFiles) {
	switch pkgType {
	case typeLibrary:
		fmt.Fprintf(f, "%%files\n")
		writeLicenseAndDocFiles(f, assetFiles, true)
		fmt.Fprintf(f, "%%{go_sys_gopath}/%%{go_import_path}\n")
		fmt.Fprintf(f, "\n")

	case typeProgram:
		fmt.Fprintf(f, "%%files\n")
		writeLicenseAndDocFiles(f, assetFiles, true)
		fmt.Fprintf(f, "%%{_bindir}/%%{_name}\n")
		fmt.Fprintf(f, "\n")

	case typeLibraryProgram:
		// 库包文件（主包）
		fmt.Fprintf(f, "%%files\n")
		writeLicenseAndDocFiles(f, assetFiles, true)
		fmt.Fprintf(f, "%%{go_sys_gopath}/%%{go_import_path}\n")
		fmt.Fprintf(f, "\n")
		// 程序子包文件
		fmt.Fprintf(f, "%%files -n %s\n", openRuyiProgram)
		writeLicenseAndDocFiles(f, assetFiles, false)
		fmt.Fprintf(f, "%%{_bindir}/%%{_name}\n")
		fmt.Fprintf(f, "\n")

	case typeProgramLibrary:
		// 程序主包文件
		fmt.Fprintf(f, "%%files\n")
		writeLicenseAndDocFiles(f, assetFiles, true)
		fmt.Fprintf(f, "%%{_bindir}/%%{_name}\n")
		fmt.Fprintf(f, "\n")
		// 库子包文件
		fmt.Fprintf(f, "%%files -n %s\n", openRuyiLib)
		writeLicenseAndDocFiles(f, assetFiles, false)
		fmt.Fprintf(f, "%%{go_sys_gopath}/%%{go_import_path}\n")
		fmt.Fprintf(f, "\n")
	}
}

func convertLongDescriptionForRPM(openRuyiSrc string) string {
	// 移除 Debian 特有的格式
	lines := strings.Split(openRuyiSrc, "\n")
	var result []string
	for _, line := range lines {
		// 移除行首空格
		line = strings.TrimPrefix(line, " ")
		// 将 "." 单独行转换为空行
		if line == "." {
			line = ""
		}
		result = append(result, line)
	}
	return strings.Join(result, "\n")
}

func convertDependenciesToRPM(goPkgs []string, exactModules map[string]bool) []string {
	// 使用 map 来去重和提取顶级包路径
	topLevelPkgs := make(map[string]bool)

	for _, goPkg := range goPkgs {
		if exactModules[goPkg] {
			topLevelPkgs[goPkg] = true
			continue
		}
		// 提取顶级包：github.com/user/repo/subpkg -> github.com/user/repo
		parts := strings.Split(goPkg, "/")
		var topLevel string

		if len(parts) >= 3 {
			// 对于大多数情况（github.com/user/repo/...），只取前三部分
			topLevel = strings.Join(parts[:3], "/")

			// 例外情况：如果第四部分以 'v' 开头（版本号），则保留第四部分
			// 例如：github.com/minio/madmin-go/v3 -> github.com/minio/madmin-go/v3
			if len(parts) >= 4 && strings.HasPrefix(parts[3], "v") {
				topLevel = strings.Join(parts[:4], "/")
			}
		} else if len(parts) > 0 {
			// 如果路径部分少于 3 个，保留整个路径
			topLevel = goPkg
		}

		topLevelPkgs[topLevel] = true
	}

	// 转换为 RPM 格式并排序
	var rpmDeps []string
	for pkg := range topLevelPkgs {
		rpmDeps = append(rpmDeps, fmt.Sprintf("go(%s)", pkg))
	}
	sort.Strings(rpmDeps)

	return rpmDeps
}
