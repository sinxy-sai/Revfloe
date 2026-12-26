# 仓库目录

`init` 以 `.revfloe` 作为元数据目录，`init --git` 使用 `.git`。`init --bare` 直接把目标目录当作元数据根，不创建工作区。`revfloe rev-parse --git-dir` 返回程序实际使用的路径。

```text
project/
├── .revfloe/
│   ├── HEAD
│   ├── config
│   ├── shallow
│   ├── index
│   ├── objects/
│   │   ├── 01/...
│   │   ├── info/
│   │   └── pack/
│   ├── info/exclude
│   ├── refs/
│   │   ├── heads/main
│   │   ├── tags/
│   │   └── remotes/origin/main
│   └── packed-refs
└── notes.txt
```

上图采用文件引用。选择 [Reftable](large-repositories.md) 时，引用和日志由 `reftable/tables.list` 列出的表提供。`objects/info/commit-graph`、`objects/pack/multi-pack-index` 和 `objects/pack/*.bitmap` 是可重建的辅助索引。

上图展示可能出现的路径。刚初始化时尚无提交和分支文件，索引在写入暂存区时创建。程序读取 Git 生成的 `packed-refs`。Revfloe 与 Git 都能在 `objects/pack` 中写入 `.pack`、`.idx` 和用于保留不可达对象时间的 `.mtimes` 文件。

## 操作状态

| 文件 | 用途 |
| --- | --- |
| `HEAD` | 当前分支名或分离提交 |
| `FETCH_HEAD` | 最近抓取的对象 ID、合并标志和来源引用 |
| `shallow` | [浅仓库](remotes.md)的边界提交 ID，每行一个。补全全部边界后移除 |
| `refs/remotes/origin/HEAD` | 指向默认远端跟踪分支的符号引用 |
| `ORIG_HEAD` | 移动分支的重置、合并或变基前的提交 |
| `MERGE_HEAD`、`MERGE_MSG` | 合并暂停时另一端的提交和默认消息 |
| `REVFLOE_MERGE` | 取消合并时核对原始 HEAD 和受影响的路径 |
| `REBASE_HEAD` | 变基发生冲突或在 edit 暂停时的原提交 |
| `REVFLOE_REBASE` | [变基进度](merge-rebase.md)，记录原分支、起点、暂停原因、涉及路径和剩余步骤 |
| `index.lock`、`refs/heads/main.lock` | 与 Git 兼容的写入锁 |
| `logs/HEAD`、`logs/refs/...` | 本地引用日志 |
| `revfloe.guard` | 系统级写入锁的载体，文件存在不代表正在写入 |
| `revfloe-txn/` | 事务清单、校验数据和恢复副本，正常完成后清理 |

工作区发现会从当前目录向上查找。不要在已有仓库中重复初始化另一套元数据。遇到持锁错误时先检查是否仍有进程写入，不要直接删除活动锁。
