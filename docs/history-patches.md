# 历史查询、按块暂存和补丁交换

以下示例假设 `topic` 从 `main` 分出，两个分支都可能有新提交。路径放在 `--` 之后，避免与分支重名。

## 比较两条分支

| 想知道什么 | 命令 |
| --- | --- |
| 哪些提交能从 topic 到达、从 main 到不了 | `revfloe log --oneline main..topic` |
| 两边各自多出几次提交 | `revfloe rev-list --left-right --count main...topic` |
| topic 还有哪些改动没有被移植到 main | `revfloe rev-list --right-only --cherry-pick --no-merges main...topic` |
| 从共同祖先到 topic 改动了哪些文件 | `revfloe diff --name-status main...topic` |
| 两个分支当前的文件树差多少 | `revfloe diff --stat main..topic` |
| 主线上有哪些合并 | `revfloe log --first-parent --merges --oneline main` |

两个点在 `log` 里限定提交集合，在 `diff` 里选取两个快照。三个点在 `log` 里选取两侧各自独有的提交，在 `diff` 里从合并基比较到右端。

```sh
revfloe log --all --graph --oneline --decorate -n 30
revfloe log --since=2025-01-01 --author=Alice -i --grep=fix --format="%h %as %an %s"
revfloe log --follow -p -- docs/commands.md
revfloe log -ScommitAs -- internal/vcs
revfloe log -G"^func .*merge" -- internal/vcs
revfloe rev-list --objects main..topic
```

`-S` 比较字符串出现次数，`-G` 匹配新增或删除行。`--follow` 一次跟踪一个文件。`--cherry-mark` 用 `=` 标注两侧补丁等价的提交。浅仓库只能看到本地边界内的历史，必要时先加深。部分克隆做内容检索或相似度计算时可能按需取回对象。

## 逐块整理暂存区

```sh
revfloe diff --histogram -U5 -- README.md
revfloe diff --word-diff -- README.md
revfloe add -p -- README.md
revfloe diff --cached --check
revfloe diff --cached
revfloe diff
```

`diff --cached` 展示准备提交的部分，最后一条 `diff` 展示仍留在工作区的部分。`-U5` 指定前后各五行上下文。可以用 `--diff-algorithm=myers`、`minimal`、`patience`、`histogram` 选择算法。`--color` 输出终端颜色，生成可重新应用的补丁时关闭颜色和按词显示。

| 输入 | 当前动作 |
| --- | --- |
| `y`、`n` | 接受或略过这一块 |
| `a`、`d` | 接受或略过这个文件剩余的块 |
| `s` | 按中间未改动的行拆分 |
| `e` | 用配置的编辑器调整补丁。原始行和上下文必须保留 |
| `q` | 结束并保存已选内容 |

新文件可以先用 `add -N 文件` 标为添加意向。二进制变更、删除和符号链接按整个文件选择。`add -i` 提供文件菜单，输入文件序号或 `*` 选取全部。`reset -p HEAD -- 文件` 或 `restore --staged -p -- 文件` 可以逐块撤销暂存。以上选择都保留工作区内容。

## 交换未提交的修改

在发送方生成补丁，在接收方的对应基线先预检、再应用。示例使用保留标准输出字节的 shell。Windows PowerShell 5.1 的文本重定向可能改变编码和换行，可用 Git Bash 或 cmd.exe 生成文件。

```sh
revfloe diff --binary --cached > change.patch
revfloe apply --stat change.patch
revfloe apply --check --index change.patch
revfloe apply --index change.patch
revfloe diff --cached
```

默认 `apply` 修改工作区，`--cached` 只修改索引，`--index` 要求受影响路径的工作区与索引一致并同时更新。`-R` 反向应用。默认去掉一个路径分量，例如 `a/`，可用 `-p0` 保留原路径。补丁包含部分无上下文修改时，先核对目标和行号再使用 `--unidiff-zero`。

`--3way` 可以用本地已有的基版本尝试三方合并。返回冲突时运行 `ls-files -u`，手工处理并 `add`。普通 `apply` 没有提交队列。多文件补丁中某一路径不合法或直接应用失败时，事务不发布部分工作区和索引变更。

## 交换一组提交

```sh
revfloe format-patch -o outgoing main..topic
revfloe format-patch --stdout main..topic > series.mbox
revfloe patch-id --stable < series.mbox
```

第一条按提交创建独立文件，第二条生成一份邮件序列。选择一种格式交给接收方。`format-patch -1 HEAD` 只导出最后一个普通提交。邮件补丁传递作者、日期、说明和文件变化，合并拓扑应通过抓取或 bundle 传递。

在接收分支的干净工作区运行 `revfloe am -3 series.mbox`。如果暂停，用 `revfloe am --show-current-patch` 查看当前邮件的差异。解决冲突并暂存后执行 `revfloe am --continue`。也可以 `--skip` 跳过当前补丁，`--abort` 回到整组操作开始前，或 `--quit` 仅移除进度。

## 挑选和撤销

```sh
revfloe cherry-pick -x main..topic
revfloe revert -n HEAD~2..HEAD
revfloe diff --cached
```

第一条将提交从旧到新应用并附上来源 ID。第二条将最近两个提交从新到旧反向应用，`-n` 保留结果供检查后手动提交。显式给出多个 ID 时遵循参数顺序。遇到合并提交，用 `-m 1` 指定以第一个父提交为主线。挑选和撤销使用与 `am` 相同的四个恢复选项。操作暂停时用 `status` 确认当前命令，再使用该命令继续。
