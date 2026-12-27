# 多仓库、大文件和常用开发命令

示例使用 `--git` 初始化的 SHA-1 仓库，便于和原生 Git 交替操作。命令都在仓库根目录运行。例中的分支、目录和远端名称可以按项目修改。

## 少下载历史文件，少检出目录

如果只需要修改 Revfloe 的 Go 代码，可以按下面的顺序操作。

```sh
revfloe clone --git --filter=blob:none --sparse https://github.com/sinxy-sai/Revfloe.git revfloe-small
cd revfloe-small
revfloe sparse-checkout set cmd internal
revfloe sparse-checkout list
revfloe promisor list
revfloe sparse-checkout add docs
revfloe sparse-checkout disable
```

| 选择 | 影响 |
| --- | --- |
| `--depth=10` | 限制拿到的提交历史，见[浅仓库](remotes.md) |
| `--filter=tree:0` | 延后下载树和文件。`tree:1` 保留根树，`tree:2` 再保留一层子树。搭配 `--no-checkout` 可避免立即取回工作树所需的对象 |
| `--filter=blob:none` | 先拿提交和树，检出或查看内容时请求所需的文件对象 |
| `--filter=blob:limit=1m` | 初始传输省略大小达到 1 MiB 的文件对象，也接受字节数和 k、m、g 后缀 |
| `--sparse` | 初次只检出根目录文件。锥形规则还会保留选中目录各级祖先中的文件 |
| `--no-checkout` 或 `-n` | 先建立引用，暂不写出工作区和索引内容 |

过滤与稀疏检出可以组合使用。仅设置过滤时，首次完整检出仍要取回当前版本的所有文件。远端必须支持请求的过滤能力。支持本地路径、SSH、Smart HTTP 和支持过滤的 Git 协议服务。服务端会检查单独请求的树或文件对象是否能从公开引用到达。

`promisor list` 列出当前已知缺失的树或文件对象。取回上层树后可能发现更多对象。准备离线前可用 `promisor fetch` 补齐。`fetch --refetch --no-filter origin` 对选定的远端重新请求完整对象，并清除后续抓取使用的过滤条件。已有的 `.promisor` 标记会保留。设置 `GIT_NO_LAZY_FETCH=1` 后，读取缺失内容会失败。损坏的本地对象、缺失的提交和未被承诺提供的对象仍会报错。

`sparse-checkout init` 初始化选择，`set` 替换范围，`add` 扩展，`reapply` 重用规则。`--stdin` 每行读取一个目录或模式。锥形目录是默认方式，`--no-cone` 接受常见的包含和排除模式。规则切换会保护本地改动，配置写入各工作树自己的 `config.worktree`。当前索引仍保存各个文件及其 `skip-worktree` 标志。

## 固定子模块版本

```sh
revfloe submodule add -b main ../shared deps/shared
revfloe commit -m "Pin shared dependency"
revfloe submodule status
revfloe submodule update --remote deps/shared
revfloe diff
revfloe add deps/shared
revfloe commit -m "Update shared dependency"
```

主仓库提交 `.gitmodules` 和模式为 `160000` 的 gitlink。子模块的文件和提交由子仓库保存。`update` 默认检出父仓库记录的提交，`--remote` 改用远端分支。先将子仓库提交推送到协作者可访问的位置，再发布父仓库更新。

克隆时可加 `--recurse-submodules`。已克隆的仓库可执行 `revfloe submodule update --init --recursive`，远端调整了地址时先运行 `revfloe submodule sync --recursive`。仅使用本地已有对象时可加 `--no-fetch`。`status` 的前缀 `-` 表示未初始化，`+` 表示检出的提交与记录不一致，`U` 表示未解决的冲突。

递归更新前请检查项目中的子模块地址。相对地址根据上游位置解析。网络仓库声明的本地文件地址会被拒绝。递归深度最多 16 层。Revfloe 新建子模块使用内嵌的 `.git` 目录，也能打开 Git 在父仓库 `modules` 下建立的子模块。父仓库切换版本后，显式运行 `submodule update` 可以同步工作副本。

