# Packaging workflow

[![中文](https://img.shields.io/badge/docs-%E4%B8%AD%E6%96%87-red)](../zh/pack-workflow.zh.md)

This document uses `azidentity` from the Azure SDK as an example to describe how to package a multi-module Go project with go2spec.
For full documentation of each command, see [Module selection](module-select.en.md), [pack](pack.en.md) and [repo-query](repo-query.en.md).

## Overview

Packaging a multi-module project takes four steps:

1. Use `module-select` to analyze the project and get candidate modules;
2. Based on how each candidate is used, choose the modules to put into one RPM;
3. Use `pack -combine` to generate the spec;
4. Use `repo-query` to check whether the dependencies are available in the openRuyi repositories.

## Analyze the project

`module-select` takes one pinned module and analyzes the packages it actually imports on `amd64` and `riscv64`.

```bash
go2spec module-select --format text \
  github.com/Azure/azure-sdk-for-go/sdk/azidentity@v1.8.1
```

This example reports 36 candidates, grouped by usage label as follows:

| Label | Count | Examples |
|---|---:|---|
| Includes `production-import` | 4 | `azcore`, `internal`, MSAL, `golang.org/x/crypto` |
| Only `test-import`, or `test-import,transitive` | 5 | `azidentity/cache`, `testify`, `go-redis/v9` |
| Only `transitive` | 9 | `golang.org/x/net`, `golang.org/x/text` |
| `declared-unused` | 3 | `microsoft-authentication-extensions-for-go/cache` |
| `graph-only` | 15 | `golang.org/x/tools`, `gopkg.in/check.v1` |

Three of the candidates share the `github.com/Azure/azure-sdk-for-go/sdk` root with `azidentity`:

```text
[production-import,test-import] .../sdk/azcore@v1.17.0 (root go.mod direct: v1.17.0)
[test-import] .../sdk/azidentity/cache@v0.3.1 (root go.mod direct: v0.3.1)
[production-import,test-import,transitive] .../sdk/internal@v1.10.0 (root go.mod direct: v1.10.0)
```

## Choose the modules

`pack -combine` only accepts modules under the same import root.
Other candidates should be treated as external dependencies provided by other packages.

This example chooses the following modules:

| Module | Version | Reason |
|---|---|---|
| `azidentity` | `v1.8.1` | The project itself |
| `azcore` | `v1.17.0` | Imported directly by production code |
| `internal` | `v1.10.0` | Imported directly by production code |
| `azidentity/cache` | `v0.3.1` | Imported only by tests, but from the same repository, so it is shipped together |

Note that:

- The project itself does not appear in the candidate list and must be added manually.
- A chosen module brings in its own dependencies.
  For example, `microsoft-authentication-extensions-for-go` is `declared-unused` in the report because `azidentity` itself does not use it; but `cache` does, so it appears in the generated spec.
- MSAL, `golang.org/x/*`, `testify` and other candidates are not put into this package.
  They can be added later if another project needs them.

## Generate the spec

```bash
go2spec pack \
  -combine github.com/Azure/azure-sdk-for-go/sdk \
  -url https://github.com/Azure/azure-sdk-for-go \
  -package_name go-github-azure-azure-sdk-for-go \
  -package_version 20261130 \
  -write_deps azure-sdk.deps \
  github.com/Azure/azure-sdk-for-go/sdk/azidentity@v1.8.1 \
  github.com/Azure/azure-sdk-for-go/sdk/azcore@v1.17.0 \
  github.com/Azure/azure-sdk-for-go/sdk/internal@v1.10.0 \
  github.com/Azure/azure-sdk-for-go/sdk/azidentity/cache@v0.3.1
```

The command generates `go-github-azure-azure-sdk-for-go/go-github-azure-azure-sdk-for-go.spec`, and lists the dependencies in `azure-sdk.deps`.
The start of the spec looks like this:

```spec
%global go2spec_combine 1
%global go_import_path github.com/Azure/azure-sdk-for-go/sdk

%global go_submodules %{expand:
github.com/Azure/azure-sdk-for-go/sdk/azcore 1.17.0
github.com/Azure/azure-sdk-for-go/sdk/azidentity 1.8.1
github.com/Azure/azure-sdk-for-go/sdk/azidentity/cache 0.3.1
github.com/Azure/azure-sdk-for-go/sdk/internal 1.10.0
}

Name:           go-github-azure-azure-sdk-for-go
Version:        20261130
...
# Module: github.com/Azure/azure-sdk-for-go/sdk/azcore@v1.17.0
#!RemoteAsset:  sha256:c95138b1a47c41965adc4d70ef708142902bd7867918080d458cc905a8c75dff
Source0:        https://proxy.golang.org/github.com/!azure/azure-sdk-for-go/sdk/azcore/@v/v1.17.0.zip#/module-0-v1.17.0.zip
...
```

When reviewing the generated spec, check that:

- `Version` is the version of the whole RPM; this example uses a date.
  Each module's version is recorded in `go_submodules`, and the `go(...)` Provides use the module versions.
- `SourceN` entries are numbered by sorted module path, independent of the order of command-line arguments.
- Each `#!RemoteAsset` is on the line directly above its `SourceN`.
- The spec contains `%generate_buildrequires_go` instead of a list of `go(...)` dependencies.
  In `azure-sdk.deps`, dependencies used only by tests, such as `testify` and `go-redis/v9`, appear only as `BuildRequires`.
  This example has 17 Go `BuildRequires` and 10 `Requires`.

## Check dependencies

Use `repo-query` to read the dependencies from `azure-sdk.deps` and look them up in the openRuyi repositories.
It is recommended to verify the repository signature with the openRuyi OBS key and query both architectures:

```bash
for arch in x86_64 riscv64; do
  go2spec repo-query \
    --distro openruyi \
    --repository https://repo.build.openruyi.cn/openruyi/$arch/ \
    --arch $arch \
    --gpg-keyring RPM-GPG-KEY-openruyi-obs.gpg --require-signature \
    --spec azure-sdk.deps \
    --format text
done
```

When queried on November 30, 2026, both architectures gave the same result: of 27 dependencies, 15 were present and 12 were `missing`.
After merging duplicates between `BuildRequires` and `Requires`, the missing dependencies are:

| Missing capability | Reason |
|---|---|
| `microsoft-authentication-extensions-for-go/cache`, `.../cache/accessor`, `.../cache/accessor/file` | No such package in the repository |
| `github.com/redis/go-redis/v9` | No such package in the repository; used by `example_redis_test.go` in `azidentity` |
| `golang.org/x/crypto/pkcs12`, `golang.org/x/net/http2`, `golang.org/x/text/message` | The package exists but only provides its root path, e.g. `go(golang.org/x/crypto) = 0.57.0` |

## Handle missing dependencies

The three kinds of missing dependencies are handled as follows:

- **Packages that only provide the root path**: no new package is needed.
  Once these packages are rebuilt with `go-rpm-macros >= 0.3`, they automatically provide capabilities for their subpackages.
- **Packages not in the repository**: they need to be packaged separately, for example `go-redis/v9`.
  After packaging, run `repo-query` again, until no dependencies are missing.
- **Dependencies used only by one chosen module**: consider not choosing that module.
  For example, without `azidentity/cache`, `microsoft-authentication-extensions-for-go` is no longer needed.

Until the dependencies are available, building this package on OBS results in `unresolvable`.
Once they are available, build it in a personal project following [openRuyi build platform tips](https://openruyi.cn/docs/guide/build-platform-tips), and check the resulting RPMs.

## References

- [Golang packaging guidelines](https://openruyi.cn/docs/guide/packaging-guidelines/languages/Golang)
- [Using remoteassetify.py](https://openruyi.cn/docs/guide/remoteassetify-usage-guide)
- [Module selection](module-select.en.md)
- [pack command](pack.en.md)
- [repo-query command](repo-query.en.md)
