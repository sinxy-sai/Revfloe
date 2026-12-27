# 命令参考

`revfloe [-C 目录] [-c 键=值] [--git-dir 路径] [--work-tree 路径] 命令 [参数]`。使用 `--` 分隔选项和以短横线开头的文件名。`revfloe <命令> --help` 显示该命令的用法。失败时程序将错误写到标准错误流并返回非零退出码。

## 仓库与协作

| 命令 | 作用 |
| --- | --- |
| `init [-b 分支] [--object-format=sha256] [--ref-format=reftable] [目录]` | 创建工作仓库。`--git` 使用 .git，`--bare` 创建裸仓库 |
| `clone [--git] [-o 名称] [-b 分支或标签] 源 [目录]` | 默认远端为 origin。可用 `--single-branch`、`--no-single-branch` 和 `--no-tags` |
| `clone --depth 数量 源 [目录]` | [浅克隆](remotes.md)，还可按 `--shallow-since 日期` 或 `--shallow-exclude 引用` 选取历史 |
| `clone --mirror 源 目录`、`clone --bare 源 目录` | [镜像或裸克隆](remotes.md)，可用 `--bundle-uri` 预置对象 |
| `push --mirror`、`push --signed -o 选项` | 镜像可删除远端独有引用。签名推送需要对端支持 |
| `config --list --show-scope --show-origin` | 查看[配置来源](integration.md)。输出可能包含敏感信息 |
| `config 键 [值]` | 读取或设置用户身份、日志、索引、`protocol.version` 及[换行与路径配置](working-tree.md) |
| `remote [-v]` | 列出远端及地址 |
| `remote add 名称 地址`、`remote get-url [--push] 名称` | 添加远端或显示读取、推送地址 |
| `remote set-url [--add] [--push] 名称 地址` | 修改默认地址或单独设置推送地址 |
| `remote show [-n] 名称`、`remote update [-p] [名称...]` | 查看远端与过期项，或按远端逐个抓取 |
| `remote rename 旧名 新名`、`remote remove 名称` | 迁移或删除本地远端配置、跟踪引用和关联日志 |
| `remote set-branches [--add] 名称 分支...` | 替换或扩展抓取范围 |
| `remote set-head 名称 分支` | 设置默认跟踪分支。用 `-a` 自动查询，`-d` 删除符号引用 |
| `remote prune [--dry-run] 名称` | 预览或清理过期的跟踪引用 |
| `ls-remote [--symref] [--heads] [--tags] [--refs] [远端或地址] [模式...]` | 查询引用。使用 `--exit-code` 时没有匹配项返回 2 |
| `credential fill`、`approve`、`reject`、`capability` | [HTTPS 凭据协议](network.md)，fill 的标准输出可能包含密钥 |
| `fetch [远端 [refspec...]]`、`fetch --all` | 按[引用映射](remotes.md)抓取。支持 `--refmap`、`--append`、`--no-write-fetch-head`、`--atomic` |
| `fetch --prune [--prune-tags] [--dry-run] [远端]` | 清理过期引用，可加 `--tags` 或 `--no-tags` 控制标签抓取 |
| `fetch --deepen 数量`、`fetch --unshallow` | 相对加深或补全。可重新指定绝对深度、日期和排除引用 |
| `pull [--ff-only] [远端 [分支]]` | 抓取后合入当前分支。使用 `--rebase` 或 `--rebase=merges` 改为变基，可加 `--autostash` |
| `push [-u] [--dry-run] [远端 [refspec...]]` | 推送分支或标签，`-u` 记录上游。支持 `--atomic`、`--all`、`--tags` 和 `--force-with-lease` |
| `push --delete 远端 引用...` | 请求删除远端分支或标签 |
| `serve [--port 端口] [--allow-push] [--tls-cert 文件 --tls-key 文件] [--auth]` | 在本机提供单个裸仓库，默认只读。令牌认证要求 TLS |
| `upload-pack`、`receive-pack` | 在标准流中为授权调用方提供指定裸仓库的读取或写入，支持 --advertise-refs 和 --stateless-rpc |

