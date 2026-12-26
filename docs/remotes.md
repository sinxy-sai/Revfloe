# 远端管理、refspec 与浅仓库

本地分支 `main`、本地的远端跟踪引用 `origin/main` 和服务器上的分支 `refs/heads/main` 各自独立。先用 `ls-remote` 查看服务器现在公布的引用，再用 `fetch` 更新本地记录。需要把修改合入正在使用的分支时，再选择 `merge`、`rebase` 或 `pull`。

## 查看和维护远端

```sh
revfloe remote -v
revfloe remote show origin
revfloe ls-remote --symref origin
revfloe ls-remote --heads --exit-code origin 'release/*'
revfloe branch -r
```

`remote show -n origin` 只查看本地记录。在线查询时，`new` 表示尚未跟踪，`stale` 表示对应分支已经消失。`ls-remote` 可用完整引用或以路径组件开头的后缀匹配，`--exit-code` 在无匹配时返回 2。

| 目的 | 示例 |
| --- | --- |
| 添加远端，只跟踪指定分支 | `revfloe remote add -t main -t next team ../central.git` |
| 扩大跟踪范围 | `revfloe remote set-branches --add team 'release/*'` |
| 替换抓取规则 | `revfloe remote set-branches team main next` |
| 更新所有已配置的远端 | `revfloe fetch --all` |
| 只更新选定的远端 | `revfloe remote update team origin` |
| 查询远端默认分支并调整本地符号引用 | `revfloe remote set-head team -a` |
| 指向已抓取的其他分支 | `revfloe remote set-head team next` |
| 删除本地的默认分支符号引用 | `revfloe remote set-head team -d` |
| 修改远端名 | `revfloe remote rename team upstream` |
| 移除本地的远端配置及对应跟踪引用 | `revfloe remote remove upstream` |

`set-branches` 更新配置后还要运行 `fetch`。缩小范围时，原规则跟踪、现规则未覆盖的引用会保留。改名会同步处理标准命名空间下的松散与打包引用、分支上游及跟踪日志。删除远端不会删除服务器上的仓库或本地开发分支。自定义到其他命名空间的目标不会随远端移除。

## 选择抓取目标

refspec 用 `来源:目标` 描述引用映射。抓取时左侧在远端，右侧在本地。推送时方向相反。带通配符的参数请加引号，避免终端先展开文件名。

```sh
revfloe fetch origin main
revfloe fetch origin 'refs/heads/next:refs/remotes/origin/preview'
revfloe fetch origin '+refs/heads/release/*:refs/remotes/origin/release/*' '^refs/heads/release/wip'
revfloe rev-parse FETCH_HEAD
```

- 只写来源会将结果记入 `FETCH_HEAD`，并按远端已配置的规则更新匹配的跟踪引用。可用 `--refmap=` 禁用本次附带映射，或用 `--refmap=+refs/heads/*:refs/remotes/test/*` 临时指定目标。
- 映射两边各允许一个 `*`。以 `^` 开头的规则只写来源，排除匹配的抓取目标。多条规则把不同来源写入同一个目标时，整个批次会失败。
- 前缀 `+` 允许该映射的非快进更新。默认抓取配置将远端分支映射到 `refs/remotes/<名称>/*`。直接抓到本地分支时会检查快进，当前检出的分支受保护。
- `--append` 追加到 `FETCH_HEAD`，`--no-write-fetch-head` 保留原文件。单个远端的一次抓取将跟踪引用、清理、日志、浅边界和抓取记录一起提交。`fetch --all` 逐个远端独立提交。
- 默认跟随所取历史中的标签，`--tags` 显式请求全部标签，`--no-tags` 禁用自动跟随。`revfloe fetch origin tag v1` 单独获取标签。

查看或修改持久规则时，注意不带 `--add` 的写入会替换这个键原有的全部值。

```sh
revfloe config --get-all remote.origin.fetch
revfloe config remote.origin.fetch '+refs/heads/*:refs/remotes/origin/*'
revfloe config --add remote.origin.fetch '^refs/heads/experimental/*'
revfloe fetch --dry-run origin
```

## 清理过期引用

| 命令 | 影响范围 |
| --- | --- |
| `revfloe remote prune -n origin` | 在线列出本地过期项，保留现有状态 |
| `revfloe remote prune origin` | 仅清理对应的本地跟踪引用和日志 |
| `revfloe fetch --prune origin` | 抓取并同时清理过期项 |
| `revfloe branch -rd origin/legacy` | 删除指定的本地跟踪引用。远端分支还在时，下次抓取可以重建 |
| `revfloe push --delete origin legacy` | 请求服务器删除远端分支，会影响其他使用者 |
| `revfloe gc --dry-run` | 预览[对象回收](maintenance.md) |

清理按映射的**目标范围**反查来源。排除规则、仍有对应来源的目标和符号引用会保留。永久启用可用 `revfloe config fetch.prune true`，单个远端可用 `revfloe config remote.origin.prune true`。临时关闭用 `--no-prune`。

**标签属于所有远端共享的本地命名空间。** 普通 `--prune` 和 `--prune --tags` 会保留本地独有的标签。显式映射标签或同时指定 `--prune --prune-tags` 会将这些标签纳入清理，可能删除本地创建的标签以及从其他远端取得的标签。先执行 `revfloe fetch --dry-run --prune --prune-tags origin`，确认清单后再决定是否执行。

## 推送与上游

```sh
revfloe push --dry-run origin HEAD:review
revfloe push -u origin HEAD:review
revfloe rev-parse '@{u}'
revfloe push --atomic origin main:main topic:review-topic
revfloe push origin tag v1
```

