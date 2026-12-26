# 安装与第一个仓库

在源码目录中安装 Go 1.23 或更高版本，执行 `go install ./cmd/revfloe`。将 `go env GOBIN` 指向的目录加入 PATH。如果它是空值，使用 `go env GOPATH` 输出路径下的 `bin`。在 Windows 可以用 `Get-Command revfloe -All` 检查实际生效的可执行文件。

仅在源码目录运行时可以使用 `go run ./cmd/revfloe --help`。正式使用时推荐构建或安装，以便在任意工作目录执行。

## 创建仓库并首次提交

在新的练习目录中运行以下 PowerShell 命令。

```powershell
revfloe init --git -b main demo
Set-Location demo
revfloe config user.name "Example User"
revfloe config user.email "user@example.org"
Set-Content -Encoding ascii notes.txt "first"
revfloe status --short
revfloe add notes.txt
revfloe diff --cached
revfloe commit -m "Start notes"
revfloe log --oneline
revfloe show HEAD:notes.txt
```

用自己的姓名和邮箱替换示例。`config` 写入当前仓库，提交也会读取常用 Git 用户配置及 `GIT_AUTHOR_NAME`、`GIT_AUTHOR_EMAIL`、`GIT_COMMITTER_NAME`、`GIT_COMMITTER_EMAIL`。环境变量优先。

默认的 `revfloe init` 使用 `.revfloe`，加 `--git` 使用 `.git`。未指定 `-b` 时初始分支名为 `master`。如果已有仓库，直接在其中执行命令，无需重复初始化。

## 核对内容

```sh
revfloe rev-parse HEAD
git rev-parse HEAD
git fsck --strict
```

以上示例使用 `--git`，两个程序应报告相同的提交 ID。默认目录对应的 Git 参数见[兼容性](compatibility.md)。下一步可尝试[分支与远端](workflows.md)。
