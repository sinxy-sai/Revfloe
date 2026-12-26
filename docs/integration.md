# 签名、钩子和 Git 工具集成

在测试副本中运行示例。已有项目可以直接使用 `.git`，新建互操作仓库用 `revfloe init --git -b main demo`。签名、凭据助手、邮件投递和钩子可能调用外部程序，先确认仓库来源并检查生效的配置。

## 查询配置的来源

```sh
revfloe config --show-origin --show-scope --get-all user.email
revfloe config --global alias.st "status --short"
revfloe st
revfloe -c core.quotepath=false status --porcelain=v2
revfloe config --local --get-regexp '^remote\..*\.fetch$'
```

配置按系统、用户、仓库、工作树、命令行的顺序读取。单值查询取最后一次定义，多值用 `--get-all`。写入默认针对仓库，也可显式指定 `--system`、`--global`、`--local`、`--worktree` 或 `--file`。未启用 `extensions.worktreeConfig` 时工作树配置落在仓库配置中。使用 `--add` 追加，`--replace-all` 替换多项，`--unset` 和 `--unset-all` 删除匹配值。写入保留其他文件的内容。

包含路径可以相对配置文件、使用绝对路径或以 `~/` 开头。例子中的第二个文件仅在当前分支符合条件时读入。

```ini
[include]
    path = common.inc
[includeIf "onbranch:release/**"]
    path = release.inc
```

还支持 `gitdir:`、`gitdir/i:` 与 `hasconfig:remote.*.url:`。嵌套包含最多十层。单独指定来源时可用 `--includes` 展开包含。普通别名经过参数解析后交回命令分派器，拒绝递归过深和以 `!` 开头的 shell 别名。详见 [Git 配置规范](https://git-scm.com/docs/git-config)。

- `-C`、`--git-dir`、`--work-tree` 和 `GIT_DIR`、`GIT_WORK_TREE`、`GIT_INDEX_FILE` 可选择仓库、工作树和备用索引。恢复有备用索引的事务要保持同一路径。
- `GIT_CONFIG_SYSTEM`、`GIT_CONFIG_NOSYSTEM=1`、`GIT_CONFIG_GLOBAL` 和以 `GIT_CONFIG_COUNT` 为数量的 `GIT_CONFIG_KEY_0`、`GIT_CONFIG_VALUE_0` 等变量控制配置来源。可用 `--config-env=键名=环境变量名` 注入单次覆盖值。
- 提交读取 `GIT_AUTHOR_NAME`、`GIT_AUTHOR_EMAIL`、`GIT_AUTHOR_DATE` 和对应的 `GIT_COMMITTER_*`。日期可用 Unix 秒数加时区或 RFC 3339。
- `--no-lazy-fetch` 禁止本次按需抓取。检查原始历史时可用 `--no-replace-objects`。

## 签署和验证

OpenPGP 依赖 GnuPG。设置 `gpg.format=openpgp`，用 `user.signingKey` 指向已有的签名密钥。SSH 依赖支持 `-Y sign` 和 `-Y verify` 的 OpenSSH。下面的路径和标识要替换为自己的值。

```sh
revfloe config gpg.format ssh
revfloe config user.signingKey ~/.ssh/id_ed25519
revfloe config gpg.ssh.allowedSignersFile ~/.ssh/allowed_signers
revfloe commit -S -m "Record reviewed changes"
revfloe verify-commit HEAD
revfloe tag -s -m "Reviewed build" review-1
revfloe verify-tag review-1
revfloe log --show-signature -1
```

允许签名者文件的每条记录包含身份和公钥，例如 `developer@example.org ssh-ed25519 <公钥内容>`。只添加经过核对的公钥。可通过 `gpg.ssh.revocationFile` 配置吊销文件。GPG 验签使用本地密钥环。检查命令的退出状态，并按团队规则核对签名者身份。

通过 `commit.gpgSign` 或 `tag.gpgSign` 开启默认签名，单次操作可用 `--no-gpg-sign`。签名数据存入 Git 的提交头或附注标签。签名验证和 SSH 连接认证相互独立。参阅 [Git 签名格式](https://git-scm.com/docs/gitformat-signature)。

## 钩子何时执行

默认从仓库的 `hooks` 目录加载同名程序。Unix 下需要执行权限，Windows 下无扩展名脚本使用可用的 `sh`。可以设置 `core.hooksPath`，在不使用钩子的单次操作中用 `-c core.hooksPath=/dev/null`。不要把来自不可信分支的目录设置为钩子目录。

| 时机 | 钩子和输入 |
| --- | --- |
| 普通提交和修改提交 | `pre-commit` 在提交前运行。随后 `prepare-commit-msg` 与 `commit-msg` 可以编辑消息文件。成功后执行 `post-commit` |
| 切换与合并 | `post-checkout` 接收旧 ID、新 ID 与切换标志。自动创建合并提交前调用 `pre-merge-commit`。合并成功后 `post-merge` 接收 squash 标志 |
| 推送方 | `pre-push` 接收远端名和地址，标准输入为本地引用、本地 ID、远端引用、远端 ID |
| 接收方 | `pre-receive` 读取整批更新，`update` 逐个接收引用名、旧 ID 和新 ID。发布后 `post-receive` 读取整批成功记录 |

提交的 `--no-verify` 跳过 `pre-commit`、`commit-msg`，推送的同名选项跳过本地 `pre-push`。接收方仍执行自己的检查。前置检查失败会阻止引用发布，后置通知失败会报告警告。拒绝的推送可能留下不可达对象。钩子可读环境和标准输入，避免在接收或提交钩子中递归写入同一仓库。参阅 [Git 钩子接口](https://git-scm.com/docs/githooks)。

## IDE 与自动化

以下调用分别读取工作区、引用、树和对象，可配合 Git 仓库副本对照结果。

```sh
revfloe rev-parse --show-toplevel --git-dir --git-common-dir
revfloe status --porcelain=v2 --branch -z -uall
revfloe for-each-ref --sort=-committerdate --format="%(refname)%00%(objectname)%00%(upstream:short)" refs/heads
revfloe ls-tree -rz HEAD
revfloe diff-index --cached --name-status -z HEAD
revfloe log -z --format="%H%x00%P%x00%an%x00%s" -10
printf 'HEAD\nHEAD^{tree}\n' | revfloe cat-file --batch-check
```

按[状态输出规范](https://git-scm.com/docs/git-status)区分普通变动、重命名、冲突、未跟踪和忽略记录。使用 `-z` 时，重命名的目标和来源各占一个 NUL 终止字段。读取 `cat-file --batch` 时按头部声明的字节数读取内容，二进制数据内部也可能有换行与 NUL。持续查询可用 `--batch-command` 的 `info`、`contents` 和 `flush`。

`diff --exit-code` 和 `diff --quiet` 在发现差异时返回 1。`merge-base --is-ancestor` 成立返回 0，不成立返回 1。查询不存在的配置值、安静验证缺失的引用也会返回非零。调用方需要同时检查退出状态和诊断输出。

Revfloe 仍以自己的产品名报告版本。上述测试针对命令交互和字节流。IDE 还可能依赖 Git 的版本探测、特定选项或其他命令，目前没有完成 VS Code 和 JetBrains 全套界面验收。