SSH、HTTP(S)、只读 `git://` 与访问控制的用法见[网络指南](network.md)。

## 项目、检索和离线协作

| 命令 | 作用 |
| --- | --- |
| `clone --filter=blob:none --sparse 源 [目录]` | 延后下载文件对象，初次只检出根目录。也可选 `--filter=tree:1`、`--filter=blob:limit=1m`、`--no-checkout`、`--recurse-submodules` |
| `fetch --refetch [--filter 规则 或 --no-filter] [远端]` | 忽略本地已有提交重新请求对象 |
| `promisor list`、`promisor fetch` | 列出或批量取回仍缺少的文件对象 |
| `sparse-checkout init`、`set`、`add`、`list`、`reapply`、`disable` | 管理可见目录。支持 `--no-cone`，锥形模式可用 `--sparse-index` 和 `--no-sparse-index` |
| `submodule add [-b 分支] 地址 [路径]` | 创建子仓库，暂存子模块配置和固定提交 |
| `submodule update --init --recursive` | 初始化并检出指定提交。可用 `--remote`、`--no-fetch`，另有 `status`、`init` 和 `sync` |
| `lfs track 模式`、`untrack`、`ls-files`、`status`、`fsck` | 管理追踪规则、指针和缓存内容 |
| `lfs fetch`、`pull`、`push`、`checkout` | 下载、展开和上传 LFS 文件 |
| `worktree add [-b 分支 或 --detach] 目录 [起点]` | 添加链接工作树。另有 `list`、`remove`、`lock`、`unlock` 和 `prune` |
| `lfs lock 路径`、`lfs locks [--verify] [--json]`、`lfs unlock 路径` | 申请、检查和释放文件锁，支持 `--remote` 和按 `--id` 解锁 |
| `lfs migrate info`、`import`、`export` | [先预览再迁移](projects.md)。`--include="*.bin"` 选路径，`--include-ref=refs/heads/main` 选分支 |
| `stash push [-u] [-k] [-m 消息] [-- 路径...]` | 储藏指定路径。省略路径时处理整个工作区。用 `list`、`show`、`apply`、`pop`、`drop`、`clear` 管理记录 |
| `clean -n [-d] [-x 或 -X] [-- 路径...]` | 预览清理范围。换成 `-f` 会实际删除文件 |
| `grep [-invlFc] [--cached] 模式 [修订] [-- 路径...]` | 按内容搜索，支持 `-w`、`-I`、`--untracked` 和 `-q` |
| `blame [-L 开始,结束] [修订] -- 文件` | 追踪各行的作者和来源，可选 `--line-porcelain` |
| `bisect start [坏提交 [好提交...]]` | 用 `good`、`bad`、`skip` 逐步定位或 `run` 自动执行测试，`log` 和 `visualize` 查看进度，`reset` 退出 |
| `archive [-o 文件] [--format 格式] [--prefix 前缀] 修订 [路径...]` | 导出 tar、tar.gz 或 zip |
| `bundle create 文件 --all` | 生成离线传输包。也支持命名引用或增量范围，可用 `list-heads`、`verify`、`unbundle` 检查或导入 |

完整工作流和适用条件见[多仓库、大文件和常用开发命令](projects.md)。

使用 `revfloe stash push -p -- src` 逐块选择，默认保留暂存区。可用 `--no-keep-index` 改变此行为。分块模式不能和 `-u`、`-a` 合用。

## 工作区与索引

