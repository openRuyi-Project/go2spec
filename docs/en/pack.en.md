# `pack` command

[![中文](https://img.shields.io/badge/docs-%E4%B8%AD%E6%96%87-red)](../zh/pack.zh.md)
[![update command](https://img.shields.io/badge/docs-update-blue)](update.en.md)

`pack` generates an RPM spec draft and a source archive from a Go import path.

**This command creates a starting point for further maintenance, not a final package ready for direct submission. Review the generated spec before submitting it to openRuyi or building it.**

## Usage

```bash
go2spec pack [FLAG]... <go-package-importpath>
```

Example:

```bash
go2spec pack golang.org/x/net
```

## Flags

```text
-git_revision <rev>
    Check out a specified Git revision, such as a tag, branch or commit

-force_prerelease
    Package HEAD or tip instead of preferring the latest tag

-type <type>
    Select the package type: library, program, library+program or program+library

-program_package_name <name>
    Override the program package name, and the source package name where applicable

-provides <import-path>
    Override the library RPM go(import/path) Provides

-repo_url <url>
    Override the upstream Git repository URL for one package

-conflicts <rpm-name>
    Declare a conflicting RPM package name in the generated spec; may be repeated

-allow_unknown_hoster
    Allow an unknown hoster for package-name generation; review the result manually
```

### Flag restrictions

- `-combine` cannot be combined with `-git_revision`, `-force_prerelease`, `-list`, `-program_package_name`, `-allow_unknown_hoster`, `-provides`, `-repo_url` or `-conflicts`.
- `-combine` supports only the library package type: omit `-type` or use `-type library`.
- `-package_name`, `-package_version`, `-license` and `-url` are `-combine` options and are rejected without it.
- `-provides`, `-repo_url` and `-conflicts` each require exactly one package argument and cannot be combined with `-list`.

## Output

After a successful run, the current directory contains:

- `<package-name>/`, the package working directory
- `<package-name>/<package-name>.spec`, the generated RPM spec draft
- `<package-name>_<version>.orig.tar.<gz|xz>`, the upstream source archive

If the target package directory already exists and is not empty, go2spec stops to avoid overwriting existing work.

## Package types

- `library`, for Go library modules
- `program`, for command packages whose root package is `main`
- `library+program`, for projects that ship both library files and command subpackages
- `program+library`, for program-first projects that also need a library subpackage

If `-type` is omitted, go2spec infers the type from pkg.go.dev package metadata and local `go list` output.

## Revision and version selection

The RPM `Version:` is derived from the Git revision being packaged:

| Input | Resulting `Version:` |
|---|---|
| SemVer tag, such as `v1.2.3` | `1.2.3`; a pre-release such as `v1.2.3-rc1` becomes `1.2.3~rc1` |
| Pseudo-version | Kept as given, without the leading `v`, and packaged at its commit |
| Branch, commit, or `-force_prerelease` | Commit snapshot `0+git<packaging-date>.<short-hash>` (a branch or commit that a version tag points at exactly uses that tag) |
| No revision | Latest tag that contains a digit, otherwise a commit snapshot |

A tag that you request explicitly is never replaced by another version. If it cannot be converted into a valid RPM Version, for example `nightly` or `v1.2.3-foo`, `pack` stops with an error that names the tag; request a release tag, a commit or a pseudo-version instead. A tag that was only picked automatically as the latest tag and cannot be converted is skipped with a warning, and a commit snapshot of the checked-out revision is packaged instead. Before a spec is written, the final `Version:` must be non-empty and start with a digit, and may only contain letters, digits and `. _ + ~ ^`; pseudo-versions keep their existing form and are exempt from this character check.

## Custom RPM Provides

`-provides` accepts a Go import path without `go(...)` or a version. It replaces the
library's `Provides: go(...) = %{version}`. Source module declarations, Go imports,
`go_import_path`, installation paths and RPM names keep their existing behavior.
Without the flag, the original path is used.

For example, assign a custom RPM capability to the public DiscordGo project:

```bash
go2spec pack -type library -provides example.org/rpm/discordgo github.com/bwmarrin/discordgo@v0.29.0
```

The generated spec uses the specified custom Provides:

```spec
%define go_import_path  github.com/bwmarrin/discordgo
Provides:       go(example.org/rpm/discordgo) = %{version}
```

Sources are still installed under `%{go_sys_gopath}/github.com/bwmarrin/discordgo`.

For a fork not listed on pkg.go.dev, pass its repository root path directly (or
specify `-repo_url <https://...>`):

```bash
go2spec pack -type library -provides github.com/yeongaori/discordgo-fork github.com/yeongaori/discordgo-fork@v0.0.0-20260319072544-e8e546f5d532
```

`go_import_path` and the installation path still follow the fork's `go.mod`,
while `-provides` sets a separate RPM capability. `License:` is left as `TODO`
for manual review. A fork whose `go.mod` declares another module path is only
supported on GitHub and Codeberg; on other hosts the requested path must match
the module path in the repository-root `go.mod`.

## RPM Conflicts

Use `-conflicts` to explicitly declare one or more conflicting RPM package names
(repeat the flag for multiple packages). Each conflict emits a `Conflicts:`
entry with a comment placeholder for the maintainer to explain why the packages
cannot coexist.

## Go Module Replacements

When the upstream `go.mod` contains active remote `replace` directives, `pack`
maps imports from the replaced module (including subpackages) to the
replacement module's `go(...)` capability in `BuildRequires:` and, where
applicable, `Requires:`.

Supported scope:

- Only `replace` directives in the `go.mod` at the root of the packaged Module are read. They are resolved through the Go module graph with `GOWORK=off`, so only directives that are actually in effect count; `replace` directives inside dependencies, and `go.work` files, are ignored.
- A remote replacement must point to a valid module path with a canonical fixed version, such as `v1.2.3` or a pseudo-version. Otherwise (for example `v1.2`) the replacement is rejected when a package of the replaced module is imported.
- A local path replacement (`=> ./dir`) is not supported. It is rejected with an explicit error when a package of the replaced module is imported; replacements the project does not import are ignored.
- A `replace` that changes only the version, not the Module path (`X v1.0.0 => X v1.1.0`), keeps the original Module path as its capability; no replacement path is introduced. The version is not written to the RPM dependency.
- If the owning Module of an imported package cannot be determined while a `replace` could apply, `pack` fails instead of dropping the dependency.
- `-list` go.mod files and `-combine` still reject `replace`, `exclude` and `retract`.

### Nested Modules

A Go repository may contain several independently released Modules whose import paths share a prefix, for example `example.org/mono` and `example.org/mono/sdk`. `pack` does not treat an import as internal just because its path starts with the root Module path. It asks the Go command which Module provides the package: packages of the root Module are not dependencies, while packages of a separate nested Module are kept as external dependencies and use that Module's own path (or its `replace` target) in `go(...)`. If the owner of such an import cannot be determined, `pack` fails with an explicit error; for example, the nested Module is imported but missing from `go.mod`.

For example, the public project `github.com/sipeed/picoclaw` replaces
`github.com/bwmarrin/discordgo` with `github.com/yeongaori/discordgo-fork`. The
complete workflow is:

```bash
# 1. Package the fork: declare its own Provides and a Conflict with the original
go2spec pack -type library \
  -provides github.com/yeongaori/discordgo-fork \
  -conflicts go-github-bwmarrin-discordgo \
  github.com/yeongaori/discordgo-fork@v0.0.0-20260319072544-e8e546f5d532

# 2. Package picoclaw: replace generates BuildRequires: go(github.com/yeongaori/discordgo-fork)
go2spec pack github.com/sipeed/picoclaw
```

## Select separate releases for multiple Modules and combine them into one RPM

Use `-combine` to explicitly enable the new *Independent releases* mode: **each Module uses its own selected release and corresponding source, and the selected Modules are finally combined into one RPM.**

Each Module uses its specified version and corresponding Go Module Proxy Source; the Modules no longer share one repository snapshot.

```bash
# The following paths are examples; replace them with real Modules and versions.
go2spec pack \
  -combine example.org/sdk \
  -url https://example.org/sdk \
  -package_name go-example-sdk \
  -package_version 20261019 \
  example.org/sdk/a@v1.2.3 \
  example.org/sdk/b/v2@v2.0.0
```

| Flag | Meaning |
|---|---|
| `-combine <import-root>` | Common installation path and auto-Provides scan root; the root itself does not need to contain a Go package. |
| `-url <project-homepage>` | Upstream project homepage written to the spec's `URL`; required across repositories or when it cannot be inferred reliably. |
| `-package_name <name>` | Explicit RPM package name; required in combine mode. |
| `-package_version <version>` | Explicit RPM `Version`, without Epoch/Release, kept separate from the Module versions. |
| `-license <expression>` | Optional license expression reviewed by the maintainer and covering **all** selected sources; actual license files are still required. |

Before deciding which `module@version` inputs to use, maintainers can analyze a project pinned to a specific version:

```bash
go2spec module-select --format text github.com/Azure/azure-sdk-for-go/sdk/azidentity@v1.8.1
```

This command performs dependency analysis to help select Modules. See the [Module Select guide](module-select.en.md) for details. After reviewing each candidate's usage evidence and Go-selected version, pass the final selected Sources explicitly to `pack -combine`.

Each argument must be a complete `module@canonical-version`. Branches, `latest`, commits without a version, duplicate Module paths (even at different versions), path-major mismatches, and Modules outside the common root are rejected.

### Source, versions and output

After a successful run, the output directory contains only the spec. Module ZIPs are downloaded and verified in a local temporary directory, not submitted to the packaging repository. Each `SourceN` points to a fixed-version Go Module Proxy ZIP and has a corresponding `#!RemoteAsset: sha256:...` directive immediately above it. The OBS source service downloads and verifies these Sources during source preparation; the RPM build does not access the network. Source numbers are ordered by Module path, independently of argument order.

Downloads use an isolated Go module cache, `GOWORK=off` and `GOTOOLCHAIN=local`, while preserving the user's Go proxy and checksum settings. go2spec checks the downloaded Module identity, `.info`, Module declaration and the ZIP's `go.mod`, then validates the ZIP structure. Before emitting a public `SourceN`, it fetches the ZIP served by that Source URL and compares its original bytes with the locally verified ZIP. Generation fails if their hashes differ. SHA256 pins the bytes; it is not independent authentication of the upstream publisher. Source trust still depends on the configured Go proxy and checksum settings.

Private Modules matched by `GOPRIVATE`, `GONOPROXY` or `GONOSUMDB` cannot use this mode's public Go Proxy `SourceN` URLs; specifying `-license` does not bypass this restriction. The tool does not send private Module paths to the public license metadata service. The initial version does not provide a private Source workflow.

The canonical Go Module version and its RPM version mapping are recorded separately in the spec. Stable releases drop the `v`; prereleases use RPM `~`. A pseudo-version's snapshot date is the packaging date, not the commit time. `+incompatible` remains part of the Go Module identity but is omitted from the RPM version text. Go-version conversion is not guaranteed to be lossless or order-preserving; unsupported prerelease labels and snapshot formats fail explicitly rather than being silently rewritten.

The spec is published only after every input Source is verified. Existing output paths, including empty directories, are never overwritten. On Linux, if the kernel and filesystem support `RENAME_NOREPLACE`, the complete output directory is published by atomic rename; failures clean up private temporary source data. After interruption, cleanup is limited to unused staging directories carrying go2spec's ownership marker. This guarantees atomic directory publication, not explicitly crash-durable filesystem persistence; non-Linux platforms reject this publication flow. A leftover directory without a final spec is not a complete result.

### Initial support boundaries

- Each selected Module ZIP must contain a real `go.mod`, and the local Go toolchain must be sufficiently new. The tool does not download a toolchain or fabricate a `go.mod` for older Modules.
- `replace` directives are accepted only when they point at the replaced module's own directory in the same project (`..`, `../sibling`), whether or not that module is selected, or at a directory that is absent from the module source (a tripwire such as `./FORBIDDEN_DEPENDENCY`) and no selected package imports the replaced module. As in Go, a replacement of one version (`old v1.2.3 => ...`) does not apply when the module requires another version. The GOPATH build ignores them; run `%check`, because the selected sibling version may differ from the repository snapshot upstream tested against.
- Other `replace` directives, `exclude`, nested `go.mod` files without an explicit mapping, parent/child Source ownership conflicts, source-provided `.goipath` markers, and enabled Cgo files whose native dependencies cannot be safely inferred are rejected; these cases require manual packaging.
- Only conservative ordinary-file ZIPs are accepted. Symlinks, special permissions, path traversal, mismatched local/central headers, and extra fields that could make Go and system `unzip` interpret paths or file types differently are rejected.
- The target build environment requires `go-rpm-macros >= 0.3`, Go, coreutils and unzip. Spec generation or a local layout test is not acceptance.

### Native RPM acceptance

In the target RPM build environment, use the installed `go-rpm-macros >= 0.3` package after verifying its installed files, run `rpmbuild -ba` on the unmodified generated spec, and allow `%check` to run normally. Do not use `--nodeps`, `--nocheck`, locally source-loaded macros or a substitute rpmdb to bypass acceptance. At minimum, check on `x86_64` and `riscv64` that:

- OBS source service downloads and verifies every fixed Source with its `#!RemoteAsset`; the RPM build does not access the network.
- The number and Name, Version, Release and Arch of the owning binary RPMs match expectations.
- The RPM payload matches the expected files extracted from every fixed Source; the `.goipath` marker set and bytes are correct and belong to the intended RPM.
- Each `go(import/path)` capability in the RPM header has the correct Module version; undelivered source, command, example or test-only packages do not produce fictitious capabilities.
- `%check` and fixture tests actually pass; all license files are retained, with no overwritten, missing or unexpected files.

The repository includes a reproducible fixture test and native acceptance script. In the clean openRuyi build environment, create a fresh temporary workspace, export the fixture with the normal Go test, then run the native script:

```bash
native_tmp=$(mktemp -d)
fixture_dir="$native_tmp/fixture"
build_dir="$native_tmp/build"
GO2SPEC_NATIVE_FIXTURE_DIR="$fixture_dir" go test -run '^TestAggregateNativeFixture$' -count=1 .
bash tests/native-combine.sh "$fixture_dir" "$build_dir"
```

The fixture test creates the spec, fixed source ZIPs, expected Provides and expected test list in `fixture_dir`. The native script checks the installed and unmodified macro RPM, runs `rpmbuild -ba` with `%check` enabled, and audits RPM metadata, payload files, `.goipath` markers, licenses and test results. `PASS` with exit status 0 means native acceptance succeeded. `BLOCKED` with exit status 2 means prerequisites were unavailable and acceptance was not performed; it is not a pass. `FAIL` indicates an acceptance failure. Preserve the resulting build directory and logs for review.

### Licenses, dependencies and build review

Without `-license`, metadata is retrieved for each **pinned Module version**, and the contents of every detected license file are checked (with CRLF normalization only). Missing or inconsistent files are errors. Use `-license` only after manually reviewing the licenses for all source code. `LICENSE`, `LICENCE`, `COPYING`, `NOTICE`, and filename variants with dots, hyphens or underscores are recognized; each Module's licenses are placed in a separate subdirectory to prevent multiple `LICENSE` files from overwriting one another.

Dependency analysis scans Linux `amd64` and `riscv64` imports separately, using the local Go command's release/tool build tags and baseline CPU features, while clearing custom `GOFLAGS` and `GOEXPERIMENT`. For a noarch combined package, the library-package, BuildRequires and Requires sets for both architectures must match; any architecture difference fails explicitly. Dependencies used only by tests, commands or examples go into BuildRequires; if a delivered library also needs them, they go into Requires.
