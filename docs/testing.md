# 测试方法

在仓库根目录运行测试。完整的 Reftable 互操作需使用支持 `git init --ref-format=reftable` 的 Git。其余用例建议使用 Git 2.44 或更高版本，需支持稀疏索引和 `builtin_objectmode`。PATH 中的 Git 应能执行 `git init -b`、`git upload-pack` 和 `git receive-pack`。缺少 Git 时，依赖 Git 的测试会跳过，使用 `-v` 查看详情。

```sh
go test -count=1 -v ./...
go test -cover ./internal/vcs
go vet ./...
```

| 测试文件 | 主要验证项 |
| --- | --- |
| [vcs_test.go](../internal/vcs/vcs_test.go) | Git 树和索引对照、Windows 路径、工作区保护、冲突阶段、双副本同步、gc 后克隆 |
| [format_compat_test.go](../internal/vcs/format_compat_test.go)、[format_transfer_test.go](../internal/vcs/format_transfer_test.go) | 双哈希、双引用格式、Git 交替提交、稀疏目录、Bundle、网络传输与并行压缩结果 |
| [accelerator_test.go](../internal/vcs/accelerator_test.go)、[bitmap_test.go](../internal/vcs/bitmap_test.go) | Git 交叉校验提交图、多包索引、位图及损坏回退 |
| [service_test.go](../internal/vcs/service_test.go) | 临时仓库内启动和停止监控与维护服务，同时间戳写入、令牌失效和自动合包 |
| [scale_test.go](../internal/vcs/scale_test.go) | 2,200 个引用的多块 Reftable、三父提交、锁冲突及[查询基准](complexity.md) |
| [index_compat_test.go](../internal/vcs/index_compat_test.go) | Git v2 至 v4、标志、拆分和稀疏索引、损坏数据、冲突重建 |
| [attributes_test.go](../internal/vcs/attributes_test.go) | 规则优先级、换行、编码、对象 ID、工作区与索引字节、失败时保留索引 |
| [paths_test.go](../internal/vcs/paths_test.go) | NTFS 设备名、目录别名、大小写与 Unicode 规范化、父目录保护 |
| [undo_test.go](../internal/vcs/undo_test.go) | 路径恢复、重置失败回滚、撤销和重放、换行及配置、远端默认分支 |
| [lines_test.go](../internal/vcs/lines_test.go) | 三方文本编辑及取消合并时保留无关文件 |
| [merge_compat_test.go](../internal/vcs/merge_compat_test.go) | 文件改名、局部冲突与重建、可执行位、递归合并基、Git 对照与变基结果树 |
| [history_tools_test.go](../internal/vcs/history_tools_test.go) | 范围、作者与内容检索，四种差异算法的随机往返，Git 双向二进制补丁和邮件互操作 |
| [history_more_test.go](../internal/vcs/history_more_test.go) | 按块暂存和撤回、等价补丁、显式拓扑计划、拉取变基和自动储藏 |
| [replay_tools_test.go](../internal/vcs/replay_tools_test.go) | 多提交操作的暂停与恢复、多头合并、目录移动、Git 双向冲突缓存和命令失败恢复 |
| [rebase_test.go](../internal/vcs/rebase_test.go) | 连续冲突、跳过与中止、事务恢复、并发移动分支、交互计划、编辑器和自动折叠 |
| [refspec_test.go](../internal/vcs/refspec_test.go) | 通配与排除映射、临时映射、上游、远端改名、打包引用和标签清理、租约与原子推送 |
| [shallow_test.go](../internal/vcs/shallow_test.go) | 与 Git 双向克隆、缩短、加深、补全、日期和排除、浅源、标签、垃圾回收和事务中断 |
| [network_test.go](../internal/vcs/network_test.go) | OpenSSH 参数、原生 Git 双向标准流、只读 git://、v0 至 v2、推送失败、异常分包 |
| [credential_test.go](../internal/vcs/credential_test.go) | TLS、读写权限、Basic 与 Bearer、助手读写与路径隔离、401 重试和重定向保护 |
| [transport_test.go](../internal/vcs/transport_test.go) | Git 作为 HTTP 服务端、无 Git 运行、损坏的对象、索引和差分 |
| [pack_stream_test.go](../internal/vcs/pack_stream_test.go) | 513 MiB 展开数据、增量传输、前向引用、薄包、截断、校验和及大偏移 |
| [maintenance_test.go](../internal/vcs/maintenance_test.go) | 跨工具打包、保护根、保留期、锁、损坏拒绝、发布重试及 cruft 时间 |
| [pack_bench_test.go](../internal/vcs/pack_bench_test.go) | 全对象与差分写入、无关数据、接收、冷读取和重复读取 |
| [server_test.go](../internal/vcs/server_test.go) | Git 作为客户端，访问 Revfloe 回环服务并测试拒绝写入 |
| [reflog_test.go](../internal/vcs/reflog_test.go) | 与 Git 双向核对日志、日期定位、过期、删除、裸仓库策略和远端同步 |
| [transaction_test.go](../internal/vcs/transaction_test.go) | 子进程退出、二次中断、锁归属、备份损坏、外部编辑、多个引用和空文件 |

