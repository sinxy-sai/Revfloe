# 分支、撤销与多人协作

从[第一个仓库](getting-started.md)的 `main` 分支开始，先确认 `revfloe status --short` 没有输出。

## 开发与合并

```powershell
revfloe switch -c topic
Add-Content -Encoding ascii notes.txt "second"
revfloe add notes.txt
revfloe commit -m "Extend notes"
revfloe switch main
revfloe merge topic
revfloe tag -a v0.1 -m "First draft"
```

如果两个分支都继续开发，合并会寻找共同祖先并检测文件改名。发生冲突时检查 `revfloe status` 与 `revfloe ls-files -u`。手动整理文件后执行 `revfloe add notes.txt`、`revfloe diff --cached --check` 和 `revfloe merge --continue`。放弃本次合并可用 `revfloe merge --abort`，它会丢弃合并所涉路径上的解决进度。

## 选择撤销方式

| 目的 | 命令 | 影响 |
| --- | --- | --- |
| 撤销暂存 | `revfloe restore --staged notes.txt` | 工作区保留 |
| 放弃未暂存编辑 | `revfloe restore notes.txt` | 磁盘文件被索引版本替换 |
| 取出历史文件 | `revfloe restore --source HEAD~1 notes.txt` | 只更新该工作区路径 |
| 回退本地提交并保留暂存 | `revfloe reset --soft HEAD~1` | 移动分支 |
| 取消暂存并回退本地提交 | `revfloe reset --mixed HEAD~1` | 移动分支并重建索引 |
| 撤销已发布的普通提交 | `revfloe revert 提交ID` | 新增反向提交 |

**`reset --hard` 会覆盖已跟踪文件的未提交修改。** 在练习副本中试用。`ORIG_HEAD` 能定位最近一次移动前的提交，无法找回未提交的磁盘内容。`rebase` 会产生新的提交 ID，适合尚未发布的分支。发生冲突时，`rebase` 会停在当前提交。解决并暂存后用 `revfloe rebase --continue` 继续，用 `revfloe rebase --abort` 返回原分支。`cherry-pick`、`revert` 和 `am` 发生冲突时也可继续、跳过或中止。参阅[历史与补丁](history-patches.md)。详见[合并与交互式变基](merge-rebase.md)。

## 两个工作副本

按[项目首页](../README.md)创建 `central.git`、`alice` 和 `bob`。在父目录执行以下命令。

```powershell
Add-Content -Encoding ascii alice/notes.txt "second draft"
revfloe -C alice add notes.txt
revfloe -C alice commit -m "Revise notes"
revfloe -C alice push
revfloe -C bob fetch origin
revfloe -C bob log --oneline origin/main
revfloe -C bob pull --ff-only
```

`fetch` 会更新 `origin/main`，保留当前分支和工作区。若两端已分叉，先确认本地修改已提交，再用 `revfloe merge origin/main` 解决分叉。默认推送保留快进检查。可以用 `revfloe push --dry-run origin HEAD:review` 查看不同名分支的推送计划，用 `revfloe remote prune -n origin` 查看过期的本地跟踪引用。参阅[远端管理与浅仓库](remotes.md)。

## 本机 HTTP 实验

```powershell
revfloe -C central.git serve --port 9418
```

另开终端，执行 `git clone http://127.0.0.1:9418/repo.git client` 或 `revfloe clone http://127.0.0.1:9418/repo.git client`。服务只绑定回环地址，用 Ctrl+C 结束。需要推送时可为实验裸仓库添加 `--allow-push`。此示例未启用认证，允许写入后本机其他进程也能尝试推送。使用 TLS 和独立读写令牌的步骤见[网络指南](network.md)。