`-u` 将本地分支关联到实际的远端目标。也可以用 `revfloe branch -u origin/review` 设置上游，用 `revfloe branch --unset-upstream` 取消。省略推送映射时，优先读取 `remote.<名称>.push`，其次使用当前分支在该远端配置的上游，否则使用同名分支。`--all` 推送所有本地分支，`--tags` 推送所有标签。

多目标网络推送要求对端提供 `atomic`。每个目标都要收到成功回报才更新本地跟踪记录。服务器确认之后如果本地写入失败，先用 `ls-remote` 检查，再执行 `fetch` 刷新。预演只能检查本地计划和公开的引用，服务端权限、钩子和并发更新仍可能导致实际推送被拒绝。

默认阻止非快进推送和覆盖已有标签。确需重写自己维护的分支时，先核对对端 ID。`--force-with-lease=refs/heads/review:<预期旧ID>` 只在旧值吻合时允许改写。省略旧值时使用本地跟踪引用，后台抓取可能改变这个值。`+` 和 `--force` 会放宽客户端快进检查，不提供相同的旧值保护。服务端仍可拒绝请求。

Revfloe 网络接收端默认拒绝非快进和删除。管理自己的裸仓库时，管理员可分别设置 `receive.denyNonFastForwards` 与 `receive.denyDeletes`。即使允许删除，Revfloe 仍会保护默认分支。权限和网络连接见[网络指南](network.md)。

## 镜像、多地址和推送证书

```sh
revfloe clone --mirror ../source.git mirror.git
revfloe -C mirror.git remote add backup ../backup.git
revfloe -C mirror.git push --mirror --dry-run backup
revfloe remote set-url --add --push origin ../primary.git
revfloe remote set-url --add --push origin ../secondary.git
revfloe remote get-url --push --all origin
```

`clone --mirror` 创建裸仓库并将公开的 `refs/*` 映射到同名引用。只需要裸分支副本时用 `clone --bare`。**镜像推送可以强制更新引用并删除目标独有的引用。** 镜像克隆会设置 `remote.origin.mirror=true`，向该远端推送时默认采用镜像语义。先核对目标与预演结果。

设置一个或多个 `pushurl` 后只向这些地址推送。每个地址独立协商和更新，失败会停止后面的地址并报告进度。不同地址之间无法做原子提交。常规推送可直接指定 `main:refs/review/topic`。服务端可用 `transfer.hideRefs`、`uploadpack.hideRefs`、`receive.hideRefs` 约束可见范围。内部状态命名空间和远端跟踪的符号 HEAD 受保护。

配置好[签名程序](integration.md)后，使用 `push --signed -o ci.skip origin main` 对本次更新签名。签名推送与签名提交是独立操作。`--signed=if-asked` 只在对端通告能力时签名。多次指定 `-o` 或 `--push-option` 会按顺序传给接收钩子，可读取 `GIT_PUSH_OPTION_COUNT` 和 `GIT_PUSH_OPTION_0` 等变量。

接收端设置私有的 `receive.certNonceSeed` 后发布签名挑战。不要把种子放进版本库。Revfloe 的 `receive.requireSignedPush=true` 要求提供证书，启用前先配置种子、验证密钥和签名者策略。服务器将证书与引用命令和选项逐项核对，再交给签名程序验证。钩子可读取 `GIT_PUSH_CERT`、`GIT_PUSH_CERT_STATUS` 和 `GIT_PUSH_CERT_NONCE_STATUS`。服务责任方仍需配置访问控制。参考 [Git 传输协议](https://git-scm.com/docs/gitprotocol-pack)。

## 只取一部分历史

```sh
revfloe clone --git --depth 1 -b main https://github.com/sinxy-sai/Revfloe.git demo
revfloe -C demo rev-parse --is-shallow-repository
revfloe -C demo fetch --deepen 2
revfloe -C demo log --oneline
revfloe -C demo fetch --unshallow
revfloe -C demo fsck --full
```

`--depth` 从远端分支尖端重新计算深度，可能缩短可见历史。`--deepen` 从当前浅边界继续向前取指定层数。合并历史每一层可能包含多个提交。`--unshallow` 请求补全已选择的历史，其他分支有独立边界或源仓库本身较浅时仍可能保留浅状态。用 `rev-parse --is-shallow-repository` 确认。完整历史不会自动扩大最初选择的分支范围。

- 指定深度、日期或排除引用时，默认只跟踪选中的分支。加 `--no-single-branch` 可抓取所有分支。完整克隆也可用 `--single-branch`。按标签克隆会分离 HEAD。
- `--shallow-since=2025-01-01T00:00:00Z` 按提交者时间筛选。`--shallow-exclude=refs/tags/v1` 排除该标签及其祖先，可重复指定。两者可以组合，不能和数值深度混用。
- 浅克隆同样支持本地路径。已有仓库从浅源获取新边界时，使用 `fetch --update-shallow` 明确接受这项改变。
- 元数据目录中的 `shallow` 文件保存边界提交 ID。提交对象仍保留原始父 ID，历史命令和对象检查在边界停下。缺少共同祖先、无法判断快进或需要改写边界提交时，先加深或补全历史。不要手动删除边界文件。
- 事务中断时先按[恢复指南](recovery.md)操作。回滚会恢复原来的引用和边界，已传入的不可变对象可能留在对象库中。

对照 Git 的[抓取与清理](https://git-scm.com/docs/git-fetch)、[远端设置](https://git-scm.com/docs/git-remote)及[推送与租约](https://git-scm.com/docs/git-push)时，还请留意 Revfloe 的[当前限制](limitations.md)。

[命令参考](commands.md) · [文档目录](index.md)
