# pack 命令

[![English](https://img.shields.io/badge/docs-English-blue)](../en/pack.en.md)
[![update 命令](https://img.shields.io/badge/docs-update-blue)](update.zh.md)

`pack` 根据 Go import path 生成 RPM spec 初稿和源码归档。

**该命令用于生成可继续维护的起点，不是最终可直接提交的包，提交到 openRuyi 或用于构建前必须人工 review 生成的 spec。**

## 用法

```bash
go2spec pack [FLAG]... <go-package-importpath>
```

示例：

```bash
go2spec pack golang.org/x/net
```

## 参数

```text
-git_revision <rev>
    checkout 指定 git revision，例如 tag、branch 或 commit

-force_prerelease
    打包 HEAD 或 tip，而不是优先选择最新 tag

-type <type>
    选择包类型，支持 library、program、library+program 和 program+library

-program_package_name <name>
    覆盖程序包名，适用时也覆盖源包名

-provides <import-path>
    覆盖库包的 RPM go(import/path) Provides

-repo_url <url>
    覆盖单个包的 Git 源码仓库地址

-conflicts <rpm-name>
    在生成的 spec 中声明冲突的 RPM 包名（可重复指定）

-allow_unknown_hoster
    允许未知 hoster 参与包名生成，生成结果必须人工检查
```

### 参数限制

- `-combine` 不能与 `-git_revision`、`-force_prerelease`、`-list`、`-program_package_name`、`-allow_unknown_hoster`、`-provides`、`-repo_url`、`-conflicts` 混用。
- `-combine` 仅支持 library 包类型：不传 `-type`，或使用 `-type library`。
- `-package_name`、`-package_version`、`-license` 和 `-url` 是 `-combine` 的选项，不带 `-combine` 时会被拒绝。
- `-provides`、`-repo_url` 和 `-conflicts` 均要求只提供一个 package 参数，且不能与 `-list` 混用。

## 输出

执行成功后会在当前目录创建：

- `<package-name>/`，package 工作目录
- `<package-name>/<package-name>.spec`，生成的 RPM spec 初稿
- `<package-name>_<version>.orig.tar.<gz|xz>`，上游源码归档

如果目标 package 目录已存在且非空，go2spec 会停止执行，以避免覆盖已有工作。

依赖分析会忽略上游的 `vendor/` 目录。源码中含有 `vendor/` 时，spec 会生成 `%prep -a` 段，用 `rm -rf` 逐一删除这些目录，使构建和安装的源码都改用发行版提供的依赖包：Go 宏在 GOPATH 模式下构建，任何层级的 vendor 目录都会生效，库包还会安装整个源码树。程序包的 spec 还会删除 golang BuildSystem 复制到 GOPATH 中的那份。`testdata` 下的 vendor 目录是测试数据，会保留。`Source0` 指向的上游归档仍包含这些目录，只清理本地归档并不能改变实际构建的内容。

## 包类型

- `library`，适合 Go library module
- `program`，适合根 package 为 `main` 的命令包
- `library+program`，适合同时发布库文件和命令子包的项目
- `program+library`，适合以程序为主，同时需要库子包的项目

`library` 的 spec 使用 `BuildSystem: golangmodules`，其余类型使用 `BuildSystem: golang`，后者只构建并安装根 package 中的命令。命令位于子目录时，以及混合类型的库文件，需要手工补全 `%build` 和 `%install`。

不传 `-type` 时，go2spec 会根据 pkg.go.dev package 元数据和本地 `go list` 输出推断类型。

## Revision 与版本选择

RPM 的 `Version:` 由所打包的 Git revision 决定：

| 输入 | 生成的 `Version:` |
|---|---|
| SemVer tag，如 `v1.2.3` | `1.2.3`；预发布版本如 `v1.2.3-rc1` 变为 `1.2.3~rc1` |
| Pseudo-version | 转换为 RPM snapshot 版本，并打包其对应 commit：`v0.0.0-<时间>-<hash>` 变为 `0+git<打包日期>.<短 hash>`，`v1.2.4-0.<时间>-<hash>` 变为 `1.2.4~git<打包日期>.<短 hash>` |
| Branch、commit 或 `-force_prerelease` | Commit snapshot：`0+git<打包日期>.<短 hash>`（若某个版本 tag 恰好指向该 branch 或 commit，则使用该 tag） |
| 未指定 revision | 含数字的最新 tag，否则使用 commit snapshot |

显式指定的 tag 不会被其他版本悄悄替换。如果它无法转换为有效的 RPM Version（例如 `nightly`、`v1.2.3-foo`），`pack` 会报错并指出该 tag，请改用正式版本 tag、commit 或 pseudo-version。若 tag 只是自动选出的“最新 tag”且无法转换，则会输出警告并跳过，改为打包当前检出 revision 的 commit snapshot。写出 spec 之前，最终的 `Version:` 必须非空、以数字开头，且只包含字母、数字和 `. _ + ~ ^`。Pseudo-version 同样适用；预发布标签含连字符的 pseudo-version（如 `v1.2.3-alpha-beta.0.<时间>-<hash>`）会明确报错。

## 自定义 RPM Provides

构建 RPM 时，go-rpm-macros 会为库中每个可导入的 package 生成 `go(...)`，所以库包的 spec
通常不需要手写 `Provides`。只有安装后 `go_import_path` 处没有可导入的 package（没有 Go 文件、
只有测试，或是 `main` package）时，go2spec 才写出一行并附上注释，因为宏会跳过这样的路径。
整个 Source 都会安装到该路径，所以看的是 Source 的顶层目录，即使请求的是 module 根目录之下的 package。
`library+program` 和 `program+library` 的 spec 不使用 `golangmodules` BuildSystem，始终手写 `Provides`。

`-provides` 接受一个 Go import path，不包含 `go(...)` 或版本，并为它写出
`Provides: go(...) = %{version}`。源码中的 module 声明、Go imports、`go_import_path`、
安装路径和 RPM 包名保持原有行为。spec 会用 `__provides_exclude` 去掉宏生成的原路径 Provides，
只留下指定的路径，这样 Fork 和原包不会同时满足同一个 `go(...)`。

例如，为公开项目 DiscordGo 声明一个自定义 RPM capability：

```bash
go2spec pack -type library -provides example.org/rpm/discordgo github.com/bwmarrin/discordgo@v0.29.0
```

生成出的 spec 将使用提供的自定义 Provides：

```spec
%define go_import_path  github.com/bwmarrin/discordgo
Provides:       go(example.org/rpm/discordgo) = %{version}
```

源码仍安装到 `%{go_sys_gopath}/github.com/bwmarrin/discordgo`。

对于未被 pkg.go.dev 收录的 Fork，可直接传入仓库根路径（或用 `-repo_url <https://...>` 指定仓库地址）：

```bash
go2spec pack -type library -provides github.com/yeongaori/discordgo-fork github.com/yeongaori/discordgo-fork@v0.0.0-20260319072544-e8e546f5d532
```

`go_import_path` 与安装路径仍按 Fork 的 `go.mod` 生成，`-provides` 用于声明独立的 RPM capability，`License:` 保留为 `TODO` 由维护者补充。`go.mod` 声明了其他模块路径的 Fork 仅支持 GitHub 和 Codeberg；其他托管平台上，请求路径必须与仓库根目录 `go.mod` 中的模块路径一致。

## 指定 RPM Conflicts

通过 `-conflicts` 显式指定一个或多个存在冲突的 RPM 包名（多个包可重复传参），会在生成的 spec 中写出对应的 `Conflicts:` 及注释模板，由维护者补充具体冲突原因。

## 自动生成的依赖

生成的 spec 不再列出 `go(...)` 依赖，只有一行 `%generate_buildrequires_go`，由 go-rpm-macros 0.5 及以上版本在构建时根据 import 生成 `BuildRequires` 和 `Requires`。OBS 靠这一行开头的名字识别它，不要把它包进别的宏里。

`Requires` 来自 go-rpm-macros 安装库时写出的 `.goipath` 文件。所以 `library+program` 和 `program+library` 的 spec 会在 `%install -a` 中用 `%buildsystem_golangmodules_install` 安装源码。如果要改写这一段，请保留这个宏，只用 `cp` 复制会丢失 `Requires`。程序不在源码顶层目录时，仍需手写 `%build`。

如果想在构建前检查目标仓库是否已有这些包，可以使用 `-write_deps`：

```bash
go2spec pack -write_deps mem.deps aead.dev/mem@v0.2.0
go2spec repo-query --distro openruyi --arch x86_64 \
  --repository https://repo.build.openruyi.cn/openruyi/x86_64/ --spec mem.deps
```

文件里是 x86_64 和 riscv64 两个架构依赖的并集，因为 go-rpm-macros 也按并集生成，所以同一个文件可以配合任一 `--arch` 使用。

该文件必须尚不存在。它只供 `repo-query` 读取，不要提交，也不要把里面的内容抄进 spec。该选项只能用于单个包或 `-combine`，不能与 `-list` 一起使用。

构建时会扫描源码里的所有 package，包括子目录中带有自己 `go.mod` 的其他 module。该文件不列出它们的依赖，所以 `pack` 会对这样的目录给出警告。如果 openRuyi 不需要它们，应当在测试和打包时都排除，它们的依赖也就不会再生成。以 `github.com/spf13/viper` 的 `remote` 为例：

```spec
%global go_test_exclude_glob github.com/spf13/viper/remote github.com/spf13/viper/remote/*
...
%files
%{go_sys_gopath}/%{go_import_path}
%exclude %{go_sys_gopath}/%{go_import_path}/remote
```

## Go Module `replace` 解析

当上游项目的 `go.mod` 含有实际生效的远程 `replace` 指令时，`pack` 会将被替换模块及其子包的依赖映射为替换目标对应的 `go(...)` capability，写入 `BuildRequires:` 和适用的 `Requires:`。这些行仍会写在 spec 里，因为 go-rpm-macros 从 import 中看不出替换关系。它生成的仍是原路径，所以 spec 会把原路径过滤掉：`%generate_buildrequires` 一段过滤 `BuildRequires`，`__requires_exclude` 过滤 `Requires`。

支持范围：

- 只读取被打包 Module 根目录 `go.mod` 中的 `replace` 指令，并通过 Go module graph（`GOWORK=off`）解析，因此只有实际生效的指令才会被处理；依赖项自身 `go.mod` 里的 `replace` 和 `go.work` 文件会被忽略。
- 远程替换目标必须是有效的 module 路径，并使用 Canonical 固定版本，如 `v1.2.3` 或 pseudo-version；否则（如 `v1.2`）当项目导入了被替换 module 的 package 时会被拒绝。
- 不支持本地路径替换（`=> ./dir`）：当项目导入了被替换 module 的 package 时，会明确报错；项目未导入的替换会被忽略。
- 仅修改版本、不修改 Module 路径的 `replace`（`X v1.0.0 => X v1.1.0`）沿用原 Module 路径作为 capability，不引入新的替换路径，版本也不会写入 RPM 依赖。
- 当 `replace` 可能生效、但无法确定被导入 package 所属的 Module 时，`pack` 会报错，而不是丢弃该依赖。
- `-list` 的 go.mod 文件会拒绝 `replace`、`exclude` 和 `retract`。
- `-combine` 会忽略 `replace` 指令，不做映射；警告条件和本地目录不存在时的例外见[首版支持边界](#首版支持边界)。

以公开项目 `github.com/sipeed/picoclaw`（将 `github.com/bwmarrin/discordgo` 替换为 `github.com/yeongaori/discordgo-fork`）为例，完整工作流程如下：

```bash
# 1. 打包 Fork：声明独立 Provides 及与原包的冲突
go2spec pack -type library \
  -provides github.com/yeongaori/discordgo-fork \
  -conflicts go-github-bwmarrin-discordgo \
  github.com/yeongaori/discordgo-fork@v0.0.0-20260319072544-e8e546f5d532

# 2. 打包 picoclaw：自动按 replace 生成 BuildRequires: go(github.com/yeongaori/discordgo-fork)
go2spec pack github.com/sipeed/picoclaw
```

### 嵌套 Module

一个 Go 仓库可以包含多个独立发布、import path 前缀相同的 Module，例如 `example.org/mono` 和 `example.org/mono/sdk`。`pack` 不会仅因为 import path 以根 Module 路径开头就把它当作内部依赖，而是询问 Go 命令实际由哪个 Module 提供该 package：根 Module 自己的 package 不算依赖；独立嵌套 Module 的 package 作为外部依赖保留，并在 `go(...)` 中使用该 Module 自己的路径（或其 `replace` 目标）。无法确定归属时（例如导入了嵌套 Module 却没有写入 `go.mod`），`pack` 会明确报错。

## 多个 module 分别选版本，合成一个 RPM

使用 `-combine` 显式开启新的 *Independent releases* 模式：**各个 module 使用自己选定的正式版本和对应源码，最后组合到一个 RPM。**

每个 module 都使用自己指定的版本及对应的 Go Module Proxy Source，不再共用一个仓库 snapshot。

只有合并多个 module 时才需要 proxy ZIP：它能分别给出每个 module 的干净源码。因此 `-combine` 至少需要两个 module；只打包一个 module 时，使用普通的 `go2spec pack <module@version>`，`Source0` 保持为上游仓库的源码归档（module 位于仓库子目录时除外）。

```bash
# 以下是示意路径，使用时替换为真实 module 和版本。
go2spec pack \
  -combine example.org/sdk \
  -url https://example.org/sdk \
  -package_name go-example-sdk \
  -package_version 20261019 \
  example.org/sdk/a@v1.2.3 \
  example.org/sdk/b/v2@v2.0.0
```

| 选项 | 含义 |
|---|---|
| `-combine <import-root>` | 共同的安装路径和 auto-Provides 扫描根；根路径本身可以没有 Go package。所选 module 有库但自身路径没有 package 时，会显式写出该 module 的 `Provides`，因为普通 spec 按 module 路径声明依赖。 |
| `-url <project-homepage>` | 上游项目主页，写入 spec 的 `URL`；跨仓库或无法自动判断时必填。 |
| `-package_name <name>` | 显式 RPM 包名，合并模式必填。 |
| `-package_version <version>` | 显式 RPM `Version`，不含 Epoch/Release，与各 module 的版本分开。 |
| `-license <expression>` | 可选：人工审查后填写、覆盖**所有**选定源码的许可证表达式；仍要求有实际许可证文件。 |
| `-skip_tests <import-path>` | 可选，可重复：`%check` 跳过该 package，或以 `/...` 结尾的前缀下的所有 package。只有其测试、命令或 example 需要的依赖不再进入生成的 `BuildRequires`；已交付库的运行时 `Requires` 不会被去掉。 |
| `-skip_vet` | 可选：`%check` 不执行 `go test` 默认附带的 `go vet` 检查，即写入 `BuildOption(check): -vet=off`。只在上游代码过不了 `go vet` 时使用；测试照常运行。 |

在决定 `module@version` 输入前，维护者可以先分析一个明确固定版本的项目：

```bash
go2spec module-select --format text github.com/Azure/azure-sdk-for-go/sdk/azidentity@v1.8.1
```

此参数会进行依赖分析，辅助进行 module 选择。详情见 [Module Select 文档](module-select.zh.md)。审阅每个候选的使用依据和 Go 选定版本后，再人工将最终选择的 Source 显式传给 `pack -combine`。

每个参数必须是完整的 `module@canonical-version`。拒绝 branch、`latest`、不带版本的 commit、重复 module path（即使版本不同）、major 与路径不匹配、以及共同根之外的 module。

### 源码、版本与输出

成功生成后，输出目录只包含 `<package-name>.spec`；Module ZIP 在本地临时目录下载和验证，不作为提交到打包仓库的文件。每个 `SourceN` 都指向固定版本的 Go Module Proxy ZIP，并带有对应的 `#!RemoteAsset: sha256:...`。OBS source service 在源码准备阶段下载这些 Source 并校验 hash；RPM 构建阶段不联网。Source 按 Module path 排序编号，不受命令参数顺序影响。

下载使用隔离的 Go module cache、`GOWORK=off`、`GOTOOLCHAIN=local`，并保留用户配置的 Go proxy 和校验设置。go2spec 校验下载结果的 Module 身份、`.info`、Module 声明和 ZIP 中的 `go.mod`，再验证 ZIP 结构；生成公开 `SourceN` 前，还会重新取得该 Source URL 实际提供的 ZIP，并与本地验证过的 ZIP 原始字节比较。若两处原始字节 hash 不同，生成失败。SHA256 固定的是字节，不等于独立的上游发布身份认证；来源信任仍依赖 Go proxy/checksum 配置。

命中 `GOPRIVATE`、`GONOPROXY` 或 `GONOSUMDB` 的私有 Module 不能使用本模式的公开 Go Proxy `SourceN` URL；即使指定 `-license` 也不能绕过。工具不会将这些私有路径发送给公开许可证元数据服务。首版尚未提供私有 Source 工作流。

Spec 中的 canonical Go Module 版本与 RPM 版本映射分开记录。正式版本去掉 `v`，预发布版本转换为 RPM `~`；pseudo-version 的 snapshot 日期使用本次打包日期，不使用 commit 时间。`+incompatible` 保留在 Go Module 身份中，不写入 RPM 版本文本。Go 版本转换不保证普遍无损或保序；不支持的预发布标签和 snapshot 格式会明确报错，不会静默改写。

所有输入 Source 验证成功后才发布 spec。已存在的输出路径（包括空目录）一律拒绝覆盖。Linux 上如果内核和文件系统支持 `RENAME_NOREPLACE`，完整输出目录会通过原子 rename 发布；出错时清理私有临时源码。中断后仅清理带 go2spec 所有权标记、且未被其他进程使用的 staging 目录。此保证针对目录发布的原子性，不代表已显式保证文件系统断电持久性；非 Linux 平台拒绝此发布流程。没有最终 spec 的残留目录不能作为完整结果使用。

### 首版支持边界

- 本地 Go 工具链版本必须足够，工具不会自动下载。Module ZIP 中没有 `go.mod` 时，仅当 proxy 提供的正是 Go 为这类源码合成的单行 `go.mod` 才接受。
- 忽略 `replace` 和 `exclude`，与 Go 对非主 module 的处理一致：合并包交付的是库源码，使用者解析到的是原 module。遇到 `exclude`、替换为其他 module 或版本、以及指向的本地目录不是被替换 module 自身时会打印警告，因为上游是用那个变体测试的；必须确认 `%check` 用原 module 能通过。`replace` 指向模块源码中不存在的目录（如 `./FORBIDDEN_DEPENDENCY` 这类占位），而所选 package 又导入了被替换 module 时，仍然报错。这与普通 `pack` 不同，后者会把远程 replace 映射为替换目标的 capability。
- 拒绝没有明确映射的 nested `go.mod`、父子 Source 归属冲突、源码自带 `.goipath` marker，以及通过 `pkg-config` 或链接参数引用外部库的启用状态 Cgo 文件（不引用外部库的 Cgo 只需要 C 工具链，可以接受）。此类情况需人工打包。
- 只接受保守的普通文件 ZIP 格式；符号链接、特殊权限、越界路径、local/central header 不一致，以及可能让 Go 与系统 `unzip` 对路径/类型产生不同解释的 extra field 都会被拒绝。
- 目标构建环境需要 `go-rpm-macros >= 0.5`。spec 中没有 `%prep`、`%build`、`%install` 和 `%check`：go-rpm-macros 的 `golangmodules` BuildSystem 把每个 module ZIP 放到对应的 import 路径，安装源码树，生成 Provides 和依赖，并运行测试。`-skip_tests` 写成 `go_test_exclude`，含前缀时全部写进 `go_test_exclude_glob`，许可证文件从 `_go_licenses` 打包。生成 spec 或通过本地布局测试不等于验收通过。

### 原生 RPM 验收

必须在目标 RPM 构建环境中，使用已安装且完整性验证通过的 `go-rpm-macros >= 0.5`，对原样生成的 spec 执行 `rpmbuild -ba` 并正常运行 `%check`。不得使用 `--nodeps`、`--nocheck`、本地源码加载的宏或替代 rpmdb 绕过验收。至少在 `x86_64` 和 `riscv64` 检查：

- OBS source service 下载并校验每个带 `#!RemoteAsset` 的固定 Source；构建阶段不联网。
- 生成的 owning binary RPM 数量、Name、Version、Release 和 Arch 符合预期。
- RPM payload 与每个固定 Source 解包后的预期文件逐项一致；`.goipath` marker 的集合和字节正确，并落在正确的 RPM 中。
- RPM header 中每个 `go(import/path)` capability 的 Module 版本正确；未交付源码、命令、example 或 test-only package 不产生虚构 capability。
- `%check` 和样本测试实际通过；许可证文件均保留，未出现文件覆盖、遗漏或意外文件。

仓库提供可复现的 fixture 测试和原生验收脚本。在干净的 openRuyi 构建环境中创建全新的临时目录，用常规 Go 测试导出 fixture，再运行原生脚本：

```bash
native_tmp=$(mktemp -d)
fixture_dir="$native_tmp/fixture"
build_dir="$native_tmp/build"
GO2SPEC_NATIVE_FIXTURE_DIR="$fixture_dir" go test -run '^TestAggregateNativeFixture$' -count=1 .
bash tests/native-combine.sh "$fixture_dir" "$build_dir"
```

fixture 测试会在 `fixture_dir` 生成 spec、固定源码 ZIP、预期 Provides 和预期测试列表。原生脚本检查已安装且未被修改的宏 RPM，在启用 `%check` 的情况下执行 `rpmbuild -ba`，并审计 RPM metadata、payload 文件、`.goipath` marker、许可证和测试结果。输出 `PASS` 且退出状态为 0 表示原生验收成功；输出 `BLOCKED` 且退出状态为 2 表示前置条件不足，尚未执行验收，不能视为通过；`FAIL` 表示验收失败。保留生成的构建目录和日志供 review。

### 许可证、依赖与构建审查

不传 `-license` 时，按每个**固定 module 版本**获取元数据，并逐一核对识别到的许可证文件内容（仅规范 CRLF）。缺失或不一致直接报错。只有人工审查全部源码的许可后才能使用 `-license`。识别 `LICENSE`、`LICENCE`、`COPYING`、`NOTICE` 及加点、连字符、下划线的文件名变体；各 module 的许可证放进独立子目录，避免多个 `LICENSE` 相互覆盖。没有许可证文件的 nested module，如果最近的、带许可证的已选父 module 按 proxy 元数据属于同一仓库，则按该许可证处理。

依赖分析分别扫描 Linux `amd64`、`riscv64` 的 imports，使用本地 Go 命令的 release/toolbuild tags 和基线 CPU 特性，清空自定义 `GOFLAGS`、`GOEXPERIMENT`。生成 noarch 合并包时，两架构的 library package、BuildRequires 和 Requires 集合必须一致；架构差异会明确失败。仅测试、命令、example 使用的依赖只进入 BuildRequires；若交付的库也需要它，则进入 Requires。


