<h1 align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="assets/brand/on-dark/lockup.svg">
    <img src="assets/brand/on-light/lockup.svg" alt="Revfloe" width="358">
  </picture>
</h1>

<p align="center">
  用 Go 自主实现的分布式版本控制系统<br>
  <a href="docs/getting-started.md">快速上手</a> ·
  <a href="docs/commands.md">命令参考</a> ·
  <a href="docs/recovery.md">找回提交与恢复事务</a> ·
  <a href="docs/compatibility.md">Git 兼容性</a>
</p>

Revfloe 可以直接读写 Git 的 SHA-1 和 SHA-256 仓库。在本地创建分支、提交和合并，联网后可通过 SSH 或 Smart HTTP 与其他副本同步。对象存储、索引、提交图、合并和 Git 协议均由 Go 实现。SSH 使用系统 OpenSSH，HTTPS 可使用已有的 Git 凭据助手。

**0.12.0-dev** 支持 [SSH 与 OpenPGP 签名、钩子和分层配置](docs/integration.md)，新增[镜像同步与签名推送](docs/remotes.md)。脚本现在可以读取 `status --porcelain=v2 -z` 和 `cat-file --batch`，或用 `fast-export`、`fast-import` 交换历史。项目仍在开发中，重要仓库建议先在副本中验证。

## 安装

在源码目录中使用 Go 1.23 或更高版本执行以下命令。

```sh
go install ./cmd/revfloe
revfloe --version
revfloe --help
```

`go install` 会将程序放入 `GOBIN` 或 `GOPATH/bin`。如果只想在源码目录试用，可执行 `go run ./cmd/revfloe --help`。构建依赖包括处理文件名和编码的 `golang.org/x/text`，以及接收系统文件事件的 `fsnotify`。

## 选择一个仓库

| 你想做的事 | 命令 |
| --- | --- |
| 查看现有 Git 仓库 | `revfloe -C project status` |
| 与 Git 共用工作区和索引 | `revfloe init --git -b main project` |
| 创建 SHA-256 仓库并使用 Reftable | `revfloe init --git --object-format=sha256 --ref-format=reftable -b main project` |
| 创建默认的 `.revfloe` 仓库 | `revfloe init -b main project` |
| 克隆一个项目 | `revfloe clone --git https://github.com/sinxy-sai/Revfloe.git demo` |
| 通过 SSH 克隆 | `revfloe clone --git git@github.com:sinxy-sai/Revfloe.git demo` |
| 先取最近的 10 层历史 | `revfloe clone --git --depth 10 https://github.com/sinxy-sai/Revfloe.git recent` |
| 查看默认分支与远端引用 | `revfloe ls-remote --symref origin` |
| 按需取回文件并只检出根目录 | `revfloe clone --git --filter=blob:none --sparse https://github.com/sinxy-sai/Revfloe.git minimal` |
| 保留现场并新建工作树 | `revfloe worktree add -b review ../review main` |
| 创建本地共享仓库 | `revfloe init --bare -b main central.git` |

## 试一次提交与找回

在空目录中运行下面的 PowerShell 示例。先创建两次提交，再移动分支指针，最后通过引用日志把第二次提交保存到独立分支。

```powershell
revfloe init --git -b main notes
Set-Location notes
revfloe config user.name "Alex"
revfloe config user.email "alex@example.org"

Set-Content -Encoding ascii notes.txt "first draft"
revfloe add notes.txt
revfloe commit -m "Start notes"

Add-Content -Encoding ascii notes.txt "second draft"
revfloe add notes.txt
revfloe commit -m "Expand notes"

revfloe reset --soft HEAD~1
revfloe reflog -n 3
revfloe branch rescue 'HEAD@{1}'
revfloe show rescue:notes.txt
```

`main` 现在指向第一次提交。`rescue` 指向第二次提交，磁盘和暂存区仍保留第二版内容。执行 `revfloe reset --soft rescue` 可以把 `main` 移回第二次提交。安装了 Git 时，还可以用 `git reflog` 和 `git fsck --strict` 交叉检查。

## 选择需要同步的历史

如果上一步创建了浅克隆 `recent`，可以先查看当前深度状态，再逐步取回较早的提交。

```sh
revfloe -C recent rev-parse --is-shallow-repository
revfloe -C recent fetch --deepen 5
revfloe -C recent branch -r
revfloe -C recent remote prune --dry-run origin
```

需要完整历史时，在仍为浅仓库的副本中运行 `revfloe -C recent fetch --unshallow`。预演清理只列出本地已过期的跟踪引用。参阅[远端、refspec 和浅仓库](docs/remotes.md)。

## 审查并拆分一次修改

先查看最近的分支合并和指定文件的历史，再挑选这次要提交的改动。

```sh
revfloe log --graph --oneline --decorate --all -n 20
revfloe log --follow -- README.md
revfloe diff --stat
revfloe add -p -- README.md
revfloe diff --cached
```

在提示中输入 `y` 暂存当前块，`n` 跳过，`s` 拆分，`q` 结束。若选多了，运行 `revfloe restore --staged -p -- README.md` 逐块撤回暂存，工作区文件保持不变。

