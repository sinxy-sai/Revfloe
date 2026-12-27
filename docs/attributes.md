# 文件属性、换行和编码

同一个文件在磁盘上可以使用 CRLF，在仓库中使用 LF。用下面的命令核对两者，先看生效的规则，再看索引和工作区的实际换行。

```sh
revfloe check-attr text eol working-tree-encoding -- scripts/build.bat
revfloe ls-files --eol scripts/build.bat
revfloe hash-object scripts/build.bat
revfloe hash-object --no-filters scripts/build.bat
```

输出中的 `i/lf` 表示索引指向的 blob 使用 LF，`w/crlf` 表示工作区使用 CRLF。`mixed` 表示混用两种换行，`none` 表示没有换行，`-text` 表示检测为二进制。最后一列 `attr/` 显示属性指定的转换。若文件包含 NUL，内容检测和显式 `text` 规则给出的结果可能不同。

## 建立团队规则

把下面的示例保存为仓库根目录的 `.gitattributes`，按实际使用的文件类型取舍。

```gitattributes
* text=auto
*.go text eol=lf
*.bat text eol=crlf
*.png binary
docs/** text eol=lf
"example file.txt" -text
```

| 设置 | 暂存与检出行为 |
| --- | --- |
| `text` | 暂存时将 CRLF 转为 LF。检出时依据 `eol` 或配置选择换行 |
| `text=auto` | 检测 NUL、孤立的 CR 和控制字符。已按 CRLF 保存的文本通常保留原样 |
| `-text` | 保留原始换行 |
| `eol=lf`、`eol=crlf` | 指定检出换行。单独设置时启用文本转换，显式 `-text` 优先 |
| `binary` | 内置宏，展开为 `-diff -merge -text`。发生双向修改时保留冲突阶段，避免把文本标记写入二进制内容 |
| `merge=union` | 把冲突区两侧的文本依次写入结果。合并后请核对顺序和重复内容 |
| `-merge`、`merge=binary` | 双方修改内容时保留冲突，工作区保留一侧的完整文件 |
| `conflict-marker-size=10` | 设置[冲突标记](merge-rebase.md)宽度。默认 7，可用范围 1 到 1024 |
| `ident` | 暂存时折叠 `$Id: … $`，检出时将 `$Id$` 展开为 blob ID |
| `working-tree-encoding=UTF-16LE` | 工作区采用无 BOM 的 UTF-16LE，仓库中保存 UTF-8。`UTF-16` 要求输入有 BOM |

可使用 `[attr]script text eol=lf` 定义宏，再用 `*.sh script` 应用。属性可以设置、取消、赋值或重置为未指定，如 `text`、`-text`、`eol=lf` 和 `!eol`。同一文件内后面的匹配行按属性逐项覆盖。支持常用的 `*`、`?`、字符集、`**` 和双引号路径。单独写 `docs/` 不会递归匹配文件。

## 排查规则来源

优先级从高到低依次为元数据目录的 `info/attributes`、离文件最近的 `.gitattributes` 到根目录的同名文件、用户的 `core.attributesFile` 或默认配置目录中的 `git/attributes`、系统属性文件。根目录、全局和仓库私有属性文件可以定义宏。

```sh
revfloe check-attr -a -- docs/guide.txt
revfloe check-attr --cached text eol -- docs/guide.txt
revfloe check-attr --source HEAD text eol -- docs/guide.txt
```

默认优先读取工作区文件，缺失时回退到索引。`--cached` 只从索引读取项目规则，`--source` 选择指定快照。检出时优先采用目标版本的规则。`status`、`diff` 和 `add` 都会先将工作区内容转换为仓库形式。`show HEAD:路径` 和 `cat-file -p` 可查看对象本身。

当路径未指定文本属性时，`core.autocrlf=true` 会自动识别文本、暂存为 LF 并检出为 CRLF。`input` 仅在暂存方向转换。关闭自动转换后，显式文本属性仍生效，其检出换行由 `core.eol=lf`、`crlf` 或 `native` 决定。`core.safecrlf=true` 拒绝不能按当前换行策略还原的普通暂存，`warn` 只警告。

## 对已有文件应用新规则

先确认工作区和索引中没有待保留的无关修改。修改规则后，先暂存规则文件，再显式重新规范化已跟踪的内容。

```sh
revfloe add .gitattributes
revfloe add --renormalize .
revfloe diff --cached --name-only
revfloe diff --cached
revfloe ls-files --eol
```

`--renormalize` 只处理已跟踪项，也会暂存范围内的删除。它允许重新处理之前保留的 CRLF，跳过通常的安全换行检查，保留磁盘文件并排除未跟踪的新文件。检查暂存差异后再提交。

编码转换使用 `golang.org/x/text`。已测试 UTF-16LE 和 GBK。无法无损往返的输入、错误的 BOM 或不支持的编码都会使操作失败。Revfloe 支持每次转换启动一个 `clean` 或 `smudge` 进程。暂未支持长驻 `filter.<名称>.process` 协议。`filter=lfs` 使用[内置 LFS 处理器](projects.md)。没有可用命令时，可选过滤器跳过转换，设置 `required = true` 会阻止操作。

## 过滤器、合并驱动与外部工具

属性文件可以选择处理器。命令来自系统配置、用户配置或本次命令的 `-c` 选项。默认忽略仓库和工作树配置中的外部驱动命令。审核过仓库配置后，可用 `revfloe -c revfloe.trustDrivers=true merge topic` 对这次操作授权。执行外部工具需要本地 `sh`。

例如，在临时仓库的 `.gitattributes` 中写入 `*.txt filter=case`，在受信任的配置中定义下面的处理器。它会改变文件内容，只适合演示。

```ini
[filter "case"]
    clean = tr a-z A-Z
    smudge = tr A-Z a-z
    required = true
```

暂存时 `clean` 从标准输入读取工作区字节并输出大写文本，检出时 `smudge` 输出小写文本。`%f` 表示当前路径。外部合并驱动由 `merge.<名称>.driver` 指定，`%O`、`%A`、`%B` 分别代表祖先、本方和对方的临时文件。驱动把结果写回 `%A`，成功时退出码为 0。

`difftool.<名称>.cmd` 可以读取 `$LOCAL` 和 `$REMOTE`。`mergetool.<名称>.cmd` 还会收到 `$BASE` 和 `$MERGED`，成功退出后 Revfloe 读取 `$MERGED` 并暂存。操作完成后用 `revfloe diff --cached` 检查结果。

参阅 Git 的[属性规则](https://git-scm.com/docs/gitattributes)、[属性查询](https://git-scm.com/docs/git-check-attr)和[配置说明](https://git-scm.com/docs/git-config)。