| 命令 | 作用 |
| --- | --- |
| `add 路径...`、`add -A` | 递归暂存路径或整个工作区，-f 可添加忽略文件 |
| `add -p [-- 路径...]`、`add -i` | 逐块选择或从菜单选择文件。`reset -p` 和 `restore --staged -p` 逐块撤回暂存 |
| `add -N 路径`、`add --renormalize .` | 记录添加意向或按当前规则重新暂存跟踪项。`--sparse` 允许处理稀疏范围外的路径 |
| `check-attr 属性... -- 路径...` | 查询[属性](attributes.md)。`-a` 列出所有已指定属性，`--cached` 使用索引，`--source 修订` 使用快照。`--stdin` 从标准输入读路径，`-z` 使用 NUL 分隔 |
| `update-index --split-index`、`--no-split-index` | 切换[拆分索引和独立索引](index-and-staging.md) |
| `update-index --add 路径`、`--remove 路径`、`--refresh` | 添加或移除条目、刷新文件状态。`--replace` 可处理文件和目录互换。也支持 `--cacheinfo` 和 `--index-info` |
| `update-index --show-index-version`、`update-index --index-version 版本` | 查看或设置 2、3、4 版索引 |
| `update-index 选项 路径...` | 修改 `--[no-]skip-worktree`、`--[no-]assume-unchanged`、`--chmod=+x` 或 `--chmod=-x`，详见[暂存区](index-and-staging.md) |
| `rm [-r] [--cached] [-f] 路径...` | 删除跟踪项，--cached 保留磁盘文件 |
| `check-ignore 路径...` | 显示命中忽略规则的路径 |
| `mv 源 目标` | 移动已跟踪的普通文件并更新索引，先暂存文件上的修改 |
| `status --porcelain=v2 --branch -z -uall` | [工具输出](integration.md)，包含分支、各阶段模式、对象 ID 和路径 |
| `status [-s] [-M]` | 显示暂存、未暂存、冲突和未跟踪路径。用 `--no-renames` 分开显示删除和新增 |
| `diff [--cached] [修订] [-- 路径...]` | 默认比较索引和工作区，加 `--cached` 比较 HEAD 和索引。可选 `--name-only`、`--name-status` 或 `--check` |
| `diff [-M百分比] 修订 修订 [-- 路径...]` | 比较两份历史快照，使用 `-M90%` 调整改名阈值 |
| `diff A...B`、`diff A..B` | 前者比较合并基与 B，后者直接比较两端 |
| `diff --stat`、`--shortstat`、`--numstat` | 统计文件及行数。`-C` 检测复制，`--find-copies-harder` 包括未修改的源文件 |
| `diff -U5 --diff-algorithm=histogram` | 支持 myers、minimal、patience、histogram，另有 `--word-diff`、`--color`、`-w`、`--binary`、`--exit-code` 和 `--quiet` |
| `diff --ours -- 路径...` | 比较工作区文件与冲突阶段，也可用 `--base` 或 `--theirs` |
| `commit -am 消息`、`commit [-a] --fixup=提交` | `-a` 同时提交已跟踪文件的修改和删除。`--fixup` 生成供 `rebase -i --autosquash` 使用的修正提交 |
| `commit -m 消息`、`commit --amend [--no-edit]` | 提交暂存快照或改写最近一次提交，用 `--amend -m 消息` 替换说明 |
| `restore --ours -- 路径...` | 还原本方文件。可改用 `--theirs` 选择另一方，或用 `--merge --conflict=diff3` 重建冲突。也支持 `checkout` |
| `restore [--source 修订] [--staged] [--worktree] 路径...` | 恢复选定的暂存项或磁盘文件 |

## 分支与历史