## 验证签名、工具和协议

```sh
go test -count=1 -v ./internal/vcs -run 'Test(SigningInterop|LayeredConfig|ConditionalConfig|CommitAndRemoteHooks|HookCheckout|IDEAndEnvironment|GitPlumbing|MachineInterop|GitLoosePack|ImportExportGit|MirrorAndMultiplePush|PushCertificates|GitReceivesSignedPush|V2Extensions)'
```

签名用例在临时目录生成 SSH 密钥和允许签名者列表。OpenPGP 用例在 Unix 上使用独立的 GnuPG 主目录和临时代理。Windows 跳过该子用例。签名推送测试同时覆盖 Git 作为发送端和接收端。URI 用例通过本地 HTTP 服务模拟数据截断、重试和错误校验值。邮件测试只检查 `--dry-run` 输出。

机器输出对照包括带 NUL 的状态、重命名、冲突、对象批处理、树、差异和引用字段。流式迁移对照检查双向导入后的引用 ID 并运行独立 Git 的 `fsck --strict`。

## 对照 Git 官方测试数据

将 `REVFLOE_GIT_TEST_DIR` 指向 Git 源码的 `t` 目录，例如在 Unix 下执行以下命令。

```sh
REVFLOE_GIT_TEST_DIR=/path/to/git/t go test -count=1 -v ./internal/vcs -run '^TestUpstreamRefVectors$'
```

