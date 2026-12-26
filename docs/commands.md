# 命令参考

`revfloe [-C 目录] 命令 [参数]`。使用 `--` 分隔选项和以短横线开头的文件名。`revfloe <命令> --help` 显示该命令的用法。失败时程序将错误写到标准错误流并返回非零退出码。

## 仓库与协作

| 命令 | 作用 |
| --- | --- |
| `init [-b 分支] [目录]` | 创建工作仓库。`--git` 使用 .git，`--bare` 创建裸仓库 |
| `clone [--git] [-b 分支] 源 [目录]` | 获取历史并检出指定分支，设置 origin |
| `config 键 [值]` | 读取或设置用户身份、日志、索引、`protocol.version` 及[换行与路径配置](working-tree.md) |
| `remote [-v]` | 列出远端及地址 |
| `remote add 名称 地址`、`remote get-url [--push] 名称` | 添加远端或显示读取、推送地址 |
| `remote set-url [--push] 名称 地址` | 修改默认地址或单独设置推送地址 |
| `ls-remote [--symref] [--heads] [--tags] [--refs] [远端或地址]` | 查询引用，默认使用 origin。可直接给出地址，无需先克隆 |
| `credential fill`、`approve`、`reject`、`capability` | [HTTPS 凭据协议](network.md)，fill 的标准输出可能包含密钥 |
| `fetch [远端]` | 下载对象并更新远端跟踪引用 |
| `pull [--ff-only] [远端 [分支]]` | 获取后合并，指定 --ff-only 时拒绝分叉 |
| `push [-u] [远端 [分支]]` | 推送同名分支。-u 记录上游 |
| `serve [--port 端口] [--allow-push] [--tls-cert 文件 --tls-key 文件] [--auth]` | 在本机提供单个裸仓库，默认只读。令牌认证要求 TLS |
| `upload-pack`、`receive-pack` | 在标准流中为授权调用方提供指定裸仓库的读取或写入，支持 --advertise-refs 和 --stateless-rpc |

SSH、HTTP(S)、只读 `git://` 与访问控制的用法见[网络指南](network.md)。

## 工作区与索引

| 命令 | 作用 |
| --- | --- |
| `add 路径...`、`add -A` | 递归暂存路径或整个工作区，-f 可添加忽略文件 |
| `add -N 路径`、`add --renormalize .` | 记录添加意向或按当前规则重新暂存跟踪项。`--sparse` 允许处理稀疏范围外的路径 |
| `check-attr 属性... -- 路径...` | 查询[属性](attributes.md)。`-a` 列出所有已指定属性，`--cached` 使用索引，`--source 修订` 使用快照。`--stdin` 从标准输入读路径，`-z` 使用 NUL 分隔 |
| `update-index --show-index-version`、`update-index --index-version 版本` | 查看或设置 2、3、4 版索引 |
| `update-index 选项 路径...` | 修改 `--[no-]skip-worktree`、`--[no-]assume-unchanged`、`--chmod=+x` 或 `--chmod=-x`，详见[暂存区](index-and-staging.md) |
| `rm [-r] [--cached] [-f] 路径...` | 删除跟踪项，--cached 保留磁盘文件 |
| `check-ignore 路径...` | 显示命中忽略规则的路径 |
| `mv 源 目标` | 移动已跟踪的普通文件并更新索引，先暂存文件上的修改 |
| `status [-s] [-M]` | 显示暂存、未暂存、冲突和未跟踪路径。用 `--no-renames` 分开显示删除和新增 |
| `diff [--cached] [修订] [-- 路径...]` | 默认比较索引和工作区，加 `--cached` 比较 HEAD 和索引。可选 `--name-only`、`--name-status` 或 `--check` |
| `diff [-M百分比] 修订 修订 [-- 路径...]` | 比较两份历史快照，使用 `-M90%` 调整改名阈值 |
| `diff --ours -- 路径...` | 比较工作区文件与冲突阶段，也可用 `--base` 或 `--theirs` |
| `commit -m 消息`、`commit --amend [--no-edit]` | 提交暂存快照或改写最近一次提交，用 `--amend -m 消息` 替换说明 |
| `restore --ours -- 路径...` | 还原本方文件。可改用 `--theirs` 选择另一方，或用 `--merge --conflict=diff3` 重建冲突。也支持 `checkout` |
| `restore [--source 修订] [--staged] [--worktree] 路径...` | 恢复选定的暂存项或磁盘文件 |

## 分支与历史