| 命令 | 作用 |
| --- | --- |
| `commit -S -m 消息`、`tag -s -m 消息 标签` | [签署提交和附注标签](integration.md)，`-u` 可为标签指定密钥 |
| `verify-commit 提交`、`verify-tag 标签` | 验证 SSH 或 OpenPGP 签名，可用 `log --show-signature` 查看历史签名 |
| `branch [名称 [起点]]`、`branch -d 名称` | 列出、创建或删除已合并的分支。--show-current 查看当前分支 |
| `branch -m [旧名] 新名`、`branch -D 名称...` | 重命名分支，或跳过合并检查删除指定分支。`-M` 允许替换已有目标，仍保护已检出的分支 |
| `branch -r`、`branch -a`、`branch -rd 远端/分支` | 查看远端跟踪分支、所有分支或删除本地跟踪引用 |
| `branch -u 远端/分支 [本地分支]`、`branch --unset-upstream` | 设置或取消分支上游 |
| `switch 分支`、`switch -c 新分支 [起点]`、`switch --detach 修订` | 切换、创建或分离 HEAD。`switch -` 返回上次检出位置 |
| `checkout 分支`、`checkout -b 新分支 [起点]` | 切换或创建分支 |
| `checkout 修订 空目录` | 导出普通文件快照 |
| `merge [--ff-only] [-m 消息] 修订` | 另支持 `--no-ff`、`--no-commit`、`--allow-unrelated-histories` 和 `-X 选项` |
| `merge -s 策略 分支` | [合并策略](merge-rebase.md)包括 `ort`、`recursive`、`resolve`、`subtree`、`ours` 和 `octopus` |
| `merge one two`、`merge --squash topic` | 合并多个无冲突分支，或只准备压缩后的索引。`-s ours` 保留当前树，`-X ours` 只偏向冲突部分 |
| `rerere [status / remaining / diff / forget 路径 / clear]` | 查看、记录和复用冲突解决，需先配置 `rerere.enabled true` |
| `merge --continue`、`--abort`、`--quit` | 完成合并、还原合并前的状态或仅清除操作记录 |
| `merge-base [--all] 修订 修订` | 查询一个或全部最佳共同祖先 |
| `rebase [-i] [--autosquash] [--onto 起点] 上游` | 重放提交。`--rebase-merges` 保留拓扑，`--exec 命令` 在提交后运行检查，`--autostash` 处理本地修改。可用 `--root` 代替上游，用 `--todo 文件` 载入计划 |
| `rebase --continue`、`--skip`、`--abort`、`--quit` | 继续、跳过冲突提交、还原起始状态或保留当前进度并退出 |
| `rebase --edit-todo`、`rebase --show-current-patch` | 修改待执行的步骤或查看当前原始补丁，见[合并与变基](merge-rebase.md) |
| `reset [模式] [修订]` | 支持 `--soft`、`--mixed`（默认）、`--hard` |
| `tag -d 名称...`、`tag -f 名称 [修订]` | 删除本地标签或替换标签目标。远端保持原样 |
| `tag [名称 [修订]]` | 列出或创建标签，`-a -m 消息` 创建附注标签 |
| `cherry-pick [-n] [-x] [-m 父编号] 提交...` | 按参数顺序挑选提交，范围按从旧到新重放。`-n` 只更新工作区和索引 |
| `revert [-n] [-m 父编号] 提交...` | 反向应用指定提交，范围按从新到旧处理。两种操作都支持 `--continue`、`--skip`、`--abort`、`--quit` |
| `log --oneline --graph --decorate --all` | 查看提交图。支持 `A..B`、`A...B`、`^A`、`--first-parent`、`--reverse`、`--merges`、`--no-merges`、`-n 数量` |
| `log --format=格式 --author 正则 --grep 正则` | 支持 `--since`、`--until`、`--committer`、`--follow -- 文件`、`-S文本`、`-G正则` 和 `-p` |
| `rev-list [--count] [--parents] [--objects] 范围` | 列出提交和对象，`--left-right` 标注两侧，`--cherry-pick` 排除补丁等价的提交 |
| `show [修订[:路径]]`、`show :2:路径` | 查看提交和差异、指定文件或冲突阶段。`-s` 隐藏差异 |

## 审阅历史与外部工具

| 命令 | 用途 |
| --- | --- |
| `describe [--tags] [--long] [--always] [修订]` | 按可达标签描述提交。默认选附注标签，`--tags` 包括轻量标签。`--dirty` 检查当前工作区 |
| `shortlog -sne HEAD` | 按作者显示提交数量、邮箱，并按数量排序 |
| `notes [--ref 名称] add -m 文本 [对象]` | 为对象附加说明，保留原对象 ID。另有 `show`、`list`、`edit`、`append`、`copy`、`remove`、`prune`、`get-ref` |
| `range-diff main..old main..new` | 比较两个补丁系列。`--no-patch` 只显示配对摘要，`=`、`!`、`<`、`>` 分别表示相同、改动、移除、新增 |
| `show-branch [分支...]` | 横向查看分支历史，`--merge-base` 查询共同祖先 |
| `difftool --tool=名称 -- 路径` | 使用已配置的工具比较两侧临时文件，也支持 `-x 命令` |
| `mergetool -t 名称 -- 路径` | 用外部工具解决冲突并暂存结果。参见[如何配置可信命令](attributes.md) |

