# go2spec

[![Status](https://img.shields.io/badge/status-active_development-orange)](#overview)
[![License](https://img.shields.io/badge/license-BSD--3--Clause-blue)](LICENSE)
[![Language](https://img.shields.io/badge/docs-English-blue)](README.md)
[![中文文档](https://img.shields.io/badge/docs-%E4%B8%AD%E6%96%87-red)](README.zh.md)

## Overview

go2spec is a Go package helper for the openRuyi RPM packaging workflow. It collects upstream metadata from the Go ecosystem, generates source archives, and writes RPM spec files.

## Installation

### Build From Source

```bash
git clone <go2spec-repo-url>
cd go2spec
go build -o go2spec .
```

Run it with:

```bash
./go2spec help
```

## Quick Start

### Generate a spec

```bash
go2spec pack golang.org/x/net
```

The command creates a file layout similar to this in the current directory:

```text
go-golang-x-net/
go-golang-x-net/go-golang-x-net.spec
go-golang-x-net_<version>.orig.tar.<gz|xz>
```

### Combine separately versioned modules

`pack -combine <import-root> -url <project-homepage> -package_name <name> -package_version <version>`
combines explicit `module@version` inputs into **one library source RPM spec**. Each `SourceN`
uses a fixed Go Module Proxy URL with a `#!RemoteAsset` checksum; OBS source services download
these archives during source preparation, so ZIPs are not committed to the packaging repository.
Ordinary multiple-argument packing remains separate packages.

See [combined packing, output and initial limits](docs/en/pack.en.md#select-separate-releases-for-multiple-modules-and-combine-them-into-one-rpm).
Generated specs require `go-rpm-macros >= 0.5`, whose macros generate the `go(...)` dependencies
during the build and, for combined specs, prepare, install and test the modules. Review the
spec and the build result manually. The legacy
updater refuses them, including in dry-run mode.

### Review candidates for a multi-Module package

`module-select` analyzes one explicitly pinned Go module and reports Go-selected dependency modules, versions and actual package-import evidence. It is advisory: nested modules are not scanned as part of the project's source tree, candidates are not automatically selected for a package, and no spec is created or updated.

```bash
go2spec module-select --format text github.com/Azure/azure-sdk-for-go/sdk/azidentity@v1.8.1
```

Review candidates, then explicitly pass the chosen `module@version` sources to `pack -combine`. See the [module selection guide](docs/en/module-select.en.md) for the public Azure example and scope limitations. Safe updates to existing combined specs are not implemented; the legacy updater continues to refuse them.

### Diagnose dependencies against an RPM repository

`repo-query` checks exact `go(import/path)` capabilities in an explicitly selected RPM repository and architecture. It does not use the host rpmdb, modify specs, or treat Go Module versions as RPM EVR versions.

```bash
go2spec repo-query \
  --distro openruyi \
  --repository https://repo.build.openruyi.cn/openruyi/x86_64/ \
  --arch x86_64 \
  --require 'go(aead.dev/mem)>=0:0.2.0' \
  --format text
```

Generated specs do not list their `go(...)` dependencies. Write them to a file with `pack -write_deps FILE` and check that file with `--spec FILE`. See [repository query documentation](docs/en/repo-query.en.md) for metadata checks, signature policy, result states, and reproducibility.

### Check existing spec updates without writing files

```bash
go2spec update -n /path/to/SPECS
```

`update` scans `/path/to/SPECS/go-*/*.spec`, then checks the latest upstream version.

### Run updates concurrently

```bash
go2spec update -j 4 /path/to/SPECS
```

> Always run dry run mode first before modifying real spec files.

## Documentation

| Area | English | Chinese |
|---|---|---|
| Main README | [README.md](README.md) | [README.zh.md](README.zh.md) |
| Packaging example | [docs/en/pack-workflow.en.md](docs/en/pack-workflow.en.md) | [docs/zh/pack-workflow.zh.md](docs/zh/pack-workflow.zh.md) |
| `module-select` command | [docs/en/module-select.en.md](docs/en/module-select.en.md) | [docs/zh/module-select.zh.md](docs/zh/module-select.zh.md) |
| `pack` command | [docs/en/pack.en.md](docs/en/pack.en.md) | [docs/zh/pack.zh.md](docs/zh/pack.zh.md) |
| `repo-query` command | [docs/en/repo-query.en.md](docs/en/repo-query.en.md) | [docs/zh/repo-query.zh.md](docs/zh/repo-query.zh.md) |
| `update` command | [docs/en/update.en.md](docs/en/update.en.md) | [docs/zh/update.zh.md](docs/zh/update.zh.md) |

## Contributing

- Read the [openRuyi Code of Conduct](https://openruyi.cn/governance/legal/code-of-conduct) and agree to follow it.
- Read the [AI-assisted Contribution Policy](https://openruyi.cn/governance/policy/ai-contribution-policy), and note that this Pull Request contains substantial AI-assisted content when applicable.

## License

go2spec uses the BSD-3-Clause license. See [LICENSE](LICENSE).