| 命令 | 作用 |
| --- | --- |
| `branch [名称 [起点]]`、`branch -d 名称` | 列出、创建或删除已合并的松散分支。--show-current 查看当前分支 |
| `switch 分支`、`switch -c 新分支 [起点]`、`switch --detach 修订` | 切换、创建或分离 HEAD。`switch -` 返回上次检出位置 |
| `checkout 分支`、`checkout -b 新分支 [起点]` | 切换或创建分支 |
| `checkout 修订 空目录` | 导出普通文件快照 |
| `merge [--ff-only] [-m 消息] 修订` | 另支持 `--no-ff`、`--no-commit`、`--allow-unrelated-histories` 和 `-X 选项` |
| `merge --continue`、`--abort`、`--quit` | 完成合并、还原合并前的状态或仅清除操作记录 |
| `merge-base [--all] 修订 修订` | 查询一个或全部最佳共同祖先 |
| `rebase [-i] [--autosquash] [--onto 起点] 上游` | 重放线性历史。可用 `--root` 代替上游，用 `--todo 文件` 载入计划 |
| `rebase --continue`、`--skip`、`--abort`、`--quit` | 继续、跳过冲突提交、还原起始状态或保留当前进度并退出 |
| `rebase --edit-todo`、`rebase --show-current-patch` | 修改待执行的步骤或查看当前原始补丁，见[合并与变基](merge-rebase.md) |
| `cherry-pick 提交` | 重放单个提交 |
| `reset [模式] [修订]` | 支持 --soft、--mixed（默认）、--hard |
| `revert 提交` | 创建一次反向提交 |
| `tag [名称 [修订]]` | 列出或创建标签，-a -m 消息创建附注标签 |
| `log [--oneline] [-n 数量] [修订]` | 遍历提交图 |
| `show [修订[:路径]]`、`show :2:路径` | 输出原始对象内容或指定索引阶段的版本 |

## 引用日志与事务

| 命令 | 作用 |
| --- | --- |
| `reflog [show] [-n 数量] [引用]`、`log -g` | 从新到旧查看引用变动，默认查看 HEAD |
| `reflog list`、`reflog exists 引用` | 列出日志或检查是否存在 |
| `reflog write 完整引用 旧ID 新ID 消息` | 追加单条记录，不移动引用 |
| `reflog delete 选择器...`、`reflog drop 引用...` | 删除指定记录或整份日志 |
| `reflog expire --all --dry-run --verbose` | 预览过期清理 |
| `recover --status` | 检查未完成事务 |
| `recover`、`recover --abort`、`recover --continue` | 默认回滚，--continue 按原计划继续 |

查阅[日志维护选项与中断恢复](recovery.md)了解各命令的影响范围。

## 对象库维护

| 命令 | 作用 |
| --- | --- |
| `count-objects [-v] [-H]` | 统计松散对象、打包条目、包数、容量和重复副本 |
| `verify-pack [-v] [包索引...]` | 校验当前仓库的一个或多个包，省略路径时检查全部包。`-v` 按索引顺序显示 ID、偏移、CRC32 |
| `repack [-a] [-d] [--dry-run]` | 默认只打包新增的松散对象。`-a` 合并普通包，`-d` 清理被替代的副本。支持 `--window` 和 `--depth` |
| `gc [--auto] [--dry-run] [--aggressive]` | 合并并回收对象。可用 `--no-prune` 保留所有对象或用 `--prune=日期` 指定截止时间 |
| `prune [-n] [-v] [--expire 日期]` | 清理松散对象和重复副本。`-n` 只预览，`-v` 列出过期 ID |
| `pack-objects --stdout` | 从标准输入读取完整对象 ID。`--revs` 按修订选择，`--all` 遍历所有引用。`--delta-base-offset` 生成偏移差分 |
| `index-pack --stdin` | 接收二进制 Pack，验证并在当前仓库发布包和索引 |

阅读[维护指南](maintenance.md)了解保留期、文件锁、备份和管道示例。

## 底层检查

| 命令 | 作用 |
| --- | --- |
| `hash-object [-w] [-t 类型] 文件` | 计算对象 ID，`-w` 保存对象。`--path 名称` 指定属性匹配路径，`--no-filters` 使用原始内容 |
| `cat-file -p/-s/-t 对象` | 查看对象内容、大小或类型 |
| `ls-files [-s] [-v] [-z] [路径...]` | 查看阶段与标志。`-u` 仅列冲突，`--resolve-undo` 查看解决记录，`--eol` 查看换行 |
| `ls-tree [-r] 修订` | 查看目录树 |
| `rev-parse 修订` | 解析 ID，也可通过 --git-dir、--show-toplevel 查询目录 |
| `show-ref` | 列出引用和目标 ID |
| `fsck [--full] [--no-reflogs]` | 检查 HEAD、引用、索引和引用日志的可达对象。`--full` 还校验所有普通松散对象和已索引的 Pack |

会改写文件或历史的命令先阅读[工作流](workflows.md)。
