# 引用与修订表达式

`HEAD` 的常见内容为 `ref: refs/heads/main`。当前分支文件再指向一个提交。分离时 `HEAD` 直接保存提交 ID。程序同时读取松散引用和 `packed-refs`，同名的松散引用优先。

| 表达式 | 含义 |
| --- | --- |
| `HEAD`、`main`、`origin/main` | 当前提交、本地分支、远端跟踪分支 |
| `refs/heads/main`、`refs/tags/v1` | 明确指定引用空间 |
| `HEAD~2` | 沿第一父提交回溯两次 |
| `HEAD^2` | 当前合并提交的第二个父提交 |
| `origin/HEAD`、`origin` | 本地记录的远端默认分支。简写会先查找同名标签和本地分支 |
| `@{u}`、`topic@{upstream}` | 当前分支或指定分支按抓取规则映射后的上游 |
| `FETCH_HEAD` | 最近一次抓取写入的第一个目标 |
| `ORIG_HEAD` | 最近一次移动提交的重置、合并或变基保存的历史位置 |
| `MERGE_HEAD`、`REBASE_HEAD` | 正在合入的提交、变基暂停时正在处理的原提交 |
| `:notes.txt`、`:1:notes.txt`、`:2:notes.txt`、`:3:notes.txt` | 索引中的暂存版本或冲突的祖先、本方、另一方版本。使用仓库根目录下的相对路径 |
| `HEAD:docs/intro.md` | 供 `show`、`cat-file` 查询提交中的文件 |

`revfloe rev-parse` 也能解析完整 ID 或至少四位的唯一十六进制前缀。匹配不唯一时应提供更多字符。同名标签和分支建议使用完整引用路径。

`HEAD@{1}` 按引用移动顺序查找，`HEAD~1` 沿提交的第一父边查找。一次切换分支也会改变 HEAD 日志，两者可能返回不同的提交。可用 `revfloe reflog` 检查序号。详见[找回提交与恢复事务](recovery.md)。

## 更新约束

创建分支要求对应引用尚不存在。提交和快进会在锁内核对旧 ID。`branch -d` 只删除当前历史已包含的其他分支，也能处理打包引用。

`tag v1` 创建轻量标签，`tag -a v1 -m "Release"` 创建附注对象和引用。`fetch` 默认跟随指向所取历史的标签。用 `--tags` 显式获取全部标签，或用 `--no-tags` 关闭自动跟随。`push origin tag v1` 只推送该标签。详见[引用映射和清理](remotes.md)。
