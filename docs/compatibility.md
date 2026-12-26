# 与 Git 互操作

Revfloe 用 Go 直接读写 SHA-1 仓库。可执行文件不启动 Git 子进程。测试会调用独立的 Git 程序核对双方看到的数据。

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
| 对象与引用 | 对比 Git 的提交 ID、树、附注标签及 `git fsck --strict` |
| [引用日志](https://git-scm.com/docs/git-reflog) | 交替使用 Git 与 Revfloe 写入，核对 `HEAD@{1}`、分支选择器及格式化输出 |
| [索引格式](https://git-scm.com/docs/gitformat-index) | DIRC v2、v3、v4，拆分和稀疏索引展开，冲突阶段与解决记录，SHA-1 尾校验 |
| [索引标志](https://git-scm.com/docs/git-update-index) | 双向验证跳过工作区、假定未修改、添加意向、可执行位 |
| [属性和转换](attributes.md) | 核对 `git check-attr`、`git ls-files --eol`、`git hash-object` 以及检出后的文件字节 |
| [打包对象](https://git-scm.com/docs/gitformat-pack) | 双方轮流打包和检验，覆盖 v2 包索引、偏移和 ID 差分、薄包补齐和 cruft 时间戳 |
| [Smart HTTP](https://git-scm.com/docs/gitprotocol-http) | Revfloe 客户端访问 Git 的上传和接收服务，Git 客户端访问 Revfloe 本机服务 |
| [传输协商](https://git-scm.com/docs/gitprotocol-pack) | v0 引用公告、want/have、pack、单分支推送和状态回报 |

`revfloe fsck` 检查引用、HEAD、索引和引用日志指向的可达对象。`--no-reflogs` 可跳过日志。加 `--full` 会逐个校验普通松散对象、包内容和包索引，包括不可达对象的存储完整性。语义检查范围与 `git fsck --strict` 有差异。参阅[对象库维护指南](maintenance.md)。

`revfloe-txn` 是 Revfloe 的本地恢复数据。原生 Git 不会解释这份清单。若 Revfloe 报告中断，请先按[恢复指南](recovery.md)处理，再用 Git 修改工作区。

## 远端地址与认证

远端可填写本地路径、`file://`、`http://` 或 `https://`。网络端需提供 Smart HTTP。网络环境需要代理时，可给当前进程设置 `HTTPS_PROXY` 或 `HTTP_PROXY`。地址应为最终仓库地址，不接受其中嵌入用户名、令牌、查询参数或片段，不跟随重定向。

HTTPS Basic 认证读取进程环境变量 `REVFLOE_HTTP_HOST`、`REVFLOE_HTTP_USER`、`REVFLOE_HTTP_PASSWORD`。HOST 必须与地址中的主机和显式端口完全匹配。程序只在 HTTPS 请求中使用这些值。不要把令牌写入仓库、命令示例或提交记录。本机回环测试使用无认证 HTTP。

更多边界见[当前限制](limitations.md)。
