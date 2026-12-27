# 暂存区

![暂存与提交](diagrams/add-commit-flow.svg)

索引是一组按路径排序的条目。普通路径使用阶段 0。`revfloe ls-files --stage` 输出文件模式、blob ID、阶段和路径。

## 暂存范围

```sh
revfloe add notes.txt
revfloe add docs
revfloe add .
revfloe add -A
revfloe diff --cached
```

`add .` 处理当前目录及下级目录，包含范围内已删除的跟踪项。无路径的 `add -A` 从工作区根目录处理。忽略规则主要控制未跟踪项，`-f` 允许显式添加被忽略的文件。

`rm --cached 路径` 将路径移出索引并保留磁盘文件。`restore --staged 路径` 将选中项恢复为 HEAD 的快照。普通 `restore 路径` 从索引重写磁盘文件，会放弃该文件未暂存的修改。

## 格式和标志

```sh
revfloe update-index --show-index-version
revfloe update-index --index-version=4
revfloe ls-files -v
revfloe ls-files --eol
```

Revfloe 可以读写 Git 索引 v2、v3 和 v4。新索引默认采用 v2，创建时也可通过 `GIT_INDEX_VERSION` 或 `index.version` 指定。v2 无法容纳扩展标志，使用时会自动升级到 v3。v4 采用路径前缀压缩。

| 命令 | 作用 |
| --- | --- |
| `add -N 文件` | 记录添加意向。普通 `add` 前文件内容不进入提交 |
| `update-index --assume-unchanged 文件` | 跳过常规工作区改动检测。用 `--no-assume-unchanged` 取消 |
| `update-index --skip-worktree 文件` | 保留索引条目，允许工作区中缺少该文件。用 `--no-skip-worktree` 取消 |
| `update-index --chmod=+x 文件` | 在索引中设为可执行。用 `--chmod=-x` 恢复 |
| `ls-files -v` | 查看标志，`S` 表示跳过工作区，小写字母表示假定未修改 |

Git 的拆分索引会从 `sharedindex.*` 合并基础条目和增删改记录。运行 `revfloe update-index --split-index` 可以创建共享基础索引，后续更新在 `index` 的 `link` 扩展里记录删除和替换位图，再写入新增条目。已有的共享文件保持不变。用 `revfloe update-index --no-split-index` 合并成独立索引。Git 和 Revfloe 可以交替更新同一拆分索引，双方写入时应互斥。

使用 `sparse-checkout set --cone --sparse-index src` 后，路径操作在内存中展开目录，写回时将可折叠的排除子树存为模式 `040000` 的目录项，并保留 `sdir`。`ls-files --sparse -s` 可直接查看目录。含冲突、添加意向或子模块的目录会保持展开。`sparse-checkout reapply --no-sparse-index` 可恢复完整索引。较大的稀疏仓库可能需要更多内存和磁盘。

沿用 Git 已设置的稀疏范围。普通 `add .` 跳过范围外文件，`add --sparse 文件` 允许显式暂存。切换分支时，已有条目沿用跳过标志，新路径参考 `info/sparse-checkout`。请用 Git 管理稀疏范围。参考[属性与换行](attributes.md)了解 `add --renormalize`。

## 冲突阶段

| 阶段 | 内容 |
| --- | --- |
| 0 | 可提交的版本 |
| 1 | 共同祖先 |
| 2 | 当前分支 |
| 3 | 待合并分支 |

新增或删除冲突可能缺少某一阶段。仍有未合并条目时，提交会被拒绝。编辑后重新 `add` 生成阶段 0，确认应删除的路径可以用 `rm` 解决。

`ls-files -u` 只显示未解决的阶段。解决后 `ls-files --resolve-undo` 可查看索引保留的原始阶段，Revfloe 和 Git 都可以用这些记录重建冲突。`revfloe restore --merge -- 文件` 会恢复未合并阶段并覆盖工作区文件，请先保留手动解决的内容。见[按路径解决冲突](merge-rebase.md)。

## 更新保护

程序读取时保留原始索引字节，写入时独占创建 `index.lock` 并重新核对原文件。发现并发修改会中止。两个命令同时执行仍可能产生工作区级别的竞争，建议串行运行。
