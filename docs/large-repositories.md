# 大仓库的存储格式与维护

先在工作副本里运行以下命令。前两条查询仓库的对象和引用格式，最后一条查看松散对象数、包数与占用空间。

```sh
revfloe rev-parse --show-object-format
revfloe rev-parse --show-ref-format
revfloe count-objects -vH
```

| 现象 | 建议先试 | 验证 |
| --- | --- | --- |
| 祖先遍历或提交计数慢 | `commit-graph write --reachable` | `commit-graph verify` |
| 对象散布在很多包中 | `multi-pack-index write` | `multi-pack-index verify` |
| 反复统计某个分支的可达对象 | `multi-pack-index write --bitmap` | `rev-list --test-bitmap HEAD` |
| 每次状态检查都要读取大文件 | `fsmonitor--daemon start` | 连续运行 `status -s`，再修改文件并复查 |
| 只需编辑项目的一个子目录 | `sparse-checkout set --cone --sparse-index src` | `ls-files --sparse -s` |
| 日常积累了很多小包 | `maintenance run --task=incremental-repack` | `count-objects -vH` 和 `fsck --full` |

表中的命令均以 `revfloe` 开头。辅助索引可以重建，不能代替仓库备份。在共享工作区运行写入命令前，先等其他 Git 或 Revfloe 写入结束。

## 新仓库如何选择格式

默认使用 SHA-1 和普通引用文件。团队所有工具均支持新格式时，可以在空目录试用两种独立选项。

```sh
revfloe init --git -b main --object-format=sha256 --ref-format=reftable project
revfloe -C project rev-parse --show-object-format
revfloe -C project rev-parse --show-ref-format
```

`clone` 从本地仓库、Bundle 或协议公告取得对象格式。显式的 `--object-format` 可以检查预期格式。推送和抓取不在不同哈希算法间转换对象。引用存储由本地选择，同步双方可以使用不同的引用格式。SHA-256 的 Bundle 使用 v3。

