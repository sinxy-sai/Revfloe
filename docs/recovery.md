# 找回提交与恢复事务

先判断上一次操作是否已经结束。已经完成的提交、重置和切换可通过引用日志查找。意外退出留下的未完成操作则通过本地事务恢复。合并冲突和变基暂停会保存进度。用 `revfloe status` 确认正在执行的操作，解决冲突后运行 `revfloe merge --continue` 或 `revfloe rebase --continue`。若程序明确报告事务中断，先按下文恢复事务，再检查合并或变基进度。详见[合并与变基](merge-rebase.md)。

`cherry-pick`、`revert` 和 `am` 暂停时，`status` 会显示剩余数量。解决当前冲突后暂存，再对相同命令使用 `--continue`。`--skip` 丢弃当前补丁，`--abort` 回到整组操作开始时的状态，`--quit` 保留当前结果并结束队列。上述进度由发起操作的工作树单独保存。详见[挑选和撤销](history-patches.md)。

抓取过程中断时，`recover` 会将本地引用、打包引用、日志、`FETCH_HEAD` 与 `shallow` 一起还原。选择 `recover --continue` 时会根据计划中的浅边界检查目标对象。恢复完成后用 `revfloe rev-parse --is-shallow-repository` 和 `revfloe fsck --full` 核对。若推送已在服务端完成，本地回滚不会撤回远端的更新。详见[引用映射与浅仓库](remotes.md)。

## 找回一个提交

```powershell
revfloe reflog -n 10
revfloe reflog show main --format="%H %gd %gs"
revfloe rev-parse 'HEAD@{1}'
revfloe branch rescue 'HEAD@{1}'
revfloe log --oneline rescue
```

先查看输出，确认需要保留的提交序号，示例中的 1 仅表示上一次位置。序号会随新的引用更新变化。创建分支后可使用固定的分支名检查内容。PowerShell 下请用单引号包裹含花括号的表达式。

| 表达式 | 含义 |
| --- | --- |
| `HEAD@{0}`、`HEAD@{1}` | HEAD 的最新一条记录及前一条记录，包括切换分支 |
| `main@{2}` | main 分支向前数两次的位置 |
| `@{1}` | 当前分支的上一条记录，分离状态下使用 HEAD |
| `@{-1}` | 上一次检出的分支或分离提交。`switch -` 可以切回 |
| `HEAD@{1.day.ago}` | 本机日志在一天前记录的位置 |
| `main@{2025-01-01}` | 按本地日期查询。早于第一条时只能返回最早可知的位置 |

引用日志仅存在于本地，克隆和推送不会复制对方的日志。它保留的是对象 ID，不能找回从未保存为对象的任意磁盘编辑。`reset --hard` 会丢弃已跟踪文件的未提交修改，完成后事务备份也会清理。

## 管理日志

```sh
revfloe reflog list
revfloe reflog exists refs/heads/main
revfloe log -g -n 5
revfloe reflog show --all --format="%H %gD %gs"
revfloe reflog expire --all --dry-run --verbose
```

- `show` 为默认子命令，支持 `-n`、`--all`、`--no-abbrev` 和 `--date=iso`、`short`、`unix`、`iso-strict`。格式字段支持 `%H`、`%h`、`%gd`、`%gD`、`%gs`、`%gn`、`%ge`、`%n` 及 `%%`。
- `write 完整引用 旧ID 新ID 消息` 只追加记录。两个 ID 必须是仓库中存在的完整对象 ID。
- `delete 'main@{2}'` 删除选中的记录。`drop refs/heads/main` 删除整份日志。`drop --all` 会删除所有本地引用日志，保留引用本身。
- `expire` 按时间清理指定日志。默认保留 90 天，不可达记录默认 30 天。可通过 `gc.reflogExpire`、`gc.reflogExpireUnreachable` 或 `--expire`、`--expire-unreachable` 指定日期、相对时间、`all` 或 `never`。`--stale-fix` 同时清理引用损坏对象的记录。
- `delete` 和 `expire` 支持 `--dry-run --verbose` 预览，`--rewrite` 衔接剩余记录的旧 ID，`--updateref` 将直接引用移到剩余日志的最新位置。该选项不会切换工作区。清理日志前先为重要提交创建分支，避免后续垃圾回收使历史无法找回。

普通仓库默认记录 HEAD、分支和远端跟踪引用。裸仓库默认不自动创建日志。`revfloe config core.logAllRefUpdates true` 可启用自动创建，`always` 还包括标签。`false` 停止自动创建新日志，已存在的日志继续更新。未配置身份时，克隆或切换等无需创建提交的操作可使用本地占位身份 `Revfloe <revfloe@localhost>`。

文件位于元数据目录的 `logs/HEAD` 和 `logs/refs/...`。格式对照 [Git 引用更新规范](https://git-scm.com/docs/git-update-ref)、[Git 引用日志](https://git-scm.com/docs/git-reflog)和[修订表达式](https://git-scm.com/docs/gitrevisions)。Revfloe 提供上文列出的参数、日期语法和格式字段子集。

## 恢复中断的操作

先停止对同一工作区的其他写入，再执行 `revfloe recover --status`。这条命令显示操作名称和受影响的路径。恢复需要在出错的仓库中运行，裸仓库可以用 `revfloe -C central.git recover --status`。

| 状态 | 处理方式 |
| --- | --- |
| 没有待恢复的事务 | 无需处理。已完成的引用移动可查 reflog |
| preparing | 尚未发布变更，运行 `recover` 清理准备文件 |
| active | 默认 `recover` 或 `recover --abort` 恢复操作前的文件。`recover --continue` 写完计划中的修改 |
| done | 已完成提交或回滚，运行 `recover` 仅清理残留文件 |

恢复期间再次中断，可在核对状态后重新执行同一命令。只有与操作前或操作后字节及权限相符的文件才允许恢复。外部修改、备份缺失、校验失败或其他写入者的锁都会阻止不安全的写入。遇到这些错误时先备份整个仓库，包括隐藏目录和独立编辑。不要手改清单、删除锁或直接执行硬重置。

## 持久化边界

每次操作在元数据目录内使用 `revfloe.guard` 作为进程锁载体。文件可以留在磁盘，持有中的操作系统锁会在进程退出时释放。`revfloe-txn/` 存放事务清单和按 SHA-256 校验的前后文件内容。文件落盘后才发布 active 清单。工作区、索引、状态文件、日志和引用依次更新。清单原子改名为 done 后，恢复只执行清理。

普通写入失败会尝试立即回滚。进程异常退出时，Revfloe 会阻止继续操作未完成的仓库，等待显式选择恢复方向。引用和索引的 `.lock` 通过硬链接确认归属。工作目录与元数据需要位于同一支持硬链接和原子重命名的文件系统。事务备份可能包含未提交内容，应按工作区同等敏感程度保护。

不可变对象在引用更新前写入，失败后可能留下不可达对象。一次事务的边界是单个仓库内的一组更新。远端已接收的推送不会随本地回滚撤销。克隆的初始化、获取和检出，以及拉取的获取与合并分阶段完成。初始化和向外部空目录导出快照不提供整目录回滚。其他工具不识别 Revfloe 的恢复清单，恢复前请勿同时运行 Git 写入命令。
