# SSH、HTTPS 与 Git 网络协议

远端地址决定如何建立连接。引用协商、Pack 收发与校验都由 Revfloe 实现。下面的检查不会修改远端分支。

```sh
revfloe ls-remote --symref https://github.com/sinxy-sai/Revfloe.git
revfloe remote -v
revfloe remote get-url --push origin
revfloe ls-remote --heads origin
revfloe ls-remote --tags --refs origin
```

第一条可以在仓库外执行。其余示例假定当前仓库已配置 `origin`。`--symref` 显示默认分支，`--refs` 省略 HEAD 和附注标签解引用后的 `^{}` 行。

## 选择传输方式

| 地址示例 | 读取 | 推送 | 认证 |
| --- | --- | --- | --- |
| 本地路径或 `file:///srv/repo.git` | 支持 | 支持 | 文件系统权限 |
| `https://git.example.org/team/repo.git` | 支持 | 支持 | TLS、Basic 或 Bearer |
| `git@git.example.org:team/repo.git` | 支持 | 支持 | 系统 OpenSSH |
| `ssh://git@git.example.org:2222/srv/repo.git` | 支持 | 支持 | 系统 OpenSSH |
| `http://127.0.0.1:9418/repo.git` | 支持 | 服务端允许时 | 不发送凭据，只适合可信环境 |
| `git://git.example.org/repo.git` | 支持 | 禁止 | 无加密和身份验证，只适合可信网络 |