[Reftable](https://git-scm.com/docs/reftable) 把引用、符号引用和引用日志保存在不可变表中。一次事务通过替换 `reftable/tables.list` 一起发布引用和日志。`refs verify` 检查引用及目标对象，`refs optimize` 合并表。普通引用仓库可用 `pack-refs --all` 收拢松散引用。不要手动编辑占位 HEAD 文件，也不要直接改配置来转换已有库。

### 切换引用存储

```sh
revfloe rev-parse --show-ref-format
revfloe refs migrate --ref-format=reftable --dry-run
revfloe refs migrate --ref-format=reftable
revfloe refs verify
```

迁移在主工作树或裸仓库中执行，保留引用、符号引用和引用日志。`--ref-format=files` 可迁回普通引用。迁移前先备份，完成合并和变基，移除链接工作树，停止其他写入。迁移过程中断可按[事务恢复指南](recovery.md)回滚或继续。对象的 SHA-1 或 SHA-256 格式保持不变。

使用 Reftable 时也能用 `worktree add` 添加链接工作树。分支由多个工作树共享，每个工作树保留自己的 HEAD、HEAD 日志和索引。对照 Git 时需要支持 Reftable 的版本。

## 提交图和对象定位

[提交图](https://git-scm.com/docs/gitformat-commit-graph)保存提交与父节点的位置、根树、时间和代数。`merge-base` 和单个起点的 `rev-list --count` 会使用它。`commit-graph write --append --reachable` 复用已有记录并扫描新增历史，最终发布单个文件。也可将每行一个完整提交 ID 传给 `commit-graph write --stdin-commits`。缺失记录会回到对象库查询。

如果经常抓取新历史，可用以下命令建立分层提交图并启用路径查询加速。

```sh
revfloe commit-graph write --reachable --split --changed-paths
revfloe commit-graph verify
revfloe rev-list HEAD -- src/main.go
```

`--split=no-merge` 保留已有图层并追加新层，`--split=replace` 重建为单层链。`--changed-paths` 为相对第一父提交发生变化的路径生成 Bloom 过滤器，`--no-changed-paths` 关闭生成。路径筛选只会用过滤器排除确定没有变化的提交，可能命中的提交仍要查看树。遇到不适用的路径、浅边界或替换对象时回到普通遍历。

[多包索引](https://git-scm.com/docs/gitformat-pack)为同一对象选择一个包和偏移。新增且尚未编入的包仍能查到。`multi-pack-index repack --batch-size=16m` 从小包开始，至少选择两个可合并的普通包。批量大小是目标值。`expire` 只清理已经有经校验副本的冗余包。已有 `.keep`、`.promisor` 或 `.mtimes` 的包受到保护。

## 为可达对象建立位图

以下两组命令任选一组。完整打包需要能够同时保存新旧包的磁盘空间。多包方案要求现有包已经覆盖目标提交及其依赖，必要时先运行 `revfloe repack -d`。

```sh
revfloe repack -adb --threads=4
revfloe bitmap verify
```

```sh
revfloe multi-pack-index write --bitmap
revfloe multi-pack-index verify
revfloe bitmap verify
```

```sh
revfloe rev-list --test-bitmap HEAD
revfloe rev-list --use-bitmap-index --count HEAD
revfloe rev-list --use-bitmap-index --objects --count HEAD
```

第二条统计提交，第三条还包括树与文件对象。[位图](https://git-scm.com/docs/bitmap-format)按实际包内偏移或多包反向索引排列。写入时最多选取 64 个不同的引用尖端。没有对应位图时，普通查询回到对象遍历，`--test-bitmap` 返回错误。校验会根据对象依赖重新计算可达集合，成本高于日常查询。`fsck --full` 也会检查辅助索引。

## 文件监控和并行处理

```sh
revfloe fsmonitor--daemon start
revfloe fsmonitor--daemon status
revfloe status -s
revfloe status -s
revfloe fsmonitor--daemon stop
```

监控按工作树启动。第一次检查记录干净文件，后续检查结合系统事件、文件元数据、索引项和有效属性跳过未变内容。程序仍会扫描目录、检查未跟踪文件。变脏的文件继续核对内容。令牌过期、监控退出或缓存损坏会恢复常规检查。`add`、检出和恢复事务始终独立核实文件。

`fsmonitor--daemon query [2] [令牌]` 输出以 NUL 分隔的新令牌和变更路径。`/` 表示需要完整扫描。Revfloe 有自己的后台进程和缓存，未接管 Git 的守护进程或安装钩子。`core.fsmonitor=false` 可关闭状态检查中的缓存复用。网络文件系统或系统监控额度不足时建议使用普通检查。

```sh
revfloe config checkout.workers 4
revfloe config checkout.thresholdForParallelism 32
revfloe config pack.threads 4
```

工作线程数为 0 时自动选择，自动值最多 8，显式上限 32，设为 1 可串行处理。默认至少 32 个可独立写入的普通文件才并行检出。引用、事务提交点、删除、符号链接和回滚保持有序。`repack`、`pack-objects` 和 `gc` 可用 `--threads` 单次设置压缩并发度。压缩批次按输入字节和任务数限流，差分选择及输出保持顺序。

## 按需执行与后台维护

```sh
revfloe maintenance run --task=loose-objects --task=commit-graph
revfloe maintenance run --auto
revfloe maintenance start --interval=1h
revfloe maintenance status
revfloe maintenance stop
```

默认任务处理松散对象、整合小包、更新提交图。`--auto` 按阈值选择，默认分别为 256 个松散对象、10 个包和 100 个未入图提交。可设置 `maintenance.loose-objects.auto`、`maintenance.incremental-repack.auto` 和 `maintenance.commit-graph.auto`，0 表示关闭该任务的阈值触发。开启 `maintenance.auto=true` 后，成功的提交和抓取也会尝试执行。手动任务还可选择 `multi-pack-index`、`pack-refs` 和 `gc`。后台默认任务不会按保留期清除不可达对象。

`maintenance start` 默认每小时检查一次，首次检查在启动后进行。最近一次检查结果保存在元数据目录的 `revfloe-maintenance.last`。进程只服务当前仓库，重启系统后需要重新启动。`maintenance run --schedule=hourly` 只更新提交图，`daily` 另处理松散对象，`weekly` 再加小包合并和引用整理。它们是一次性任务组合，不会注册系统定时任务。

[已知边界](limitations.md) · [维护安全与恢复](maintenance.md) · [基准测试](complexity.md)
