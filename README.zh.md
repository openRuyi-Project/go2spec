# go2spec

[![状态](https://img.shields.io/badge/status-active_development-orange)](#项目概览)
[![许可证](https://img.shields.io/badge/license-BSD--3--Clause-blue)](LICENSE)
[![English](https://img.shields.io/badge/docs-English-blue)](README.md)
[![中文文档](https://img.shields.io/badge/docs-%E4%B8%AD%E6%96%87-red)](README.zh.md)

## 项目概览

go2spec 是面向 openRuyi RPM 打包流程的 Go 包辅助工具。它从 Go 生态获取上游元数据，生成源码归档，并输出 RPM spec。

## 安装指南

### 从源码构建

```bash
git clone <go2spec-repo-url>
cd go2spec
go build -o go2spec .
```

运行：

```bash
./go2spec help
```

## 快速开始

### 生成 spec

```bash
go2spec pack golang.org/x/net
```

该命令会在当前目录生成类似下面的文件结构：

```text
go-golang-x-net/
go-golang-x-net/go-golang-x-net.spec
go-golang-x-net_<version>.orig.tar.<gz|xz>
```

### 将多个 module 的独立版本合成一个 RPM

使用 `pack -combine <import-root> -url <project-homepage> -package_name <name> -package_version <version>`，
为每个位置参数显式指定 `module@version`，生成**一个 library 源码 RPM spec**。spec 中的
每个 `SourceN` 是固定的 Go Module Proxy URL，并带有 `#!RemoteAsset` 校验值；源码由
OBS service 在源码准备阶段下载，不需要把 ZIP 提交到仓库。不加 `-combine` 时，原有多参数分别
打包的语义不变。

具体用法、输出和首版限制见 [pack 文档](docs/zh/pack.zh.md#多个-module-分别选版本-合成一个-rpm)。
目标环境需要 `go-rpm-macros >= 0.5`：构建时由它的宏生成 `go(...)` 依赖，合并模式还由它完成源码准备、安装和测试；仍须人工审查与构建验证。旧 updater 会拒绝
这种合并 spec，dry run 也不例外。

### 辅助筛选多 Module 打包候选

`module-select` 分析一个明确固定版本的 Go Module，列出 Go 依赖图中的候选 Module、Go 选定版本和实际 package import 依据。它只提供建议：不扫描 monorepo 中所有 Module，不自动决定最终打包集合，也不生成或更新 spec。

```bash
go2spec module-select --format text github.com/Azure/azure-sdk-for-go/sdk/azidentity@v1.8.1
```

人工审阅候选后，再将选定的 `module@version` 显式传给 `pack -combine`。完整 Azure 示例和范围限制见 [Module 筛选文档](docs/zh/module-select.zh.md)。目前不支持安全更新已有聚合 spec；旧 updater 仍会拒绝此类 spec。

### 针对 RPM 仓库诊断 Go 依赖

`repo-query` 针对显式指定的 RPM 仓库和架构查询精确的 `go(import/path)` capability。它不读取宿主 rpmdb，不修改 spec，也不把 Go Module 版本直接当作 RPM EVR 比较。

```bash
go2spec repo-query \
  --distro openruyi \
  --repository https://repo.build.openruyi.cn/openruyi/x86_64/ \
  --arch x86_64 \
  --require 'go(aead.dev/mem)>=0:0.2.0' \
  --format text
```

生成的 spec 不再列出 `go(...)` 依赖。可以用 `pack -write_deps FILE` 把依赖写到单独的文件，再用 `--spec FILE` 检查。metadata 校验、签名策略、结果状态和复现方式见[仓库查询文档](docs/zh/repo-query.zh.md)。

### 不写入文件地检查现有 spec 更新

```bash
go2spec update -n /path/to/SPECS
```

`update` 会扫描 `/path/to/SPECS/go-*/*.spec`，然后检查上游最新版本。

### 并发执行更新

```bash
go2spec update -j 4 /path/to/SPECS
```

> 建议始终先执行 dry run，再修改真实 spec 文件。

## 文档导航

| 内容 | English | 中文 |
|---|---|---|
| 主 README | [README.md](README.md) | [README.zh.md](README.zh.md) |
| 打包实例 | [docs/en/pack-workflow.en.md](docs/en/pack-workflow.en.md) | [docs/zh/pack-workflow.zh.md](docs/zh/pack-workflow.zh.md) |
| `module-select` 命令 | [docs/en/module-select.en.md](docs/en/module-select.en.md) | [docs/zh/module-select.zh.md](docs/zh/module-select.zh.md) |
| `pack` 命令 | [docs/en/pack.en.md](docs/en/pack.en.md) | [docs/zh/pack.zh.md](docs/zh/pack.zh.md) |
| `repo-query` 命令 | [docs/en/repo-query.en.md](docs/en/repo-query.en.md) | [docs/zh/repo-query.zh.md](docs/zh/repo-query.zh.md) |
| `update` 命令 | [docs/en/update.en.md](docs/en/update.en.md) | [docs/zh/update.zh.md](docs/zh/update.zh.md) |

## 贡献

- 阅读 [openRuyi 行为准则](https://openruyi.cn/governance/legal/code-of-conduct) 并同意遵守。
- 阅读 [AI 辅助贡献政策](https://openruyi.cn/governance/policy/ai-contribution-policy)，且此 Pull Request 包含实质性的 AI 辅助内容时需要说明。

## 许可证

go2spec 使用 BSD-3-Clause 许可证，见 [LICENSE](LICENSE)。