HTTP 需要 [Git Smart HTTP](https://git-scm.com/docs/gitprotocol-http)。请使用最终仓库地址。客户端不跟随重定向，不接受 URL 中的密码、HTTP 用户信息、查询参数和片段。支持进程环境变量 `HTTPS_PROXY` 和 `HTTP_PROXY`。受信任的额外 CA 可用 `REVFLOE_SSL_CAINFO` 或 `GIT_SSL_CAINFO` 指定 PEM 文件，仍会检查证书和主机名。

## 在现有仓库使用 SSH

先确认目标仓库、SSH 主机指纹和账号权限。以下两个示例分别修改默认地址和单独的推送地址。通常只需选择一种。

```sh
revfloe remote set-url origin git@git.example.org:team/repo.git
revfloe remote set-url --push origin ssh://git@git.example.org:2222/srv/repo.git
```

`pushurl` 优先于 `url` 用于推送。用 `remote get-url --push --all origin` 核对所有目标。新增地址使用 `remote set-url --add --push`，详见[多地址同步](remotes.md)。直接替换地址会保留原抓取规则，拒绝覆盖多值或续行配置。

- scp 风格中冒号后面的相对路径按远端用户的工作目录解释。`ssh://` 使用绝对路径，`/~/` 可以指向远端用户目录。IPv6 地址放在方括号内。Windows 的 `C:/work/repo` 仍按本地路径解释。
- 主机别名、身份文件、密钥口令、代理和已知主机交给 [OpenSSH](https://man.openbsd.org/ssh_config) 处理。Revfloe 不读取私钥。SSH 子进程关闭终端分配、端口转发和代理转发。连接环境可通过 `~/.ssh/config` 或单独的配置文件指定。
- 命令选择顺序为 `REVFLOE_SSH`、`GIT_SSH_COMMAND`、`GIT_SSH`、`ssh`。只有 `GIT_SSH_COMMAND` 接受多个字面量参数和引号，例如 `ssh -F "path with spaces/client.conf"`。不启动本地命令解释器，不展开变量，不读取仓库的 `core.sshCommand`。需要兼容 OpenSSH 的客户端。
- 远端会收到固定服务名 `git-upload-pack` 或 `git-receive-pack` 和一个经过引用的仓库路径。SSH 连接的退出状态也参与成功判断。连接断开后先用 `ls-remote` 确认远端状态，再决定是否重试推送。

## HTTPS 凭据

建议优先使用已配置的 [Git 凭据助手](https://git-scm.com/docs/gitcredentials) 和系统密钥库。公开仓库的匿名请求不会触发助手。收到 HTTPS 401 时，客户端查找凭据并最多重试一次，包含首次在 POST 阶段要求认证的情况。授权失败返回 403 时保留已有凭据。客户端不会在连接中断时自动重发推送。

### 交互式使用

从系统和用户级 Git 配置读取 `credential.helper`、`credential.username`、`credential.useHttpPath`。用户配置文件通常为 `~/.gitconfig`。以下示例适用于已经安装 Git Credential Manager 的环境。

```ini
[credential "https://git.example.org"]
    helper = manager
    useHttpPath = true
```

配置按主机、显式端口和可选的路径前缀匹配。默认以 HTTPS 主机和端口为单位查询助手，开启 `useHttpPath` 后还会传递仓库路径。多个助手按顺序查询，空的 `helper =` 清空此前的列表。支持普通助手名和绝对可执行文件路径。忽略仓库级助手设置，不执行 `!` 开头的 shell 片段。没有实现 Git 的全部配置语法、包含指令和通配匹配。

`REVFLOE_CREDENTIAL_HELPER` 可覆盖助手列表，空值禁用助手。助手使用标准输入输出传递数据，收到 `get`、`store` 或 `erase` 操作。有效响应后尝试保存，认证失败后通知助手清除错误凭据。过期值会被丢弃，临时凭据不会保存。助手的持久化方式取决于所选程序，Git 的 `store` 会写入明文文件。Windows 上如果显式选择的 `store` 或 `cache` 只有 Git 内置版本，Revfloe 会调用对应的 Git 凭据子命令。

缺少用户名或密码时可通过 `REVFLOE_ASKPASS` 或 `GIT_ASKPASS` 指定独立提示程序。`GIT_TERMINAL_PROMPT=0` 禁止 Revfloe 调用该程序。外部助手和 OpenSSH 可能有各自的交互设置。

### 自动化

只在需要执行命令的进程中通过密钥管理工具注入变量，避免把值写入 URL、命令行、日志或仓库。

| 变量 | 用法 |
| --- | --- |
| `REVFLOE_HTTP_HOST` | 必须与 HTTPS 地址的主机及显式端口完全一致，不含协议和路径 |
| `REVFLOE_HTTP_USER`、`REVFLOE_HTTP_PASSWORD` | 同时提供以使用 Basic。部分平台把个人访问令牌作为密码 |
| `REVFLOE_HTTP_TOKEN` | 使用 Bearer，不能与上述 Basic 变量一起设置 |

主机匹配时直接使用环境中的凭据，不写回助手。环境凭据适用于该主机下的所有仓库，需要路径隔离时请改用按路径匹配的助手。

`revfloe credential fill`、`approve`、`reject` 支持 [Git 凭据协议](https://git-scm.com/docs/git-credential) 的 HTTPS 子集。每行一个 `key=value`，以空行结束。可提供 `url` 或 `protocol=https`、`host` 等字段。`fill` 的标准输出可能包含密码或令牌，只应交给可信调用方。`approve` 和 `reject` 会修改已配置助手里的记录。支持用户名和密码，以及 `authtype=Bearer` 搭配 `credential`，不支持多轮状态交换。

## 在本机提供仓库

`serve` 只绑定 `127.0.0.1`，要求裸仓库。默认只读、无认证，适合隔离的本地实验。需要认证时，提供包含该 IP 的有效服务器证书、对应私钥和进程变量 `REVFLOE_SERVE_READ_TOKEN`。如需推送还要指定 `--allow-push` 和不同的 `REVFLOE_SERVE_WRITE_TOKEN`。

```sh
revfloe -C central.git serve --port 9443 --tls-cert server.pem --tls-key server.key --auth --allow-push
```

客户端访问 `https://127.0.0.1:9443/repo.git`，令牌可作为 Bearer 或 Basic 密码。写入令牌也允许读取。引用公告和实际请求都检查权限。省略 `--auth` 不会启用令牌检查。该服务不提供公网托管、多租户账户或分支保护。

已有受控 SSH 或进程网关时，可以通过标准输入输出调用 `revfloe upload-pack <裸仓库>` 和 `revfloe receive-pack <裸仓库>`。两者支持 `--advertise-refs` 和 `--stateless-rpc`。调用方必须自行完成身份认证和仓库授权，尤其要限制调用写入命令的用户及路径。不要把未经校验的远端命令交给 shell。

## 按需传输和大文件

支持 `filter` 的远端可配合 `clone --filter=blob:none` 使用。检出时会按需取回文件对象。本机服务额外提供 `/repo.git/info/lfs/objects/batch` 和相应的对象下载、上传地址。只读模式禁止上传，TLS 令牌权限和 Git 服务一致。LFS 动作使用独立请求，不会跨来源转发仓库凭据。

详细用法见[部分克隆、子模块和 LFS](projects.md)。

## 预置对象与协议扩展

```sh
revfloe clone --git --bundle-uri=../seed.bundle https://example.org/team/app.git app
revfloe -c transfer.bundleURI=true clone --git https://example.org/team/app.git app-from-server
```

显式 `--bundle-uri` 接受本地 Bundle、文件 URI 或 HTTP(S) 地址。自动发现需要对端发布 `bundle-uri`，客户端开启 `transfer.bundleURI`。服务端通过 `bundle.version=1`、`bundle.mode=all` 或 `any` 以及 `bundle.<名称>.uri` 发布列表。克隆会校验 Bundle，把来源分支保存在 `refs/bundles/` 下，随后正常协商缺失历史。可选列表中的单项不可用时，仍可通过常规抓取补齐。

服务端还可配置多条 `uploadpack.blobPackfileUri`。每条依次填写文件对象 ID、Pack 校验值、HTTP(S) 地址，以空格分隔。客户端按协议获取外置 Pack，核对公告校验值和包内数据。对端发送的 URI 必须与当前 HTTP(S) 仓库同源。下载不跟随重定向，也不会附带仓库凭据。普通传输失败不会发布本次抓取的引用。

v2 支持按名请求 `want-ref`、检查 `wanted-refs`、等待 `done` 与按可见引用查询 `object-info`。协商时限制本地起点数量，在分支出现分歧时抽取近期祖先。参考 [Git 协议 v2](https://git-scm.com/docs/gitprotocol-v2) 和 [Bundle URI 设计](https://git-scm.com/docs/bundle-uri)。

## 协议协商与故障排查

读取默认请求 [Git 协议 v2](https://git-scm.com/docs/gitprotocol-v2) 的 `ls-refs` 和 `fetch`。SSH 通过 `GIT_PROTOCOL`、HTTP 通过 `Git-Protocol` 传递版本。旧服务可直接返回 v0 或 v1 公告。SSH 服务端未接受环境变量时通常会走 v0。推送使用 [receive-pack](https://git-scm.com/docs/gitprotocol-pack) 和 `report-status`。分支和标签可用[多条 refspec](remotes.md)一起推送，多目标推送要求服务端支持 `atomic`。客户端会核对解包状态及每个目标的回报。Revfloe 的网络接收端默认拒绝删除和非快进更新。读取端支持浅边界、深度、相对加深、日期和排除引用。

```sh
revfloe config protocol.version 0
revfloe ls-remote --symref origin
revfloe config protocol.version 2
```

也可选 `1`。设置只影响当前仓库。网络控制消息上限为 32 MiB，连接操作设有超时。Pack、对象大小及存储限制见[维护指南](maintenance.md)和[当前限制](limitations.md)。