## 补丁交换

参阅[历史和补丁示例](history-patches.md)。`apply`、`am` 和 `patch-id` 支持从标准输入读取。

| 命令 | 用途 |
| --- | --- |
| `apply [--check] [--index] [补丁...]` | 预检或应用补丁。`--cached` 仅改索引，`-R` 反向应用，`--3way` 在有基版本时尝试合并 |
| `format-patch -1 HEAD`、`format-patch -o 目录 A..B` | 导出一封或一组邮件补丁，`--stdout` 合并输出到标准输出 |
| `am [-3] [邮箱文件...]` | 以原作者导入。暂停后可用 `--show-current-patch`、`--continue`、`--skip`、`--abort`、`--quit` |
| `patch-id [--stable]` | 计算补丁标识，也支持 `--unstable` 和 `--verbatim` |

用 `send-email --dry-run --to reader@example.org 0001-change.patch` 检查邮件内容。实际发送需要指定 `--smtp-server` 或配置 `sendemail.smtpserver`，值为本地 sendmail 兼容程序的绝对路径。收件人来自显式 `--to`、`--cc` 或对应配置。发送前核对地址和正文。

## 引用日志与事务

| 命令 | 用途 |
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
| `commit-graph write --reachable --split --changed-paths` | 创建增量图层和路径 Bloom 过滤器。`--split=replace` 重建单层链 |
| `commit-graph write [--append]`、`commit-graph verify` | 按 `--reachable` 或 `--stdin-commits` 建图，校验父节点、树、时间和代数 |
| `multi-pack-index write [--bitmap]`、`verify`、`repack [--batch-size=16m]`、`expire` | 写入、验证、整合小包或清除冗余包 |
| `bitmap write`、`bitmap verify` | 为单个完整包创建位图，或验证已有的单包和多包位图 |
| `rev-list --use-bitmap-index --count [--objects] HEAD` | 对单个起点加速计数。`--test-bitmap HEAD` 检验目标位图 |
| `refs migrate --ref-format=reftable [--dry-run]` | 原地切换引用存储，指定 `files` 可迁回。迁移前移除链接工作树，详见[仓库格式](large-repositories.md) |
| `pack-refs --all`、`refs optimize`、`refs verify` | 打包文件引用、合并 Reftable 栈或检查引用 |
| `fsmonitor--daemon start`、`status`、`stop`、`run`、`query [2] [令牌]` | 启动、查询和停止文件监控，前台运行或输出变化路径 |
| `maintenance run [--auto] [--task=任务]` | 按需运行维护，可重复选择任务，也可按 `--schedule` 选择任务组合 |
| `maintenance start [--interval=1h]`、`status`、`stop` | 管理仓库内的后台维护进程 |
| `repack [-a] [-d] [-b] [--dry-run]` | 默认只打包新增的松散对象。`-a` 合并普通包，`-d` 清理被替代的副本。`-b` 为全量包写位图。支持 `--window`、`--depth` 和 `--threads` |
| `gc [--auto] [--dry-run] [--aggressive]` | 合并并回收对象。可用 `--no-prune` 保留所有对象或用 `--prune=日期` 指定截止时间 |
| `prune [-n] [-v] [--expire 日期]` | 清理松散对象和重复副本。`-n` 只预览，`-v` 列出过期 ID |
| `pack-objects --stdout` | 从标准输入读取完整对象 ID。`--revs` 按修订选择，`--all` 遍历所有引用。`--delta-base-offset` 生成偏移差分 |
| `index-pack --stdin` | 接收二进制 Pack，验证并在当前仓库发布包和索引 |

[大仓库指南](large-repositories.md)介绍格式选择、索引、并行参数与任务配置。[维护指南](maintenance.md)介绍保留期、文件锁、备份和管道示例。

