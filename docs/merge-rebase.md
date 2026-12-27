# 文件改名、合并冲突与交互式变基

假设你在 `topic` 分支编辑了 `notes.txt`，同时 `main` 把它改名为 `guide.txt`。想保留两条历史可以合并，想整理尚未发布的提交可以变基。开始前先运行 `revfloe status`，提交或另存本地改动。变基前可用 `revfloe branch backup-topic` 保留原来的分支位置。

## 查看改名

```sh
revfloe mv notes.txt guide.txt
revfloe status -s
revfloe diff --cached --name-status -M
```

`mv` 同时移动文件并暂存改名。源文件必须是已跟踪的普通文件，有未暂存的修改时先用 `add`。也可以先在磁盘上改名，再暂存旧路径的删除和新路径的新增。提交只存储快照，查看时根据两份快照判断哪些文件发生了改名。

- `R100` 表示内容相同。改名后又编辑过的文件默认按 50% 相似度匹配。用 `revfloe diff -M90% --name-status main topic` 提高阈值，用 `--no-renames` 分开查看删除和新增。
- `diff.renames`、`status.renames`、`merge.renames` 控制是否检测。合并和变基可单次指定 `-X find-renames=75%` 或 `-X no-renames`。大量候选文件可能触发[计算上限](complexity.md)。
- 一方改名、另一方修改时，Revfloe 在新路径上合并内容。双方分别改到不同路径时，用 `ls-files -u` 查看原路径和两个目标路径。确认最终内容后，用 `add` 暂存保留的文件，`rm` 解决要删除的路径，包括只剩阶段 1 的原路径。

## 合并一个分支

在 `main` 上合入 `topic`，希望提交前先检查结果时，可以这样操作。

```sh
revfloe switch main
revfloe merge-base --all main topic
revfloe merge --no-ff --no-commit topic
revfloe status
revfloe diff --cached --name-status
```

`--ff-only` 要求快进。`--no-commit` 只在需要创建合并提交时暂停，配合 `--no-ff` 可避免直接快进。无共同祖先时默认拒绝合并，确认确实要连接两段历史后才使用 `--allow-unrelated-histories`。

文件内容和可执行位分别处理。文本中互不影响的修改会自动合并，重叠区域按 `merge.conflictStyle` 生成标记。默认 `merge` 显示两侧，`diff3` 加入共同祖先，`zdiff3` 还会把两侧相同的开头和结尾移到冲突区外。可用 `revfloe config merge.conflictStyle zdiff3` 设置。二进制文件保留一侧的完整内容。按文件指定 `merge=union` 等规则见[文件属性](attributes.md)。

## 选择策略

| 策略 | 用途和边界 |
| --- | --- |
| `-s ort`、`-s recursive` | 走 Revfloe 的三方合并实现。多个最佳共同祖先会合成为虚拟祖先，内部文本冲突采用更宽的标记，避免与最终冲突混淆 |
| `-s resolve` | 两个分支间按路径合并，关闭重命名推断 |
| `-s subtree` | 自动尝试对齐目录层级。可用 `-Xsubtree=vendor/lib` 明确前缀 |
| `-s ours` | 保留当前树，把其他分支记入父提交 |
| `-s octopus` | 合并多个分支。需要手工解决时停止发布 |

合成祖先时遇到无法安全表达的二进制冲突，操作会停止。遇到普通文本冲突可用 `revfloe mergetool -t 工具名 -- 路径`，检查暂存结果后再继续。外部驱动的配置见[属性和合并工具](attributes.md)。

## 多个分支和目录移动

`revfloe merge one two` 在内存中依次合并各个分支。若有冲突，整个多头合并停止，工作区、索引和当前分支保持原样。可改为逐个合并并解决冲突。使用 `--no-commit` 可以先审查结果，再用 `merge --continue` 创建含多个父提交的合并提交。

`merge --squash topic` 将合并结果放入暂存区，手动提交时只有当前分支一个父提交。`merge -s ours topic` 创建保留当前文件树的合并提交。请区分后者和只在冲突部分偏向本方的 `-X ours`。

目录消失且其中文件改名的方向一致时，合并会检查另一侧在旧目录新增的文件。默认需要确认推断出的新位置。`revfloe config merge.directoryrenames true` 允许自动移动无歧义的新文件，`false` 关闭目录推断。目标被占用时不会直接覆盖。

