# `repo-query` command

`repo-query` answers a specific question: **Does an RPM package in the specified distribution, repository and architecture provide this Go package import path?** A Provider is an RPM package that provides the requested Go package capability.

## The simplest query

First specify the distribution, repository URL, architecture and the full Go package capability to check:

```bash
go2spec repo-query \
  --distro openruyi \
  --repository https://repo.build.openruyi.cn/openruyi/x86_64/ \
  --arch x86_64 \
  'go(aead.dev/mem)'
```

`go(aead.dev/mem)` is a capability. It represents a Go package import path provided by an RPM.

You can query several capabilities in one command:

```bash
go2spec repo-query \
  --distro openruyi \
  --repository https://repo.build.openruyi.cn/openruyi/x86_64/ \
  --arch x86_64 \
  --format text \
  'go(aead.dev/mem)' \
  'go(golang.org/x/sys/unix)'
```

`--repository` can be an HTTPS repository root URL. You can also provide a repository name and pass its URL separately:

```bash
go2spec repo-query \
  --distro openruyi \
  --repository openruyi-x86_64 \
  --repository-url https://repo.build.openruyi.cn/openruyi/x86_64/ \
  --arch x86_64 \
  'go(aead.dev/mem)'
```

`--distro`, `--repository` and `--arch` must all be specified. The command does not use the development machine's rpmdb as a substitute for the target repository.

## Check dependencies from a generated spec

`--spec` reads the Go `BuildRequires` (packages needed at build time) and `Requires` (packages needed after installation) written in the spec, then queries them for the architecture you specify.

Specs with `%generate_buildrequires_go` do not list these dependencies. Let `pack` write them to a file with `-write_deps go-example-sdk.deps`, and pass that file to `--spec`. If you pass such a spec itself, the command checks the dependencies it still lists, reports the rest as `unknown`, and exits with a non-zero status.

```bash
go2spec repo-query \
  --distro openruyi \
  --repository https://repo.build.openruyi.cn/openruyi/x86_64/ \
  --arch x86_64 \
  --spec go-example-sdk.deps \
  --format text
```

You can also provide an explicit RPM version requirement:

```bash
go2spec repo-query \
  --distro openruyi \
  --repository https://repo.build.openruyi.cn/openruyi/x86_64/ \
  --arch x86_64 \
  --require 'go(aead.dev/mem)>=0:0.2.0' \
  --format text
```

Here `0:0.2.0` is an RPM EVR: `0` is the Epoch and `0.2.0` is the Version. The tool compares an RPM Provide EVR only when `--require` is explicitly supplied. A Go Module version cannot be used directly as an RPM version.

## How to read the result

Common statuses are:

| Status | Meaning for users |
|---|---|
| `satisfied` | An exact Provider was found and meets the RPM version requirement you specified. |
| `present-no-version-requirement` | A Provider was found; you did not request an RPM version comparison, so this only means “present.” |
| `version-insufficient` | There is one Provider, but it does not meet the explicit RPM version requirement. |
| `missing` | No exact capability was found among packages for the selected architecture or `noarch`. |
| `multiple-providers` | Multiple Providers were found. The tool will not choose one; JSON `provider_checks` lists the version result for each. |
| `unknown` | The tool cannot safely decide, for example because version data is incomplete, the RPM comparator is unavailable, or a spec condition/macro cannot be parsed. Check the report's `reason`. |

Example text output:

```text
Repository: openruyi/x86_64 (openruyi)
Base URL: https://repo.build.openruyi.cn/openruyi/x86_64/
Architecture: x86_64

[present-no-version-requirement] explicit: go(aead.dev/mem)
  reason: an exact provider exists, but no RPM EVR requirement was supplied
  provider: go-aead-dev-mem.noarch EVR=0.2.0-3.28.or provide=0.2.0 ...
```

The example only shows the output format; the actual Provider and version depend on the repository snapshot you query. **`present-no-version-requirement` does not confirm version compatibility.** `missing` only means that no matching capability was found in the selected repository snapshot and architecture; it does not mean the upstream Go Module does not exist.

## Optional: verify the repository signature

If the distribution provides repository signatures, pass a local keyring already trusted by the maintainer and require verification:

```bash
go2spec repo-query \
  --distro openruyi \
  --repository https://repo.build.openruyi.cn/openruyi/x86_64/ \
  --arch x86_64 \
  --gpg-keyring /usr/share/pki/rpm-gpg/RPM-GPG-KEY-openruyi-obs \
  --require-signature \
  'go(aead.dev/mem)'
```

The keyring should come from a distribution source you trust; go2spec does not download or automatically trust remote keys. Without `--require-signature`, the result says `signature-not-requested`; it cannot be used to claim that the repository origin was authenticated.

## Result format and reproducibility

- The default `--format text` is intended for people; use `--format json` for scripts.
- The report records the distribution, repository URL, architecture, repomd revision/hash, primary metadata checksums/sizes and signature state.
- JSON dependencies and Providers have stable ordering, so results for the same inputs can be compared.

## Optional: record a Go Module source version

`--module-require` associates a Go Module source version with the package query; it does not convert the Go version to an RPM version. Use it together with a capability/version query:

```bash
go2spec repo-query \
  --distro openruyi \
  --repository https://repo.build.openruyi.cn/openruyi/x86_64/ \
  --arch x86_64 \
  --require 'go(example.org/sdk/sub)' \
  --module-require example.org/sdk@v1.2.3 \
  --format json
```

If different versions are specified for the same Module path, the tool reports a conflict instead of choosing one based on argument order.

## `--spec` parsing scope

For `--spec`, the command processes literal `BuildRequires` and `Requires` for the specified `--arch`. Simple `%ifarch`, `%ifnarch`, comma- or whitespace-separated architecture lists, and `%else` branches are evaluated for the target architecture.

The tool does not execute RPM macros or fully expand a spec. Macro-based dependencies and ordinary `%if` conditions that cannot be safely evaluated are reported as `unknown` and cause a non-zero exit.

`repo-query` reads the repository's RPM-MD `primary` package listing (it does not download individual RPMs), matches full package capabilities, and considers only binary packages for the target architecture and `noarch`. The package listing currently supports XML and gzip formats; other formats produce an explicit error. A compressed checksum and size are required; if the repository provides `open-checksum` or `open-size`, those are verified, and decompression remains size-limited when either field is absent.