## 检查跨平台差异

在本仓库根目录运行以下命令，查看索引版本和文件级规则。

```sh
revfloe update-index --show-index-version
revfloe check-attr text eol -- cmd/revfloe/main.go
revfloe ls-files --eol cmd/revfloe/main.go
```

本项目的 [`.gitattributes`](.gitattributes) 将 Go 源码和文档的换行固定为 LF，并将图标、PNG 和 ZIP 标为二进制。修改规则后，参考[已有文件的规范化步骤](docs/attributes.md)检查暂存差异。

## 让工具读取仓库状态

```sh
revfloe status --porcelain=v2 --branch
revfloe for-each-ref --format="%(refname:short) %(objectname:short) %(subject)" refs/heads
revfloe config --show-scope --show-origin --get-all user.email
```

需要解析路径时，在 `status` 后加 `-z`。签名需要本机 GnuPG 或 OpenSSH。运行钩子前请先检查仓库来源和 `core.hooksPath`。参阅[工具集成指南](docs/integration.md)和[命令参考](docs/commands.md)。

## 加速历史查询

在有提交的完整仓库中，可先建立提交图。下面的命令会写入辅助索引，分支和提交 ID 保持不变。

```sh
revfloe commit-graph write --reachable
revfloe commit-graph verify
revfloe rev-list --count HEAD
```

如果已有多个 Pack，可运行 `revfloe multi-pack-index write`。需要查找大量可达对象时，可以[为单包或多包生成位图](docs/large-repositories.md)。提交计数的基准数据见[性能实测](docs/complexity.md)。

## 查看对象库和预览清理

```sh
revfloe count-objects -vH
revfloe verify-pack
revfloe gc --dry-run
```

`repack -d` 将新增的松散对象打包，校验成功后清理重复副本。`gc` 还会整合旧包，默认保留最近两周的不可达对象。需要保留所有对象时可用 `gc --no-prune`。查看[维护指南](docs/maintenance.md)和[性能实测](docs/complexity.md)。

## 遇到中断怎么办

| 现象 | 第一步 | 后续操作 |
| --- | --- | --- |
| 重置或变基已经完成，想找回旧提交 | `revfloe reflog` | 核对提交 ID 后创建保护分支 |
| 程序报告有未完成的事务 | `revfloe recover --status` | `revfloe recover` 回滚，或 `revfloe recover --continue` 完成操作 |
| 合并出现冲突 | `revfloe ls-files -u` | 解决并暂存后运行 `revfloe merge --continue`，或用 `revfloe merge --abort` 放弃 |
| 挑选、撤销或导入补丁暂停 | `revfloe status` | 解决并暂存后，对原命令使用 `--continue`、`--skip` 或 `--abort` |
| 变基在某个提交上发生冲突 | `revfloe rebase --show-current-patch` | 解决并暂存后运行 `revfloe rebase --continue`，或用 `revfloe rebase --abort` 回到原分支 |

恢复会先检查备份和目标文件。如果同一路径在中断后又被编辑，操作会停止。先保留新内容，按照[恢复指南](docs/recovery.md)排查。不要删除事务目录或来源不明的锁文件。

## 协作与兼容范围

- 本地支持分支、标签、重命名与复制检测、[多分支合并、交互式变基和冲突解决复用](docs/merge-rebase.md)。[项目与大仓库](docs/projects.md)介绍子模块、Git LFS、部分克隆、稀疏检出和多工作树。
- `clone`、`fetch`、`pull` 和 `push` 可通过本地路径、`file://`、SSH 和 [Git Smart HTTP](docs/network.md) 使用。另支持只读 `git://`。`serve` 默认仅在本机提供只读服务，可选 TLS 和令牌认证。
- 默认创建 SHA-1 仓库并使用文件引用。克隆会识别远端的对象格式。两端哈希算法必须一致，已有仓库不会被自动转换。Reftable 仓库需要支持该格式的 Git 版本，暂不支持链接工作树。
- [稀疏索引](docs/index-and-staging.md)可保留目录条目。拆分索引写回为独立索引。LFS 通过内置处理器工作，任意外部属性过滤器尚未支持。

查看[两份工作副本的协作示例](docs/workflows.md)、[已知限制](docs/limitations.md)和[完整文档目录](docs/index.md)。

## 开发与验证

```sh
go test -count=1 -v ./...
go test -race ./...
go vet ./...
```

完整互操作测试需要系统 Git、OpenSSH 和 GnuPG。[测试方法](docs/testing.md)说明如何对照 Git 上游测试数据。测试会在临时目录里分别使用 Revfloe 和 Git 读写仓库，并通过独立子进程模拟事务中断。竞态检测需要平台支持和可用的 C 工具链。

[源码架构](docs/architecture.md) · [测试方法](docs/testing.md) · [开发指南](docs/development.md)

## 项目起源

Revfloe 从 [Write yourself a Git](https://wyag.thb.lt/) 的学习实践起步。仓库保留了 [WYAG 源码存档](wyag.zip)，感谢 [thblt/write-yourself-a-git](https://github.com/thblt/write-yourself-a-git) 提供的参考实现。