## 按路径解决冲突

发生冲突时命令返回非零退出码，并保存工作区和索引阶段。下面以双方都修改过的 `guide.txt` 为例，在仓库根目录查看各个版本。

```sh
revfloe ls-files -u
revfloe show :1:guide.txt
revfloe show :2:guide.txt
revfloe show :3:guide.txt
revfloe diff --theirs -- guide.txt
```

| 阶段 | 普通合并 | 变基遇到冲突 |
| --- | --- | --- |
| 1，`--base` | 共同祖先 | 正在重放的原提交的父版本 |
| 2，`--ours` | 当前分支 | 新起点加上已重放的修改 |
| 3，`--theirs` | 合入的分支 | 正在重放的原提交 |

新增、删除或改名冲突可能缺少某个阶段。可以直接编辑文件，保留自动合并的部分。若确定整份文件只需要某一侧，运行 `revfloe restore --ours -- guide.txt` 或 `revfloe restore --theirs -- guide.txt`。这会覆盖该文件的工作区内容，索引仍保留未解决状态。合并前指定 `-X ours` 或 `-X theirs` 则仅对冲突的文本区块或二进制内容偏向一侧，路径冲突仍需处理。

```sh
revfloe add guide.txt
revfloe ls-files -u
revfloe diff --cached --check
revfloe diff --cached -- guide.txt
```

需要删除时改用 `revfloe rm guide.txt`。`--check` 检查新增行的残留冲突标记和行尾空格、制表符。若已误暂存，先备份手动编辑的文件。用 `revfloe ls-files --resolve-undo` 查看解决记录，还在记录中的文件可以用 `revfloe restore --merge --conflict=diff3 -- guide.txt` 重建冲突。也支持 `revfloe checkout -m -- guide.txt`。

确认 `ls-files -u` 已无输出并检查暂存内容后，按正在进行的操作选择下一步。

| 操作 | 完成或继续 | 放弃并恢复 | 清除进度，保留当前文件和索引 |
| --- | --- | --- | --- |
| 合并 | `revfloe merge --continue` | `revfloe merge --abort` | `revfloe merge --quit` |
| 变基 | `revfloe rebase --continue` | `revfloe rebase --abort` | `revfloe rebase --quit` |

**中止会丢弃操作涉及路径上的解决进度。** 退出只清除操作记录，之后无法再用 `--continue` 或 `--abort`。变基退出后 HEAD 保持分离，若要保留当前位置，请创建分支。

## 复用已解决的冲突

```sh
revfloe config rerere.enabled true
revfloe merge topic
revfloe rerere status
revfloe rerere diff
```

遇到文本冲突时，Revfloe 会保存去掉分支名称的冲突内容。编辑后用 `add` 或 `rerere` 记录解决结果。下次遇到相同冲突时，先尝试将旧解决方案合入新的上下文。默认只更新工作区，请检查并暂存。配置 `rerere.autoupdate true` 后可自动暂存。合并或变基仍需要执行相应的 `--continue`。

`rerere remaining` 查看待处理路径，`rerere forget 文件` 忘记当前冲突的解决方案，`rerere clear` 清除本次跟踪记录。`.git` 仓库使用 Git 的 `rr-cache` 和 `MERGE_RR` 格式。

## 整理本地提交

在 `topic` 上执行 `revfloe rebase main`，将分叉后的普通提交重放到 `main`。默认展开合并历史。`--rebase-merges` 或 `-r` 重建父关系。若原合并的冲突路径、模式和三个阶段的对象仍一致，重建时可以复用原来的手动解决结果。输入改变时需要重新核对冲突。也可用 `pull --rebase=merges` 在抓取后保留拓扑。需要更换起点时用 `revfloe rebase --onto main old-base`。用 `revfloe rebase -i HEAD~4` 整理最近四个普通提交，或用 `revfloe rebase -i --root` 从根提交开始。

计划按从上到下的顺序执行。例如下面的四个 ID 代表编辑器列出的原提交。请保留自己仓库里的 ID，移动整行可以调整顺序。

```text
pick 1a2b3c4 Start the guide
fixup 2b3c4d5 Correct spelling
edit 3c4d5e6 Add examples
reword 4d5e6f7 Finish the guide
```