## 用 LFS 追踪大型二进制文件

```sh
revfloe lfs track "*.dat"
revfloe add .gitattributes assets/sample.dat
revfloe commit -m "Track sample with LFS"
revfloe lfs ls-files
revfloe lfs fsck
revfloe push origin main
```

`lfs track` 更新根目录的 `.gitattributes`，需要一起提交。`lfs untrack "*.dat"` 移除对应规则。修改规则不会改写历史，已跟踪路径需要再执行 `add`。普通 Git 对象中保存 [LFS v1 指针](https://github.com/git-lfs/git-lfs/blob/main/docs/spec.md)，内容缓存在元数据目录的 `lfs/objects`。空文件保持为空。暂存和传输时按流处理数据并验证 SHA-256 和长度。检出时事务备份和展开后的内容仍会占用内存。

- `push` 先上传需要的 LFS 对象。上传失败会阻止 Git 引用更新。已完成的对象传输可以复用。
- `clone`、`pull` 和切换版本会尝试展开指针。设置 `GIT_LFS_SKIP_SMUDGE=1` 可先保留指针。
- `lfs fetch origin` 只下载，`lfs checkout` 使用缓存替换指针，`lfs pull origin` 合并这两步。已有手工修改会保留。
- `lfs push origin main` 可单独上传。`fetch`、`push` 和 `fsck` 的 `--all` 会遍历本地引用可达的历史，可能需要较长时间。
- 支持本地仓库、[HTTP Batch API 的 basic 传输](https://github.com/git-lfs/git-lfs/blob/main/docs/api/batch.md)和 [Git LFS 纯 SSH 传输](https://github.com/git-lfs/git-lfs/blob/main/docs/proposals/ssh_adapter.md)。SSH 对端需要提供 `git-lfs-transfer`。可由已授权的 SSH 服务将指定裸仓库的请求路由至 `revfloe lfs-transfer 仓库路径 upload` 或 `download`。访问控制由该服务负责。
- 远端仅支持 HTTPS LFS 时，可用 `revfloe config lfs.url https://example.org/team/repo.git/info/lfs` 指定地址。本机 HTTP 服务默认只读，启用 `--allow-push` 后允许上传，鉴权沿用[服务配置](network.md)。

### 协调二进制文件编辑

在开始修改前申请[文件锁](https://github.com/git-lfs/git-lfs/blob/main/docs/api/locking.md)。下列命令使用默认远端，也可以指定 `--remote=origin`。提交并推送文件后再解锁。

```sh
revfloe lfs lock artwork.bin
revfloe lfs locks --verify --json
revfloe lfs unlock artwork.bin
```

同一路径已有锁时，重复申请会失败。锁用于协作提示，客户端不会阻止所有未持锁的写入。内置 HTTP 和 SSH 服务使用同一个服务身份。多用户部署需要上层认证和授权。SSH 对端需要声明 `locking` 能力。

### 迁移已有历史

先备份引用和 LFS 缓存，确认工作区干净、历史完整。以下两步都只预览。

```sh
revfloe lfs migrate info --include="*.bin"
revfloe lfs migrate import --include="*.bin" --dry-run
```

确认后去掉 `--dry-run` 才会改写历史。`import` 将文件换成指针，`export` 展开指针。默认处理当前分支可达的历史，`--include-ref=refs/heads/main` 可指定分支，`--everything` 选择本地分支和标签。提交 ID 会改变，迁移前应与协作者约定同步方式。签名提交、嵌套标签和签名标签会阻止改写。预览统计不会执行写入阶段的全部校验。

## 多工作树和符号链接

```sh
revfloe worktree add -b review ../review main
revfloe worktree list --porcelain
revfloe -C ../review status
revfloe worktree lock --reason "offline disk" ../review
revfloe worktree unlock ../review
revfloe worktree remove ../review
revfloe worktree prune --dry-run
```

新工作树共享对象库、引用和分支日志，单独保存 HEAD、索引、HEAD 日志及操作状态。用 `worktree add --detach ../inspection HEAD` 可以只检查提交。不能在两个工作树同时检出同一分支。删除前需提交或保存改动，并移走未跟踪文件。`prune` 清理目录已消失且没有锁的登记信息，先预演再决定是否执行。

符号链接在索引和树中使用模式 `120000`。暂存和回滚记录链接目标字符串，不会通过链接改写目标。Windows 默认使用包含链接目标的普通文件，系统已允许创建符号链接时可设置 `revfloe config core.symlinks true` 再检出。其他系统默认创建链接。

## 保存现场和清理文件

```sh
revfloe stash push -u -m "before review"
revfloe stash list
revfloe stash show -p 'stash@{0}'
revfloe stash pop --index
revfloe clean -nd
```

`revfloe stash push -- src/main.go` 只保存指定路径。`revfloe stash push -p -- src` 会逐块询问，输入 `y` 选中、`n` 跳过、`s` 拆分可再分的块。分块模式默认保留暂存区，可用 `--no-keep-index` 取消。二进制文件按整份处理。

`stash push` 保存工作区和索引，`-u` 包含未跟踪文件，`-a` 进一步包含忽略文件，`-k` 保留已暂存改动。`apply` 保留储藏记录，`pop` 仅在应用成功后删除记录，`--index` 恢复暂存状态。冲突会保留冲突阶段和原有储藏。`drop` 删除一项，`clear` 删除全部记录。储藏通过 `refs/stash`、引用日志和多父提交与 Git 互通。

**清理未跟踪文件前请先预演。** `clean -n` 列出拟删除文件，`-d` 包含未跟踪目录中的文件。`-x` 同时清理被忽略的文件，`-X` 仅清理被忽略的文件。核对输出后再改用 `-f`。嵌套仓库会跳过。清理结果无法通过提交历史找回。

## 搜索、追踪修改和定位回归

```sh
revfloe grep -in "checkout" -- internal
revfloe grep --cached -F "func main"
revfloe grep -n "func main" HEAD -- cmd
revfloe blame -L 1,15 HEAD -- cmd/revfloe/main.go
```

`grep` 可搜索工作区、暂存区和历史版本，支持 Go 正则表达式及固定字符串。没有匹配时返回 1。`blame` 逐行沿提交父边回溯，利用文件改名和行差异寻找来源。指定 `--line-porcelain` 输出每行的提交、原始行号和作者信息。大段重复内容与复杂合并的归属可能与 Git 不同。

下面假定当前版本存在问题，`v1.0` 已确认正常。先提交或储藏本地修改。

```sh
revfloe bisect start HEAD v1.0
revfloe bisect run go test ./...
revfloe bisect log
revfloe bisect reset
```

也可逐步执行 `bisect good`、`bad` 或 `skip`。`visualize` 列出候选提交。`--no-checkout` 保持原工作区，需自行检查程序列出的提交。`run` 直接执行指定程序，0 表示正常，125 跳过该提交，其余 1 至 127 表示出错。请只对可信代码运行测试。二分状态由 Revfloe 管理。

## 归档和离线传输

```sh
revfloe archive --prefix=project/ -o release.zip HEAD
revfloe archive --format=tar.gz -o source.tar.gz HEAD cmd internal
revfloe bundle create project.bundle --all
revfloe bundle verify project.bundle
revfloe bundle list-heads project.bundle
revfloe clone --git project.bundle copy
revfloe bundle create changes.bundle v1.0..main
```

`archive` 输出 TAR、压缩 TAR 或 ZIP，遵循 `export-ignore`，保留可执行位及符号链接信息。`bundle` 在 SHA-1 仓库默认使用 v2，也能用 `--version=3`。SHA-256 仓库使用 v3。增量包需要接收仓库已具备前置提交。`unbundle` 导入对象并列出引用，不移动现有分支。输出文件须使用新路径。两种格式都不包含独立存储的 LFS 内容或子仓库历史。

更多细节见[命令参考](commands.md)、[兼容范围](compatibility.md)和[已知限制](limitations.md)。
