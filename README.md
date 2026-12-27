<h1 align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="assets/brand/on-dark/lockup.svg">
    <img src="assets/brand/on-light/lockup.svg" alt="Revfloe" width="358">
  </picture>
</h1>

<p align="center">
  用 Go 实现的分布式版本控制系统，可与 Git 交换提交、分支和标签。<br>
  <a href="docs/getting-started.md">安装与入门</a> ·
  <a href="docs/commands.md">命令参考</a> ·
  <a href="docs/compatibility.md">Git 互操作</a> ·
  <a href="docs/recovery.md">恢复指南</a> ·
  <a href="docs/index.md">全部文档</a>
</p>

Revfloe 可以直接打开已有的 `.git` 仓库。你可以离线提交、整理分支、解决冲突，再通过本地路径、SSH 或 HTTPS 与使用 Git 的同事同步。对象读写、暂存区、合并、Pack 和网络协议都由 Go 实现，日常版本控制无需安装 Git。

当前版本 **`0.13.0-dev`** 仍在开发中。命令选项和部分边界行为仍与 Git 有差异。首次用于重要项目时，建议先在独立副本里验证自己的工作流。

## 从源码安装

下载或克隆[项目源码](https://github.com/sinxy-sai/Revfloe)，在源码根目录使用 Go 1.23 或更高版本运行以下命令。

```sh
go install ./cmd/revfloe
revfloe --version
```

如果终端找不到 `revfloe`，请将 `go env GOBIN` 输出的目录加入 `PATH`。输出为空时，使用 `go env GOPATH` 对应目录下的 `bin`。只想在源码目录试用时，可以运行 `go run ./cmd/revfloe --help`。

## 打开或创建仓库

| 场景 | 命令 |
| --- | --- |
| 查看已有 Git 工作区，无需重新初始化 | `revfloe -C project status --short` |
| 新建可与 Git 共用的工作区 | `revfloe init --git -b main project` |
| 克隆本项目并保留 `.git` 目录 | `revfloe clone --git https://github.com/sinxy-sai/Revfloe.git project` |
| 创建默认使用 `.revfloe` 的工作区 | `revfloe init -b main project` |

`init` 和 `clone` 默认使用 `.revfloe`。**要让 Git 和编辑器自动发现新仓库，请加 `--git`。** 同一工作区只保留一个元数据目录。两个程序可以交替操作，请避免同时写入。

## 在本机验证一次双向协作

在同一个空目录中依次运行两段命令，无需网络或托管账号。`central.git` 是双方共享的裸仓库，`alice` 和 `bob` 是两份独立的工作区。

### 1. Alice 用 Revfloe 创建仓库并推送第一条提交

```sh
revfloe init --bare -b main central.git
revfloe init --git -b main alice
revfloe -C alice config user.name Alice
revfloe -C alice config user.email alice@example.org

echo first > alice/notes.txt
revfloe -C alice add notes.txt
revfloe -C alice commit -m "Start notes"
revfloe -C alice remote add origin ../central.git
revfloe -C alice push -u origin main
```

### 2. Bob 用 Git 回推，Alice 用 Revfloe 拉取

这一步需要安装 Git。Bob 追加一行并推送后，Alice 的分支可以直接快进到 Bob 的提交。

```sh
git clone central.git bob
echo second >> bob/notes.txt
git -C bob add notes.txt
git -C bob -c user.name=Bob -c user.email=bob@example.org commit -m "Add a second line"
git -C bob push origin main

revfloe -C alice pull --ff-only origin main
revfloe -C alice log --oneline -n 2
revfloe -C alice rev-parse HEAD
git -C bob rev-parse HEAD
```

日志应先显示 `Add a second line`，再显示 `Start notes`。最后两条命令应输出相同的提交 ID。打开 `alice/notes.txt`，可以看到 `first` 和 `second` 两行。

## 常用工作流

| 目标 | 从这里开始 |
| --- | --- |
| 只提交文件中的部分修改 | 用 `revfloe add -p -- notes.txt` 选择修改块，再用 `revfloe diff --cached` [检查暂存内容](docs/history-patches.md) |
| 暂时搁置部分修改 | `revfloe stash push -p -- notes.txt` 逐块选择。`revfloe stash pop` 在应用成功后移除记录，详见[储藏与恢复](docs/projects.md) |
| 整理提交和处理冲突 | [交互式变基、三方合并与复用冲突解决方案](docs/merge-rebase.md) |
| 修正早先的提交 | 用 `revfloe commit --fixup=HEAD~1` 提交已暂存的修正，再用 `revfloe rebase -i --autosquash HEAD~3` 合并修正。仅在尚未共享的历史上操作 |
| 审阅分支 | `revfloe describe --tags --always` 定位版本，`revfloe shortlog -sne HEAD` 统计贡献，`revfloe range-diff main..old main..new` 比较变基前后的补丁 |
| 同步团队仓库 | [SSH、HTTPS 与凭据](docs/network.md) · [远端分支、推送规则和浅克隆](docs/remotes.md) |
| 处理大项目 | [子模块、LFS、部分克隆、稀疏检出和工作树](docs/projects.md) · [提交图、多包索引与位图](docs/large-repositories.md) |
| 排查换行与编码差异 | 用 `revfloe ls-files --eol notes.txt` 查看实际换行，再核对 [`.gitattributes` 规则](docs/attributes.md) |
| 接入脚本与开发工具 | [状态输出、批量查询、钩子和 SSH / OpenPGP 签名](docs/integration.md) |
| 核对对象库并预览回收 | 运行 `revfloe fsck --full`，再用 `revfloe gc --dry-run` [预览清理范围](docs/maintenance.md) |

## 找回提交或处理操作中断

- 如果**分支指向了错误的提交**，运行 `revfloe reflog -n 10`，找到原提交后用 `revfloe branch rescue <提交ID>` 创建保护分支。先检查内容，再决定是否移动当前分支。
- 如果**合并或变基遇到冲突**，运行 `revfloe status` 查看路径。解决并暂存后，按原操作执行 `revfloe merge --continue` 或 `revfloe rebase --continue`。放弃时使用对应的 `--abort`。
- 如果**程序报告事务中断**，先执行 `revfloe recover --status`，再按[恢复指南](docs/recovery.md)选择回滚或继续。在恢复完成前，保留事务目录和锁文件，暂停使用其他工具写入仓库。

## Git 兼容范围

Revfloe 支持 SHA-1 和 SHA-256 仓库、文件引用和 Reftable。双方同步时对象格式必须一致。使用 SSH 需要 OpenSSH，签名和验签需要对应的外部工具。

| 场景 | 当前可用 | 使用前留意 |
| --- | --- | --- |
| 日常提交 | `commit -a`、`--fixup`、`branch -m`、`branch -D`、`tag -d`、`tag -f` | `-a` 包括跟踪文件的删除。`-D` 会跳过合并检查 |
| 历史与合并 | `notes`、`show-branch`、多祖先合并、子树策略、保留合并拓扑的变基 | 复杂冲突仍需人工处理。用发起操作的程序继续或中止 |
| 外部工具 | `difftool`、`mergetool`、自定义合并驱动和 `clean` / `smudge` 过滤器 | 默认只运行[受信任配置](docs/attributes.md)里的驱动命令。暂不支持常驻过滤进程 |
| 仓库存储 | [引用格式迁移、Reftable 多工作树、分层提交图及路径 Bloom 过滤器](docs/large-repositories.md)、[拆分索引读写](docs/index-and-staging.md) | 迁移引用前先移除链接工作树。已有对象的哈希算法保持不变 |
| 部分克隆与大文件 | `blob:none`、`blob:limit`、`tree:深度`、LFS 文件锁、历史迁移和纯 SSH 传输 | 需要服务端支持。LFS 历史迁移会改写提交 ID，请先备份并用 `--dry-run` 预览 |

命令详情见[命令参考](docs/commands.md)。准备接入脚本、编辑器或共享仓库时，请先核对[已验证的互操作场景](docs/compatibility.md)与[已知限制](docs/limitations.md)。

## 开发与测试

[命令入口](cmd/revfloe/main.go)负责启动程序，[核心包](internal/vcs)实现仓库操作。可从[代码架构](docs/architecture.md)和[开发指南](docs/development.md)开始阅读。

```sh
go test -count=1 -v -cover -timeout=20m ./...
go vet ./...
```

测试会在临时仓库里交替使用 Revfloe 和 Git，核对提交、文件和引用，并模拟事务中断。缺少 Git、OpenSSH 或 GnuPG 时，部分用例会跳过，详见[测试方法](docs/testing.md)。

`internal/vcs` 的[语句覆盖率](https://go.dev/blog/cover)表示测试执行过的可执行语句占比。Git 兼容性按具体场景和官方脚本另行验证。

本版运行了 Git 2.44.0 的 1,002 个常规测试脚本。**60 个执行用例并成功退出，161 个整组跳过或未执行用例，781 个失败。** 基础操作、CRLF 邮件补丁、引用名和引用查询四组脚本共 215 项，全部通过。详见[运行环境、逐脚本结果和复现步骤](docs/git-regression.md)。

## 起源与许可

Revfloe 起源于对 [Write yourself a Git](https://wyag.thb.lt/) 的学习。仓库保留了 [WYAG 源码存档](wyag.zip)，感谢 [thblt 的参考实现](https://github.com/thblt/write-yourself-a-git)。

Revfloe 采用 [MIT 许可证](LICENSE)。