| 指令 | 操作 |
| --- | --- |
| `pick`、`p` | 应用提交 |
| `reword`、`r` | 应用后编辑提交说明 |
| `edit`、`e` | 应用后暂停，允许改写提交或追加提交 |
| `squash`、`s` | 合入前一条已重放的提交，合并说明 |
| `fixup`、`f` | 合入前一条，保留前一条说明。`-C` 使用当前说明，`-c` 再编辑 |
| `drop`、`d` | 跳过指定提交 |
| `exec 命令`、`x 命令` | 发布当前检出结果后执行命令，非零退出时暂停 |
| `label 名称`、`reset 名称` | 在 `-r` 计划中命名当前提交或回到标记的位置 |
| `merge -C 原合并ID 名称` | 在 `-r` 计划中重新合入标记的分支。`-c` 允许修改说明 |
| `break`、`b` | 单独占一行，无需 ID，在这里暂停 |

ID 可用至少四位的唯一前缀。ID 后的标题只作提示。空行和以 `#` 开头的行会被忽略。删除某行会省略该提交，建议用 `drop` 明确意图。空计划、重复 ID 和范围外的提交会被拒绝。手工编排分支时先用 `label` 保存分叉点，完成侧支后给它命名，再 `reset` 到分叉点，重放主线，最后用 `merge -C` 合入侧支。

上例在 `edit` 停下后，修改文件，运行以下命令。需要同时修改提交说明时，可将 `--no-edit` 换为 `-m "Explain examples"`。

```sh
revfloe add guide.txt
revfloe commit --amend --no-edit
revfloe rebase --continue
```

- `revfloe rebase -i --autosquash main` 会按已有提交标题或 ID 前缀排列 `fixup! `、`squash! ` 和 `amend! ` 提交。可设置 `rebase.autoSquash`，或用 `--no-autosquash` 临时关闭。
- `revfloe rebase --edit-todo` 只编辑余下的步骤。遇到冲突用 `revfloe rebase --show-current-patch` 查看原提交。解决后暂存并继续。仅当确定要舍弃当前整个冲突提交时，才使用 `revfloe rebase --skip`。后续提交仍可能再次冲突。
- 计划编辑器优先读取 `GIT_SEQUENCE_EDITOR`、全局 `sequence.editor`，再依次查找 `GIT_EDITOR`、全局 `core.editor`、`VISUAL`、`EDITOR`。提交说明从 `GIT_EDITOR` 开始查找。使用会等待保存完成的程序，例如 `code --wait`。只接受程序和字面参数，不解释 shell 语法。交互终端默认在 Windows 使用记事本，其他系统使用 vi。
- 自动化可用 `revfloe rebase -i --todo plan.txt main` 或 `--todo -` 读取 UTF-8 计划。设置编辑器为 `:` 可直接接受初始内容。计划和说明各限制为 8 MiB。

## 自动储藏和逐步验证

`revfloe rebase --autostash --exec "go test ./..." main` 会先储藏已跟踪文件的改动，在每个重放结果检出后运行检查。`--exec` 和计划中的 `exec` 使用工作树根目录及本机 shell，只对可信命令和代码使用。检查失败后修复问题，再用 `rebase --continue` 前进。

`--autostash` 在完成或中止时尝试分别恢复索引和工作区。`--quit` 保留储藏条目。若恢复失败，请用 `stash list` 检查保留下来的条目。`--empty=drop`、`keep`、`stop` 控制原本非空、重放后变空的提交。

## 进度与互操作

暂停期间原分支仍指向变基前的提交，HEAD 分离在最后一个成功的提交上。完成后才更新原分支。若其他程序移动了分支或 HEAD，Revfloe 会停止，先检查 `revfloe reflog` 并保留需要的提交。若程序报告事务中断，请先按[事务恢复指南](recovery.md)操作。

在 `.git` 工作区里可以用 Git 查看冲突阶段和暂存解决结果。变基计划保存在 Revfloe 自己的 `REVFLOE_REBASE` 文件中，请用发起操作的工具继续或中止。挑选、撤销和邮件补丁通过 `REVFLOE_SEQUENCE` 保存进度。与 Git 对照时可查阅 [Git 的变基指令](https://git-scm.com/docs/git-rebase)和[冲突版本选择](https://git-scm.com/docs/git-restore)。

[命令参考](commands.md) · [当前限制](limitations.md) · [文档目录](index.md)
