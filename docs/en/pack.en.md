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

## Custom RPM Provides

go-rpm-macros generates `go(...)` for every importable package of a library when the
RPM is built, so a library spec normally has no handwritten `Provides`. go2spec writes
one, with a comment, only if no importable package is installed at `go_import_path`
(no Go files, only tests, or a `main` package), because the macro skips such a path.
The whole Source is installed there, so this is about the top directory of the Source,
even when a package below the module root was requested.
`library+program` and `program+library` specs do not use the `golangmodules` BuildSystem
and always have a handwritten `Provides`.

`-provides` accepts a Go import path without `go(...)` or a version, and writes
`Provides: go(...) = %{version}` for it. Source module declarations, Go imports,
`go_import_path`, installation paths and RPM names keep their existing behavior, and
the macro still generates the original paths.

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

Proxy ZIPs are only needed to combine several Modules, because they provide the clean source of each one. `-combine` therefore requires at least two Modules. For a single Module, use plain `go2spec pack <module@version>`, which keeps the upstream repository archive as `Source0`, except for Modules in a repository subdirectory.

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
| `-combine <import-root>` | Common installation path and auto-Provides scan root; the root itself does not need to contain a Go package. A selected module that has libraries but no package at its own path gets an explicit `Provides`, because single-module specs depend on module paths. |
| `-url <project-homepage>` | Upstream project homepage written to the spec's `URL`; required across repositories or when it cannot be inferred reliably. |
| `-package_name <name>` | Explicit RPM package name; required in combine mode. |
| `-package_version <version>` | Explicit RPM `Version`, without Epoch/Release, kept separate from the Module versions. |
| `-license <expression>` | Optional license expression reviewed by the maintainer and covering **all** selected sources; actual license files are still required. |
| `-skip_tests <import-path>` | Optional and repeatable: leave this package, or every package below a prefix ending in `/...`, out of `%check`. Dependencies that only its tests, commands or examples need are not added to `BuildRequires`. Runtime `Requires` of delivered libraries are never dropped. |
| `-skip_vet` | Optional: run `%check` without the `go vet` checks that `go test` runs by default, by writing `BuildOption(check): -vet=off`. Use it only when upstream code fails `go vet`; tests still run. |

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

- The local Go toolchain must be sufficiently new; the tool does not download one. A Module ZIP without `go.mod` is accepted only when the proxy serves exactly the one-line `go.mod` that Go synthesizes for such a source tree.
- `replace` and `exclude` directives are ignored, as Go itself does for every module other than the main one: the combined RPM ships library source, and its users resolve the original modules. A warning is printed for `exclude`, for a `replace` with another module or version, and for a local directory that is not the replaced module itself, because upstream tests against that variant; `%check` must pass with the original module. A `replace` that points at a directory absent from the module source (a tripwire such as `./FORBIDDEN_DEPENDENCY`) is still an error when a selected package imports the replaced module. This differs from single-module `pack`, which maps remote replacements to the replacement's capability.
- Nested `go.mod` files without an explicit mapping, parent/child Source ownership conflicts, source-provided `.goipath` markers, and enabled Cgo files that name a library through `pkg-config` or linker flags are rejected; Cgo files without one only need the C toolchain and are accepted; these cases require manual packaging.
- Only conservative ordinary-file ZIPs are accepted. Symlinks, special permissions, path traversal, mismatched local/central headers, and extra fields that could make Go and system `unzip` interpret paths or file types differently are rejected.
- The target build environment requires `go-rpm-macros >= 0.4`. The spec has no `%prep`, `%build`, `%install` or `%check`: the `golangmodules` BuildSystem of go-rpm-macros places each module ZIP at its import path, installs the tree, generates the Provides and runs the tests. `-skip_tests` becomes `go_test_exclude`, or `go_test_exclude_glob` once a prefix is given, and license files are packaged from `_go_licenses`. Spec generation or a local layout test is not acceptance.

### Native RPM acceptance

In the target RPM build environment, use the installed `go-rpm-macros >= 0.4` package after verifying its installed files, run `rpmbuild -ba` on the unmodified generated spec, and allow `%check` to run normally. Do not use `--nodeps`, `--nocheck`, locally source-loaded macros or a substitute rpmdb to bypass acceptance. At minimum, check on `x86_64` and `riscv64` that:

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

Without `-license`, metadata is retrieved for each **pinned Module version**, and the contents of every detected license file are checked (with CRLF normalization only). Missing or inconsistent files are errors. Use `-license` only after manually reviewing the licenses for all source code. `LICENSE`, `LICENCE`, `COPYING`, `NOTICE`, and filename variants with dots, hyphens or underscores are recognized; each Module's licenses are placed in a separate subdirectory to prevent multiple `LICENSE` files from overwriting one another. A nested Module without a license file is accepted when its closest selected parent Module with a license comes from the same repository according to the proxy metadata; it is then covered by that license.

Dependency analysis scans Linux `amd64` and `riscv64` imports separately, using the local Go command's release/tool build tags and baseline CPU features, while clearing custom `GOFLAGS` and `GOEXPERIMENT`. For a noarch combined package, the library-package, BuildRequires and Requires sets for both architectures must match; any architecture difference fails explicitly. Dependencies used only by tests, commands or examples go into BuildRequires; if a delivered library also needs them, they go into Requires.
