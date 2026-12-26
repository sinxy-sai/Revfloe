# 代码架构

`cmd/revfloe` 是命令入口。实现位于 `internal/vcs`，通过一个 Go 包共享仓库、索引、快照和对象类型。字符集转换和 Unicode 规范化用到 `golang.org/x/text`，构建产物是独立的可执行文件。

| 文件 | 负责的行为 |
| --- | --- |
| [main.go](../cmd/revfloe/main.go)、[cli.go](../internal/vcs/cli.go) | 参数、帮助、命令分发、输出与退出状态 |
| [configuration.go](../internal/vcs/configuration.go)、[environment.go](../internal/vcs/environment.go) | 配置来源、条件包含、别名、环境和单次命令覆盖 |
| [signing.go](../internal/vcs/signing.go)、[hooks.go](../internal/vcs/hooks.go) | 签名载荷、外部工具和钩子调用 |
| [plumbing.go](../internal/vcs/plumbing.go)、[ref_commands.go](../internal/vcs/ref_commands.go)、[diff_commands.go](../internal/vcs/diff_commands.go) | 对象、引用、比较和合并命令 |
| [machine.go](../internal/vcs/machine.go)、[fast_stream.go](../internal/vcs/fast_stream.go)、[send_email.go](../internal/vcs/send_email.go) | 工具输出、历史导入导出、邮件预演与投递 |
| [protocol_extensions.go](../internal/vcs/protocol_extensions.go)、[push_certificate.go](../internal/vcs/push_certificate.go) | v2 协商、URI 验证与接收证书 |
| [repo.go](../internal/vcs/repo.go) | 仓库发现、配置、引用、路径和锁文件 |
| [object.go](../internal/vcs/object.go) | 对象序列化、树、提交、对象 ID 与修订解析 |
| [index.go](../internal/vcs/index.go) | 解析与写入 Git 索引，检查阶段和校验和 |
| [index_cmd.go](../internal/vcs/index_cmd.go)、[split_index.go](../internal/vcs/split_index.go)、[resolve_undo.go](../internal/vcs/resolve_undo.go) | 索引命令、共享条目与冲突解决记录 |
| [attributes.go](../internal/vcs/attributes.go)、[convert.go](../internal/vcs/convert.go) | 属性优先级、文本识别、换行、标识符及字符编码 |
| [paths.go](../internal/vcs/paths.go)、[sparse.go](../internal/vcs/sparse.go) | 路径等价性、文件系统规则和稀疏路径选择 |
| [worktree.go](../internal/vcs/worktree.go)、[submodule.go](../internal/vcs/submodule.go) | 共享对象与引用、独立工作树、gitfile、子模块配置和固定提交 |
| [partial.go](../internal/vcs/partial.go) | 过滤条件、承诺对象识别、批量按需获取、服务端检查可达性 |
| [lfs.go](../internal/vcs/lfs.go)、[lfs_transfer.go](../internal/vcs/lfs_transfer.go)、[lfs_server.go](../internal/vcs/lfs_server.go) | 指针编解码、对象缓存、Batch 客户端及本机读写服务 |
| [stash.go](../internal/vcs/stash.go)、[bisect.go](../internal/vcs/bisect.go)、[search.go](../internal/vcs/search.go) | 储藏、清理、回归二分、内容检索和逐行追溯 |
| [archive.go](../internal/vcs/archive.go)、[bundle.go](../internal/vcs/bundle.go) | 快照归档、离线仓库生成、验证与导入 |
| [work.go](../internal/vcs/work.go) | 暂存、移除、忽略规则、状态及差异 |
| [history.go](../internal/vcs/history.go)、[undo.go](../internal/vcs/undo.go) | 提交图、检出、合并流程、恢复和重置 |
| [walk.go](../internal/vcs/walk.go)、[history_output.go](../internal/vcs/history_output.go) | 修订范围、提交筛选、格式化和图形输出 |
| [edits.go](../internal/vcs/edits.go)、[add_patch.go](../internal/vcs/add_patch.go) | 差异算法、上下文分块和交互式索引更新 |
| [patch_parse.go](../internal/vcs/patch_parse.go)、[patch_apply.go](../internal/vcs/patch_apply.go)、[patch_binary.go](../internal/vcs/patch_binary.go) | 文本与二进制补丁解析、校验、反向应用和三方合并 |
| [mail_patch.go](../internal/vcs/mail_patch.go)、[sequence.go](../internal/vcs/sequence.go) | 邮件导入导出、补丁 ID、挑选和撤销序列 |
| [merge_many.go](../internal/vcs/merge_many.go)、[rerere.go](../internal/vcs/rerere.go) | 目录移动、多分支合并和冲突解决复用 |
| [rename.go](../internal/vcs/rename.go)、[merge.go](../internal/vcs/merge.go) | 文件改名、递归合并基、路径对齐和三方合并 |
| [lines.go](../internal/vcs/lines.go)、[conflict.go](../internal/vcs/conflict.go) | 文本编辑区间、冲突标记、索引版本选择和重建 |
| [rebase.go](../internal/vcs/rebase.go)、[rebase_state.go](../internal/vcs/rebase_state.go)、[todo.go](../internal/vcs/todo.go)、[rebase_driver.go](../internal/vcs/rebase_driver.go) | 交互式变基、重放计划、编辑器、暂停和恢复 |
| [reflog.go](../internal/vcs/reflog.go)、[reflog_cmd.go](../internal/vcs/reflog_cmd.go) | 引用更新、日志读写、时间选择和清理 |
| [transaction.go](../internal/vcs/transaction.go)、[journal.go](../internal/vcs/journal.go) | 记录变更前后的状态、持久化清单、校验、恢复和清理 |
| [guard_windows.go](../internal/vcs/guard_windows.go)、[guard_unix.go](../internal/vcs/guard_unix.go) | 平台文件锁和重命名持久化 |
| [pack.go](../internal/vcs/pack.go)、[pack_index.go](../internal/vcs/pack_index.go) | 对象定位、索引读写、差分还原、有容量上限的缓存和校验 |
| [pack_write.go](../internal/vcs/pack_write.go)、[pack_receive.go](../internal/vcs/pack_receive.go)、[pack_install.go](../internal/vcs/pack_install.go) | 流式生成、接收、薄包补齐、临时文件与发布 |
| [hash_format.go](../internal/vcs/hash_format.go)、[sparse_index.go](../internal/vcs/sparse_index.go) | 仓库级哈希算法、稀疏目录和缓存树 |
| [reftable.go](../internal/vcs/reftable.go)、[reftable_write.go](../internal/vcs/reftable_write.go) | 引用与日志表的读写、压缩、合并和事务发布 |
| [chunks.go](../internal/vcs/chunks.go)、[commit_graph.go](../internal/vcs/commit_graph.go)、[midx.go](../internal/vcs/midx.go) | 通用分块校验、提交图和多包对象定位 |
| [bitmap.go](../internal/vcs/bitmap.go) | 包内位置映射、EWAH 编解码和可达性验证 |
| [monitor.go](../internal/vcs/monitor.go)、[service.go](../internal/vcs/service.go)、[tasks.go](../internal/vcs/tasks.go) | 文件事件、状态缓存、后台服务和维护计划 |
| [parallel.go](../internal/vcs/parallel.go) | 压缩与检出共享的并发执行逻辑 |
| [pack_cmd.go](../internal/vcs/pack_cmd.go)、[maintenance.go](../internal/vcs/maintenance.go) | 对象库命令、增量与全量打包、预演和清理 |
| [object_inventory.go](../internal/vcs/object_inventory.go)、[cruft.go](../internal/vcs/cruft.go) | 对象清单、可达性起点、维护保护和不可达对象时间戳 |
| [remote.go](../internal/vcs/remote.go)、[remote_admin.go](../internal/vcs/remote_admin.go) | 本地传输、克隆、远端配置、默认分支和上游 |
| [refspec.go](../internal/vcs/refspec.go)、[fetch.go](../internal/vcs/fetch.go) | 引用匹配、抓取计划、清理和打包引用删除 |
| [push.go](../internal/vcs/push.go) | 推送计划、租约、批量接收和本地跟踪状态 |
| [shallow.go](../internal/vcs/shallow.go) | 浅边界计算、加深、协议协商和差量对象选择 |
| [endpoint.go](../internal/vcs/endpoint.go)、[ls_remote.go](../internal/vcs/ls_remote.go) | 远端地址、默认分支、引用和附注标签 |
| [protocol.go](../internal/vcs/protocol.go)、[framing.go](../internal/vcs/framing.go) | Git v0 至 v2 协商、分包、多路复用和状态检查 |
| [stream.go](../internal/vcs/stream.go)、[http.go](../internal/vcs/http.go) | SSH 与 git:// 连接、Smart HTTP 请求和重试 |
| [credential.go](../internal/vcs/credential.go)、[service_auth.go](../internal/vcs/service_auth.go) | 凭据助手、认证和服务端权限 |
| [server.go](../internal/vcs/server.go)、[server_v2.go](../internal/vcs/server_v2.go)、[stdio.go](../internal/vcs/stdio.go) | 回环服务、标准流、引用公告、上传和接收 |

## 三条执行路径

**创建提交。** `add` 将磁盘内容按文件属性转换后保存为 blob 并写入索引。`commit` 从索引重建树，写 commit，随后将分支、HEAD 对应的日志和合并状态变动交给同一事务。

**更新工作区。** 分支切换、快进和重放先准备目标快照。`transition` 核对索引及磁盘，`applyFiles` 根据目标属性转换文件并准备备份，最后执行索引与引用更新。写入错误触发回滚，进程退出后可通过 [recover](recovery.md) 完成或撤回同一份清单。

**同步仓库。** `fetch` 解析远端引用，选择本地缺少的目标，按传输方式复制对象或解包。验证后将远端跟踪引用、过期清理、浅边界和抓取记录纳入同一笔本地事务。`pull` 进一步合并到当前分支。

[算法](algorithms.md) · [数据格式](data-formats.md) · [测试](testing.md)
