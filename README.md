<h1 align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="assets/brand/on-dark/lockup.svg">
    <img src="assets/brand/on-light/lockup.svg" alt="Revfloe" width="358">
  </picture>
</h1>

Revfloe 是用 Go 自主开发的分布式版本控制系统。你可以在本地提交、切换分支、合并历史，也可以通过本地路径或 Git Smart HTTP 与其他仓库同步。运行程序只需要一个可执行文件。

**0.2.0-dev 是开发版。** 已实现常用的 Git SHA-1 仓库读写和双向传输。请先用副本验证你的工作流，尤其是包含子模块、特殊换行规则或大型文件的项目。详见[兼容性](docs/compatibility.md)和[当前限制](docs/limitations.md)。

## 安装

在项目根目录使用 Go 1.23 或更高版本执行以下命令。

```sh
go install ./cmd/revfloe
revfloe --version
revfloe --help
```

也可以运行 `go build -o bin/revfloe.exe ./cmd/revfloe` 在 Windows 生成本地程序。源代码仅依赖 Go 标准库。系统 Git 用于互操作测试。

## 试用两个副本

下面的 PowerShell 示例在一个新的练习目录里创建裸仓库和两个工作副本。`alice` 使用默认的 `.revfloe` 目录，`bob` 通过 `--git` 使用 Git 可以直接打开的 `.git` 目录。

```powershell
revfloe init --bare -b main central.git
revfloe clone central.git alice
revfloe -C alice config user.name "Alice"
revfloe -C alice config user.email "alice@example.org"
Set-Content -Encoding ascii alice/notes.txt "first draft"
revfloe -C alice add notes.txt
revfloe -C alice commit -m "Add notes"
revfloe -C alice push -u origin main

revfloe clone --git central.git bob
revfloe -C bob log --oneline
git -C bob fsck --strict
```

在已有的普通 Git 仓库里，直接运行 `revfloe status` 或 `revfloe log --oneline` 即可。Revfloe 会识别现有 `.git`，无需再次初始化。

## 可以做什么

| 工作 | 常用命令 |
| --- | --- |
| 记录修改 | `add`、`rm`、`diff`、`status`、`commit` |
| 查看历史 | `log`、`show`、`branch`、`tag`、`rev-parse` |
| 整合分支 | `switch`、`checkout`、`merge`、`rebase`、`cherry-pick` |
| 撤销修改 | `restore`、`reset`、`revert` |
| 协作 | `clone`、`remote`、`fetch`、`pull`、`push`、`serve` |
| 检查仓库 | `fsck`、`cat-file`、`ls-tree`、`ls-files`、`show-ref` |

`revfloe <命令> --help` 显示参数。进一步阅读[命令参考](docs/commands.md)、[分支与协作示例](docs/workflows.md)、[架构](docs/architecture.md)和[文档目录](docs/index.md)。

## 开发与验证

```sh
go test -count=1 -v ./...
go vet ./...
```

[测试](docs/testing.md)覆盖离线协作、Git 压缩对象、工作区保护、冲突处理，以及分别由 Git 和 Revfloe 担任服务器的本机 HTTP 互通。

## 项目起源

Revfloe 起源于对 [Write yourself a Git（WYAG）](https://wyag.thb.lt/) 教程的逐章实践。感谢 [thblt/write-yourself-a-git](https://github.com/thblt/write-yourself-a-git) 提供的参考实现。仓库保留了原始的 [`wyag.zip`](wyag.zip) 供对照阅读。
