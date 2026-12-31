# 打包工作流

[![English](https://img.shields.io/badge/docs-English-blue)](../en/pack-workflow.en.md)

这个文档以 Azure SDK 的 `azidentity` 为例，讲述使用 go2spec 打包多 module Go 项目的流程。
各命令的完整说明，请参阅 [Module 筛选](module-select.zh.md)、[pack](pack.zh.md) 和 [repo-query](repo-query.zh.md)。

## 流程概览

打包一个多 module 项目分为四步：

1. 使用 `module-select` 分析项目，得到候选 module；
2. 根据候选的用途，选出要打进同一个 RPM 的 module；
3. 使用 `pack -combine` 生成 spec；
4. 使用 `repo-query` 检查 openRuyi 仓库中的依赖是否齐全。

## 分析项目

`module-select` 接收一个固定版本的 module，分析它在 `amd64` 和 `riscv64` 上实际导入的包。

```bash
go2spec module-select --format text \
  github.com/Azure/azure-sdk-for-go/sdk/azidentity@v1.8.1
```

本例共报告 36 个候选，按用途标签分类如下：

| 标签 | 数量 | 例子 |
|---|---:|---|
| 带有 `production-import` | 4 | `azcore`、`internal`、MSAL、`golang.org/x/crypto` |
| 仅 `test-import` 或 `test-import,transitive` | 5 | `azidentity/cache`、`testify`、`go-redis/v9` |
| 仅 `transitive` | 9 | `golang.org/x/net`、`golang.org/x/text` |
| `declared-unused` | 3 | `microsoft-authentication-extensions-for-go/cache` |
| `graph-only` | 15 | `golang.org/x/tools`、`gopkg.in/check.v1` |

其中与 `azidentity` 同属 `github.com/Azure/azure-sdk-for-go/sdk` 的候选有三个：

```text
[production-import,test-import] .../sdk/azcore@v1.17.0 (root go.mod direct: v1.17.0)
[test-import] .../sdk/azidentity/cache@v0.3.1 (root go.mod direct: v0.3.1)
[production-import,test-import,transitive] .../sdk/internal@v1.10.0 (root go.mod direct: v1.10.0)
```

## 选择 Module

`pack -combine` 只接受同一个 import root 下的 module。
其它候选应当作为外部依赖，由其它软件包提供。

本例选择的 module 如下：

| Module | 版本 | 选择原因 |
|---|---|---|
| `azidentity` | `v1.8.1` | 项目本身 |
| `azcore` | `v1.17.0` | 生产代码直接导入 |
| `internal` | `v1.10.0` | 生产代码直接导入 |
| `azidentity/cache` | `v0.3.1` | 仅测试导入，但属于同一仓库，一并交付 |

需要注意：

- 项目本身不会出现在候选列表中，需要手动加入。
- 选入的 module 会带入它自己的依赖。
  例如 `microsoft-authentication-extensions-for-go` 在报告中是 `declared-unused`，因为 `azidentity` 本身没有使用它；但 `cache` 使用了它，所以它会出现在生成的 spec 中。
- MSAL、`golang.org/x/*`、`testify` 等候选不打进本包。
  如果其它项目需要，可以之后追加。

## 生成 Spec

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

命令会生成 `go-github-azure-azure-sdk-for-go/go-github-azure-azure-sdk-for-go.spec`，并把依赖列在 `azure-sdk.deps` 中。
spec 开头部分如下：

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

审阅生成的 spec 时，应当检查：

- `Version` 是整个 RPM 的版本，本例使用日期。
  各 module 的版本记录在 `go_submodules` 中，`go(...)` Provides 使用的是 module 的版本。
- `SourceN` 按 module path 排序编号，与命令行参数的顺序无关。
- 每个 `#!RemoteAsset` 位于对应 `SourceN` 的上一行。
- spec 中是一行 `%generate_buildrequires_go`，不再列出 `go(...)` 依赖。
  在 `azure-sdk.deps` 中，只被测试使用的依赖，如 `testify`、`go-redis/v9`，只出现在 `BuildRequires` 中。
  本例共有 17 条 Go `BuildRequires` 和 10 条 `Requires`。

## 检查依赖

使用 `repo-query` 读取 `azure-sdk.deps` 中的依赖，并在 openRuyi 仓库中查询。
建议使用 openRuyi 的 OBS 公钥校验仓库签名，并分别查询两个架构：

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

2026 年 11 月 30 日查询时，两个架构的结果相同：27 条依赖中 15 条存在，12 条为 `missing`。
合并 `BuildRequires` 和 `Requires` 中的重复项后，缺失的依赖如下：

| 缺失的 capability | 原因 |
|---|---|
| `microsoft-authentication-extensions-for-go/cache`、`.../cache/accessor`、`.../cache/accessor/file` | 仓库中没有该软件包 |
| `github.com/redis/go-redis/v9` | 仓库中没有该软件包，`azidentity` 的 `example_redis_test.go` 使用了它 |
| `golang.org/x/crypto/pkcs12`、`golang.org/x/net/http2`、`golang.org/x/text/message` | 软件包存在，但只提供根路径，例如 `go(golang.org/x/crypto) = 0.57.0` |

## 处理缺失的依赖

针对上述三类缺失，处理方式如下：

- **只提供根路径的软件包**：不需要新建软件包。
  这些软件包使用 `go-rpm-macros >= 0.3` 重新构建后，会自动提供子 package 的 capability。
- **仓库中没有的软件包**：需要单独打包，例如 `go-redis/v9`。
  打包完成后，应当再次运行 `repo-query`，直到没有缺失的依赖。
- **只被某个选入的 module 使用的依赖**：可以考虑不选入该 module。
  例如不选入 `azidentity/cache`，就不再需要 `microsoft-authentication-extensions-for-go`。

依赖补齐之前，在 OBS 上构建本包会得到 `unresolvable`。
依赖补齐后，可以按照 [openRuyi 构建系统使用技巧](https://openruyi.cn/zh-Hans/docs/guide/build-platform-tips) 在个人项目中构建，并检查生成的 RPM。

## 参考

- [Golang 打包指南](https://openruyi.cn/zh-Hans/docs/guide/packaging-guidelines/languages/Golang)
- [使用 remoteassetify.py](https://openruyi.cn/zh-Hans/docs/guide/remoteassetify-usage-guide)
- [Module 筛选](module-select.zh.md)
- [pack 命令](pack.zh.md)
- [repo-query 命令](repo-query.zh.md)
