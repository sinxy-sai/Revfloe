# 命令参考

`revfloe [-C 目录] 命令 [参数]`。使用 `--` 分隔选项和以短横线开头的文件名。`revfloe <命令> --help` 显示该命令的用法。失败时程序将错误写到标准错误流并返回非零退出码。

## 仓库与协作

| 命令 | 作用 |
| --- | --- |
| `init [-b 分支] [目录]` | 创建工作仓库。`--git` 使用 .git，`--bare` 创建裸仓库 |
| `clone [--git] [-b 分支] 源 [目录]` | 获取历史并检出指定分支，设置 origin |
| `config 键 [值]` | 读取或设置本仓库的 user.name、user.email、core.autocrlf |
| `remote [-v]` | 列出远端及地址 |
| `remote add 名称 地址`、`remote get-url 名称` | 添加远端或显示其地址 |
| `fetch [远端]` | 下载对象并更新远端跟踪引用 |
| `pull [--ff-only] [远端 [分支]]` | 获取后合并，指定 --ff-only 时拒绝分叉 |
| `push [-u] [远端 [分支]]` | 推送同名分支。-u 记录上游 |
| `serve [--port 端口] [--allow-push]` | 在本机通过 HTTP 提供单个裸仓库，默认只读 |

## 工作区与索引

| 命令 | 作用 |
| --- | --- |
| `add 路径...`、`add -A` | 递归暂存路径或整个工作区，-f 可添加忽略文件 |
| `rm [-r] [--cached] [-f] 路径...` | 删除跟踪项，--cached 保留磁盘文件 |
| `check-ignore 路径...` | 显示命中忽略规则的路径 |
| `status [-s]` | 显示暂存、未暂存、冲突和未跟踪路径 |
| `diff [--cached] [--name-only]` | 默认比较索引和磁盘，--cached 比较 HEAD 和索引 |
| `commit -m 消息` | 用暂存快照生成提交 |
| `restore [--source 修订] [--staged] [--worktree] 路径...` | 恢复选定的暂存项或磁盘文件 |

## 分支与历史

| 命令 | 作用 |
| --- | --- |
| `branch [名称 [起点]]`、`branch -d 名称` | 列出、创建或删除已合并的松散分支。--show-current 查看当前分支 |
| `switch 分支`、`switch -c 新分支 [起点]`、`switch --detach 修订` | 切换、创建或分离 HEAD |
| `checkout 分支`、`checkout -b 新分支 [起点]` | 切换或创建分支 |
| `checkout 修订 空目录` | 导出普通文件快照 |
| `merge [--ff-only] [-m 消息] 修订`、`merge --abort` | 合并或取消由 Revfloe 发起的冲突合并 |
| `merge-base 修订 修订` | 查询唯一的最佳共同祖先 |
| `rebase 上游`、`cherry-pick 提交` | 重放线性历史或单个提交 |
| `reset [模式] [修订]` | 支持 --soft、--mixed（默认）、--hard |
| `revert 提交` | 创建一次反向提交 |
| `tag [名称 [修订]]` | 列出或创建标签，-a -m 消息创建附注标签 |
| `log [--oneline] [-n 数量] [修订]` | 遍历提交图 |
| `show [修订[:路径]]` | 输出原始对象内容 |

## 底层检查

| 命令 | 作用 |
| --- | --- |
| `hash-object [-w] [-t 类型] 文件` | 计算对象 ID，-w 保存对象 |
| `cat-file -p/-s/-t 对象` | 查看对象内容、大小或类型 |
| `ls-files [-s]`、`ls-tree [-r] 修订` | 查看索引条目或目录树 |
| `rev-parse 修订` | 解析 ID，也可通过 --git-dir、--show-toplevel 查询目录 |
| `show-ref` | 列出引用和目标 ID |
| `fsck` | 从 HEAD、引用和索引检查可达对象 |

会改写文件或历史的命令先阅读[工作流](workflows.md)。
