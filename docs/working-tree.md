# 工作区状态与忽略规则

![状态比较模型](diagrams/status-model.svg)

`revfloe status --short` 每行前两列表示两个比较结果。第一列比较 HEAD 与索引，第二列比较索引与工作区。

| 输出 | 含义 |
| --- | --- |
| `A  file` | 新文件已暂存 |
| ` M file` | 工作区有未暂存的修改 |
| `MM file` | 文件已暂存，随后又修改 |
| `D  file` | 删除已暂存 |
| `R  old -> new` | 已暂存的[文件改名](merge-rebase.md) |
| `?? file` | 未跟踪文件 |
| ` A file` | 已登记添加意向，文件内容尚未暂存 |
| `UU file`、`AA file`、`UD file` | 双方修改、双方新增、对方删除等合并冲突 |

## 忽略规则

规则来自元数据目录的 `info/exclude` 和各级工作目录下的 `.gitignore`。支持常见通配符、目录尾斜杠、根路径和 `!` 反选。递归双星、转义和全局排除规则与 Git 仍有差异。用 `revfloe check-ignore 文件路径` 检查单个路径。

扫描跳过 `.revfloe`、`.git` 和嵌套仓库。已跟踪文件即使命中规则，也会继续参与状态比较。

## 跨平台路径

索引保存 UTF-8 路径，目录分隔符使用 `/`。程序拒绝路径穿越、反斜杠、冒号、换行、元数据目录别名和指向工作区外的父级链接。检查快照时逐级核对目录拼写，避免两个不同路径指向同一文件，或一个路径同时被当作文件和目录。

| 配置 | 行为 |
| --- | --- |
| `core.ignoreCase` | 按大小写折叠匹配并保留原始索引拼写。Windows 强制执行，默认 Linux 区分大小写 |
| `core.precomposeUnicode` | 按 NFC 比较路径，新暂存项使用组合形式。macOS 默认开启 |
| `core.protectNTFS` | 拒绝设备名、尾部空格或点、控制字符和 Windows 不允许的字符。Windows 强制执行 |
| `core.protectHFS` | 拦截含不可见字符的危险目录名。元数据别名在所有平台都被拦截 |
| `core.fileMode` | 关闭时沿用索引中的可执行位。可用 `update-index --chmod=+x` 显式修改 |

例如，在区分大小写的 Linux 仓库中，`Docs/a` 和 `docs/b` 可以共存。在大小写折叠的工作区中，程序会报告目录名冲突。需要共享时，请先在能区分两者的文件系统上统一拼写。

## 内容比较

`status` 和 `diff` 在比较前应用暂存方向的转换。用 `revfloe ls-files --eol` 分别查看索引和磁盘内容。Windows 可读取 Git for Windows 的系统级 `core.autocrlf`。未开启转换且缺少适用属性时，LF 与 CRLF 会被视为不同的字节。详见[文件属性、换行和编码](attributes.md)。
