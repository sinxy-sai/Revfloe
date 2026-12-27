# 与 Git 互操作

Revfloe 用 Go 直接读写 SHA-1 和 SHA-256 仓库。Git 网络协议由 Go 实现。SSH 连接使用 OpenSSH，HTTPS 可调用用户配置的凭据助手。测试会调用独立的 Git 程序核对双方看到的数据。

项目测试会在临时仓库交替使用两个程序。另有一套[Git 官方脚本回归](git-regression.md)，记录每个脚本的退出状态、运行限制与复现方法。请结合实际使用的命令和选项判断兼容范围。

## 选择仓库目录

| 当前情况 | 做法 |
| --- | --- |
| 已有普通 Git 仓库 | 进入工作区，运行 `revfloe status` |
| 新仓库需要两套命令直接使用 | `revfloe init --git -b main demo` 或 `revfloe clone --git 源 demo` |
| 使用默认 `.revfloe` | 在根目录执行 `git --git-dir=.revfloe --work-tree=. log --oneline` |
| 创建本地共享仓库 | `revfloe init --bare -b main central.git` 后分别克隆 |

Revfloe 发现工作区时沿父目录查找 `.revfloe` 和 `.git`。应避免在同一工作区混用两个元数据目录。默认目录在 Git 的忽略规则里没有特殊地位，若用 Git 暂存请优先选 `--git` 仓库。

## 已经测试的互通范围

| 环节 | 验证 |
| --- | --- |
| 对象与引用 | 组合测试 SHA-1、SHA-256 和 files、Reftable。比较 Git 的提交 ID、树、标签、引用日志及 `git fsck --strict` |
| [提交图](https://git-scm.com/docs/gitformat-commit-graph) | 双方交替建图并验证，覆盖分层图、路径 Bloom 过滤器、多父提交和时间倒序 |
| [位图与多包索引](large-repositories.md) | 交叉验证单包及多包位图，比较可达对象计数，校验增量合包结果 |
| [引用日志](https://git-scm.com/docs/git-reflog) | 交替使用 Git 与 Revfloe 写入，核对 `HEAD@{1}`、分支选择器及格式化输出 |
| [索引格式](https://git-scm.com/docs/gitformat-index) | DIRC v2、v3、v4，拆分索引读写与共享基文件复用、稀疏目录保留、冲突阶段与解决记录、两种哈希尾校验 |
| [索引标志](https://git-scm.com/docs/git-update-index) | 双向验证跳过工作区、假定未修改、添加意向、可执行位 |
| [历史与补丁](history-patches.md) | 将 `rev-list` 计数、补丁 ID、部分暂存和邮件导入结果树与 Git 对照。可交换 Git 二进制补丁 |
| [合并与变基](merge-rebase.md) | 对照 Git 的改名结果、冲突索引阶段和文本标记，比较跨改名变基的最终树。变基进度由发起操作的程序管理 |
| [属性和转换](attributes.md) | 核对 `git check-attr`、`git ls-files --eol`、`git hash-object` 以及检出后的文件字节 |
| [打包对象](https://git-scm.com/docs/gitformat-pack) | 双方轮流打包和检验，覆盖 v2 包索引、偏移和 ID 差分、薄包补齐和 cruft 时间戳 |
| [Smart HTTP](https://git-scm.com/docs/gitprotocol-http) | Revfloe 客户端访问 Git 的上传和接收服务，Git 客户端访问 Revfloe 本机服务 |
| [签名与钩子](integration.md) | SSH 与 OpenPGP 双向提交和标签验证，拒绝未授权的 SSH 签名，提交、切换、合并和推送钩子 |
| [配置与工具输出](integration.md) | 分层配置、条件包含、备用索引、状态 v2、NUL 记录、批量对象与引用格式 |
| [底层命令](commands.md) | Git 与 Revfloe 双向交换历史流，校验树、提交、标签和引用 ID |
| [推送](remotes.md) | 镜像、多个推送地址、推送选项、Git 客户端和服务端的 SSH 推送证书 |
| [传输协商](https://git-scm.com/docs/gitprotocol-pack) | v0、v1 引用公告、want/have、side-band-64k、分支与标签的原子推送、删除和逐条状态回报 |
| [协议 v2](https://git-scm.com/docs/gitprotocol-v2) | ls-refs、unborn、symrefs、peel、fetch、wait-for-done、want-ref、object-info、Bundle URI 和 Packfile URI |
| [引用映射与远端管理](remotes.md) | 用 Git 读取跟踪配置、符号引用和打包引用，核对改名、筛选、标签与清理 |
| [分支、提交和审阅](commands.md) | 检查改名后的上游和日志、强制删除保护、`commit -a` 钩子回滚、`describe`、`shortlog`、`notes` 与 `range-diff` |
| [引用迁移](large-repositories.md) | 对照 files 与 Reftable 往返迁移、工作树独立的 HEAD 日志，并在进程中断后验证继续与回滚 |
| [部分克隆](projects.md) | Git 和 Revfloe 分别作为服务端，经 v0、v1、v2 过滤文件对象并按需获取，另测本地 `tree:0` 至 `tree:2` 的延迟获取、浅仓库和稀疏检出 |
| [子模块与链接工作树](projects.md) | 交叉读取提交记录、gitfile 和共享分支，保护工作树独立的 HEAD 及索引 |
| [Git LFS](projects.md) | 对照原生 git-lfs 的指针与对象校验，验证本地仓库、HTTP Batch 下载、上传、验证回调和只读限制。另测文件锁、迁移和 SSH 双向传输 |
| [日常开发](projects.md) | 两端交替保存和恢复按路径及按块创建的 stash，对比 grep、blame、稀疏路径标志和符号链接。二分测试使用独立仓库 |
| [离线交换](projects.md) | 原生 Git 验证并克隆 Revfloe 的 v2/v3 bundle，Revfloe 克隆、导入和验证 Git 的 bundle |
| [浅克隆](remotes.md) | 与 Git 客户端及服务端双向验证深度、加深、补全、时间和排除引用，比较提交计数与边界 |
| [SSH 与标准流](network.md) | Revfloe 客户端与 Git 上传、接收进程互通，Git 客户端直接调用 Revfloe 服务命令 |
| [HTTPS 认证](network.md) | Basic、Bearer、凭据助手、按路径隔离、无权限拒绝、重试与证书校验 |

`revfloe fsck` 检查引用、HEAD、索引和引用日志指向的可达对象。`--no-reflogs` 可跳过日志。加 `--full` 会逐个校验普通松散对象、包内容和包索引，包括不可达对象的存储完整性。语义检查范围与 `git fsck --strict` 有差异。参阅[对象库维护指南](maintenance.md)。

`revfloe-txn` 是 Revfloe 的本地恢复数据。原生 Git 不会解释这份清单。若 Revfloe 报告中断，请先按[恢复指南](recovery.md)处理，再用 Git 修改工作区。

## 远端地址与认证

支持本地路径、`file://`、`ssh://`、scp 风格地址、Smart HTTP(S) 和只读 `git://`。HTTP 明文连接不发送认证信息。读取优先协商 v2，推送使用 receive-pack 和明确的状态回报。配置示例、凭据管理与本机服务权限见[网络指南](network.md)。

更多边界见[当前限制](limitations.md)。
