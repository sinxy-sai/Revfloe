# 索引与暂存区

索引是工作区和提交之间的中间层。它让用户可以先选择要提交的内容，再生成提交。

索引的二进制布局、对齐规则和状态比较算法分别见[数据格式详解](data-formats.md)与[算法原理](algorithms.md)。

```mermaid
sequenceDiagram
    participant User as 用户
    participant Worktree as 工作区
    participant Index as 索引
    participant Objects as 对象库

    User->>Worktree: 修改文件
    User->>Index: revfloe add
    Index->>Objects: 写入 Blob
    Index->>Index: 更新条目
    User->>Objects: revfloe commit
    Objects->>Objects: 生成 Tree
    Objects->>Objects: 生成 Commit
```

![add 到 commit 的流程](diagrams/add-commit-flow.svg)

## 索引条目

每个 `GitIndexEntry` 记录：

- 创建时间和修改时间
- 设备号和 inode
- 文件类型和权限
- 用户 ID、组 ID 和文件大小
- Blob SHA-1
- stage 和 assume-valid 标志
- 使用 `/` 分隔的仓库相对路径

## `add` 的内部流程

`add` 的实现分为几步：

1. 检查所有输入路径，确认文件位于工作区内。
2. 从索引中移除同名旧条目。
3. 读取文件并写入 Blob 对象。
4. 读取文件元数据。
5. 创建新的索引条目。
6. 将完整索引重新写回 `.revfloe/index`。

```bash
revfloe add hello.txt
revfloe add src/main.py
```

当前 `add` 接受文件路径，暂不支持递归添加目录。

在 Windows 上，`add` 和 `rm` 会先展开 8.3 短路径，再按系统的路径规则匹配仓库目录和索引条目。若磁盘上的文件名是 `Docs/ReadMe.txt`，执行 `revfloe add docs/readme.txt` 后，索引仍会记录 `Docs/ReadMe.txt`。再次用不同大小写添加同一文件只会更新这一条记录。

## `ls-files`

列出索引中的路径：

```bash
revfloe ls-files
revfloe ls-files --verbose
```

`--verbose` 还会显示索引版本、条目类型、权限、Blob SHA-1、时间、设备、inode 和标志。

## `rm`

`rm` 同时从工作区删除文件并从索引移除条目：

```bash
revfloe rm hello.txt
```

如果路径不在索引中，命令会失败；实现内部提供了跳过缺失路径的参数供 `add` 重用。

## 从索引生成 Tree

`tree_from_index` 会把索引路径按目录分组，从最深目录向根目录构建 Tree：

```text
src/main.py
src/lib/util.py
        ↓
src Tree
        ↓
root Tree
```

每个目录都会变成一个 Tree 对象，根 Tree 的 SHA-1 会写入 Commit 的 `tree` 字段。

## 当前格式边界

Revfloe 能够读取真实 Git 写入的常见索引，也能让真实 Git 读取它生成的索引用于一般命令。但当前索引写入仍缺少标准 20 字节 trailer，完整 `git fsck` 可能报告索引损坏，详见[互操作性](compatibility.md)。
