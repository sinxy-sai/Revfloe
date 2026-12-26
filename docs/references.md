# 引用与修订表达式

`HEAD` 的常见内容为 `ref: refs/heads/main`。当前分支文件再指向一个提交。分离时 `HEAD` 直接保存提交 ID。程序同时读取松散引用和 `packed-refs`，同名的松散引用优先。

| 表达式 | 含义 |
| --- | --- |
| `HEAD`、`main`、`origin/main` | 当前提交、本地分支、远端跟踪分支 |
| `refs/heads/main`、`refs/tags/v1` | 明确指定引用空间 |
| `HEAD~2` | 沿第一父提交回溯两次 |
| `HEAD^2` | 当前合并提交的第二个父提交 |
| `ORIG_HEAD` | 最近一次重置或变基保存的历史位置 |
| `HEAD:docs/intro.md` | 供 `show`、`cat-file` 查询提交中的文件 |

`revfloe rev-parse` 也能解析完整 ID 或至少四位的唯一十六进制前缀。匹配不唯一时应提供更多字符。同名标签和分支建议使用完整引用路径。

## 更新约束

创建分支要求对应引用尚不存在。提交和快进会在锁内核对旧 ID。`branch -d` 只删除当前历史已包含的其他松散分支。

`tag v1` 创建轻量标签，`tag -a v1 -m "Release"` 创建附注对象和引用。`fetch` 也会获取远端新增标签，不会覆盖同名本地标签。当前 `push` 只推送分支。