[测试适配器](../internal/vcs/upstream_test.go)只读取 [Git v2.44.0 的 t1402](https://github.com/git/git/blob/v2.44.0/t/t1402-check-ref-format.sh) 中声明的引用名、选项、有效性和规范化期望，不执行上游 Shell 脚本。该版本有 94 条可提取用例。输出包含执行条数，失败时会列出原始用例和结果。没有设置路径时仅跳过上游数据测试。依赖切换分支的场景由本地测试另行对照。这个基准不能代表整个 Git 测试套件的通过率。

### 运行官方脚本

[Git 上游回归说明](git-regression.md)给出了全量和指定脚本两种运行方式。脚本入口是 [scripts/test-git-upstream.sh](../scripts/test-git-upstream.sh)，使用独立的已构建 Git 源码树。其退出状态与 Go 测试分开记录。

### 本轮重点回归

```sh
go test -count=1 -v ./internal/vcs -run 'Test(LocalEditing|AutoStage|SelectiveStash|RefOperation|UpstreamRef|RefPredicates|ReviewCommands|ToolsAndFilters)'
go test -count=1 -v ./internal/vcs -run 'Test(RefMigration|LinkedTables|GitLinkedTable|WriteSplit|GraphChain|LFS|DepthFilter|ConflictedVirtualBase|SubtreeStrategy)'
```

[进程中断测试](../internal/vcs/migrate_refs_test.go)在分支改名以及引用迁移写入清单和配置后强制退出子进程，分别验证回滚和继续。它能覆盖中途退出，物理断电后的落盘保证还取决于文件系统。

## 验证项目和日常命令

```sh
go test ./internal/vcs -run 'Test(Project|Partial|LFS|Utility|Exchange|IndexRecheck)' -count=1 -v
```

[项目互操作测试](../internal/vcs/projects_test.go)使用临时的工作树、子模块和部分克隆，覆盖 SSH 子进程和 HTTP 服务。若本机安装了 git-lfs，还会核对实际指针、缓存和从 Revfloe 服务下载的内容。未获得符号链接权限的平台会验证链接文本回退模式。

[日常命令测试](../internal/vcs/utilities_test.go)覆盖储藏、清理、本地改动保护、手动和自动二分、跨改名追溯、搜索、归档读取，以及 Git bundle 双向传输和损坏检查。

## 单独验证工作区兼容性

```sh
go test ./internal/vcs -run 'Test(Index|GitSplit|GitSparse|ResolveUndo|Attribute|TextAndBinary|Normalization|CoreLine|WorkingTree|PortablePath|ParentProtection|PlatformPaths)' -v -count=1
```

在 Windows 和 Linux 各跑一遍。两端使用各自的临时文件系统。测试在 Windows 上检查大小写别名，在 Linux 上同时创建大小写不同的路径。若 Windows 账户没有创建符号链接的权限，父目录链接检查可在 Linux 上执行。

## 单独验证历史和补丁

```sh
go test ./internal/vcs -run 'Test(History|Diff|Patch|ApplyAndAM|Sequence|Octopus|Squash|Rerere|PullRebase|DefaultMetadata)' -count=1 -v
```

互操作用例需要系统 Git。测试在临时仓库内进行，将补丁交给另一套程序处理，再比较索引、提交图和树 ID。随机差异用例使用固定种子，可复现同一组编辑。

## 单独验证合并与变基

```sh
go test ./internal/vcs -run 'Test(Rename|Merge|TextGroups|ReviewOneResolution|ResolveUndo|Rebase|InteractiveRebase|Replay|AbortKeeps)' -count=1 -v
```

测试在临时仓库创建分叉，比较 Git 与 Revfloe 的改名、冲突阶段和跨改名重放后的树。编辑器测试通过子进程改写临时计划和提交说明。恢复用例在写入变基进度或索引后中断，分别验证回滚和继续。

## 单独验证 Pack 和清理

```sh
go test ./internal/vcs -run 'Test(Pack|IncrementalPack|Maintenance|GC|Repack|Cruft)' -count=1 -v
```

大流测试使用管道逐个生成 513 个 1 MiB 的对象。`-short` 可以跳过此项。测试模拟发布中断，核对旧副本依然可读，随后重试并用 Git 验证。基准执行方式与测量结果见[性能说明](complexity.md)。

## 单独验证恢复

```sh
go test ./internal/vcs -run 'TestCrash|TestRecovery|TestForeignLocks|TestFetchAllOrNothing|TestReflog' -v -count=1
```

测试子进程在指定的写入节点直接退出，跳过程序的正常清理。父进程重新打开临时仓库，比较文件字节、索引、引用和日志。该测试验证程序中断，不模拟硬盘断电。

## 单独验证远端与浅仓库

```sh
go test ./internal/vcs -run 'Test(Refspec|TrackingAndTag|RemoteAdmin|Shallow|FetchAllOrNothing|SmartHTTP)' -v -count=1
```

在隔离的仓库中用 Git 打包引用，核对删除后没有旧值重新出现。批量推送测试覆盖外部锁、陈旧租约、服务端拒绝和多引用回报。浅仓库测试将 Git 的 `rev-list --count`、`rev-parse --is-shallow-repository` 与 Revfloe 的日志和边界状态对照，并执行双方的对象校验。

## 单独排查协议

```sh
go test ./internal/vcs -run 'Test(SSH|GitTransport|GitUsesRevfloeServices|SmartHTTP|RevfloeServer|ProtocolFailures|V2Stateless|SeparatePushURL|HTTP|Credential|GitCredential)' -v -count=1
```

测试启动临时监听端口，不需要访问公网或配置 GitHub 凭据。SSH 测试将当前测试程序作为 OpenSSH 替身，由它启动本机 Git 对端，用以覆盖参数、环境、协议流和退出状态。该测试不验证加密握手。TLS 服务使用临时 CA，故意拒绝未受信任证书时会有一条握手失败日志。Git 凭据测试把合成数据保存在临时用户目录的专用文件里。测试仓库用独立临时目录和示例作者身份创建。通过验证时，可比较两端 `rev-parse HEAD` 的结果、检查工作区文件字节并运行 Git 严格校验。