## 底层对象与引用

| 命令 | 作用 |
| --- | --- |
| `check-ref-format [--branch] 名称` | 验证引用名语法。实际写入还会检查平台路径限制 |
| `for-each-ref [--sort=字段] [--format=格式] [前缀...]` | 输出引用、对象、提交身份和上游字段，可按可达性筛选 |
| `symbolic-ref [--short] HEAD` | 查询符号引用。指定第二个引用名更新目标，`-d` 删除非 HEAD 符号引用 |
| `update-ref 引用 新值 [预期旧值]` | 有旧值时进行比较后更新。`-d` 删除，`--stdin [-z]` 在一次事务中处理多条 create、update、verify 和 delete |
| `name-rev [--name-only] 修订`、`cherry [-v] 上游 [分支]` | 使用引用和父边命名提交，或查找补丁等价提交 |
| `replace 原对象 替代对象` | 设置同类型替代引用。用 `replace -d 原对象` 移除，`--no-replace-objects` 临时读取原始内容 |
| `read-tree 树`、`write-tree` | 替换索引或把当前索引写成树。`read-tree --empty` 清空索引，`-m -u` 同步工作区 |
| `mktree [-z] [--batch]`、`mktag` | 从标准输入校验并创建目录树或附注标签对象 |
| `commit-tree 树 [-p 父提交] [-m 消息]` | 创建提交对象，不移动分支。可多次传入 `-p` 或 `-m` |
| `diff-index [--cached] 树`、`diff-files`、`diff-tree -r A B` | 比较树与索引或工作区、索引与工作区、两棵树，默认输出原始改动记录 |
| `merge-tree --write-tree 左 右` | 写出合并树并报告冲突阶段，不更新工作树或当前分支 |
| `merge-file [-p] 当前 基础 另一侧` | 三方合并文本，`-p` 输出到标准输出，省略时修改第一个文件 |
| `unpack-objects [-n]`、`prune-packed [-n]` | 读取标准输入中的完整 Pack 并展开缺失对象，或清理已验证包中的重复松散对象。先用 `-n` 预演 |
| `fast-export --all --use-done-feature`、`fast-import --done` | 用标记和长度前缀交换历史。显式结束标记可检测截断。导入结束后一次性发布引用 |

使用 `fast-import` 时建议目标为新裸仓库。导入支持常见 blob、commit、reset、tag、M、D、R、C、deleteall、from 和 merge 指令。导出使用完整文件树和复用对象标记。要保留签名提交或非标准对象头，请用 [Bundle](projects.md) 传输原始对象。

## 底层检查

| 命令 | 作用 |
| --- | --- |
| `hash-object [-w] [-t 类型] 文件` | 计算对象 ID，`-w` 保存对象。`--path 名称` 指定属性匹配路径，`--no-filters` 使用原始内容 |
| `cat-file --batch`、`--batch-check`、`--batch-command` | 按行或 NUL 分隔批量读取对象和属性 |
| `cat-file -p/-s/-t 对象` | 查看对象内容、大小或类型 |
| `ls-files [-s] [-v] [-z] [路径...]` | 查看阶段与标志。`-u` 仅列冲突，`--resolve-undo` 查看解决记录，`--eol` 查看换行 |
| `ls-tree [-r] 修订` | 查看目录树 |
| `rev-parse 修订` | 解析 ID，也可通过 --git-dir、--show-toplevel 查询目录，--is-shallow-repository 检查浅仓库，`--show-object-format` 和 `--show-ref-format` 查询存储格式 |
| `show-ref`、`show-ref --verify 完整引用名` | 列出或核对引用。`--exists` 只检查引用本身，缺失时返回 2。`--exclude-existing` 从标准输入筛出尚不存在的引用 |
| `fsck [--full] [--no-reflogs]` | 检查 HEAD、引用、索引和引用日志的可达对象。`--full` 还校验普通松散对象、已索引的 Pack 以及可用的提交图、多包索引和位图 |

会改写文件或历史的命令先阅读[工作流](workflows.md)。
