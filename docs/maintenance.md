# Pack、增量打包与垃圾回收

日常提交会生成松散对象。同步或维护后，多个对象可以存放在同一个 `.pack` 中。相邻的相似版本可以共享内容，`.idx` 按对象 ID 定位它们。打包前后原有提交的 ID 保持一致。

## 先检查，再选择操作

在仓库根目录执行以下只读命令。

```sh
revfloe count-objects -vH
revfloe verify-pack
revfloe fsck --full
revfloe gc --dry-run
```

`count` 是松散对象数，`in-pack` 是所有包中的条目数，同一对象可能在多个包中出现。`prune-packable` 表示已有打包副本的松散对象数。`size` 和 `size-pack` 按文件字节数统计，后者包括 `.pack` 和 `.idx`。默认使用向上取整的 KiB，`-H` 按大小切换显示单位。实际磁盘占用还受文件系统影响。

| 情况 | 命令 | 影响 |
| --- | --- | --- |
| 刚完成一批提交 | `revfloe repack -d` | 只打包尚未进入包的松散对象，核对后移除重复副本 |
| 小包很多，希望合并 | `revfloe repack -ad` | 合并普通包和松散对象，保留不可达对象 |
| 希望整合对象库，暂不回收历史 | `revfloe gc --no-prune` | 保留所有对象，整理普通包和松散对象 |
| 需要按保留期回收空间 | `revfloe gc --dry-run` | 列出过期对象和计划。确认后可执行 `revfloe gc` |
| 只想检查松散对象 | `revfloe prune -n` | 预览过期松散对象及可去重副本，不重写旧包 |

`repack` 省略 `-d` 会保留旧文件，会暂时占用额外空间。`repack --window=0` 关闭差分搜索。默认窗口为 10 个候选对象，深度上限为 32。`gc --aggressive` 将这两个参数增至 64 和 50，适合有足够时间的离线维护。

## 保留期和保护范围

默认截止时间为两周前。`gc --prune=30.days.ago` 使用 30 天保留期，`prune --expire=2025-01-01` 使用指定日期。`now` 会让现有不可达对象立即具备清理资格。只在确认有备份、没有并发写入且了解影响时使用。清理前可以为需要保留的提交建立分支。

程序从以下位置追踪可达历史。

- 当前 HEAD、分支、标签、远端跟踪引用、其他本地引用和引用日志中的旧值与新值
- 暂存区、冲突阶段、冲突解决记录和稀疏目录树
- [浅仓库](remotes.md)的 `shallow` 边界提交以及这些提交的目录树和文件
- `ORIG_HEAD`、`FETCH_HEAD`、`MERGE_HEAD` 和其他受支持的操作状态
- 受 `.keep` 保护的包，以及保留期内的对象与它们依赖的旧对象

`remote prune` 清理过期跟踪引用和对应日志。`prune` 与 `gc` 按可达性和保留期回收对象。`gc` 不主动过期引用日志。日志保留的提交可以继续找回，详见[恢复指南](recovery.md)。近期不可达对象放入单独的 cruft 包。`.mtimes` 记录每个对象原有的修改时间，重复维护时不会仅因生成新包而延长这些对象的保留期。普通包缺少单独的时间表时，使用包文件的修改时间。

`revfloe gc --auto` 只在显式调用时判断阈值。默认达到 6700 个松散对象或 50 个包时运行。可以通过 `revfloe config gc.auto 数量`、`gc.autoPackLimit` 和 `gc.pruneExpire` 调整。`gc.auto=0` 关闭自动阈值检查，`gc.autoPackLimit=0` 只关闭按包数触发。

## 可选的定期维护

`revfloe maintenance run --auto` 按任务阈值处理松散对象、小包和提交图。`maintenance start` 在本库启动后台进程，`maintenance stop` 停止。使用 `multi-pack-index write --bitmap` 可在保留已有包的情况下生成多包位图。选项和前置条件见[大仓库指南](large-repositories.md)。

## 中断与并发

维护时请暂停其他 Git 和 Revfloe 写入，预留新旧包共存所需的空间。Revfloe 持有仓库写锁，遇到已知的 Git 锁、链接工作树、备用对象库、拆分或损坏的多包索引、未完成的事务时会拒绝相应维护。原生 Git 不使用 Revfloe 的进程锁。

生成的包先写临时文件，校验后按数据、索引顺序发布。清理前再次检查引用、索引可达对象和旧文件状态。中断可能留下旧副本或临时文件。先检查 `revfloe fsck --full` 和 `git fsck --strict`，再重试同一命令。不要按文件名猜测并手工删除包。对象清理不在工作区的 `recover` 回滚范围内。

## 通过管道交换对象

下面的示例适用于支持原始二进制管道的 POSIX shell。`source` 和 `target` 都是已有仓库。第一条把源仓库的引用所能到达的对象送入目标库，目标分支保持原样。第二条演示基于已有提交的增量导入，要求目标库已有 `HEAD~1` 的完整历史。

```sh
revfloe -C source pack-objects --all --stdout | revfloe -C target index-pack --stdin
printf 'HEAD\n^HEAD~1\n' | revfloe -C source pack-objects --revs --stdout | revfloe -C target index-pack --stdin
revfloe -C target verify-pack
```

日常同步请使用 `fetch`、`pull` 或 `push`，它们还会协商已有对象、校验可达性并更新相应引用。关于文件格式和原生命令，可参阅 Git 的 [Pack 格式](https://git-scm.com/docs/gitformat-pack)、[重新打包](https://git-scm.com/docs/git-repack)和[垃圾回收](https://git-scm.com/docs/git-gc)文档。
