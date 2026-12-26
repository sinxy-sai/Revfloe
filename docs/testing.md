# 测试方法

在仓库根目录运行测试。为执行全部互操作用例，需让 PATH 中的 Git 可以执行 `git init -b`、`git upload-pack` 和 `git receive-pack`。缺少 Git 时，依赖 Git 的测试会跳过，使用 `-v` 查看详情。

```sh
go test -count=1 -v ./...
go test -cover ./internal/vcs
go vet ./...
```

| 测试文件 | 主要验证项 |
| --- | --- |
| [vcs_test.go](../internal/vcs/vcs_test.go) | Git 树和索引对照、Windows 路径、工作区保护、冲突阶段、双副本同步、gc 后克隆 |
| [undo_test.go](../internal/vcs/undo_test.go) | 路径恢复、重置失败回滚、撤销和重放、换行及配置、远端默认分支 |
| [lines_test.go](../internal/vcs/lines_test.go) | 三方文本编辑及取消合并时保留无关文件 |
| [transport_test.go](../internal/vcs/transport_test.go) | Git 作为 HTTP 服务端、无 Git 运行、损坏的对象、索引和差分 |
| [server_test.go](../internal/vcs/server_test.go) | Git 作为客户端，访问 Revfloe 回环服务并测试拒绝写入 |
| [reflog_test.go](../internal/vcs/reflog_test.go) | 与 Git 双向核对日志、日期定位、过期、删除、裸仓库策略和远端同步 |
| [transaction_test.go](../internal/vcs/transaction_test.go) | 子进程退出、二次中断、锁归属、备份损坏、外部编辑、多个引用和空文件 |

## 单独验证恢复

```sh
go test ./internal/vcs -run 'TestCrash|TestRecovery|TestForeignLocks|TestFetchAllOrNothing|TestReflog' -v -count=1
```

测试子进程在指定的写入节点直接退出，跳过程序的正常清理。父进程重新打开临时仓库，比较文件字节、索引、引用和日志。该测试验证程序中断，不模拟硬盘断电。

## 单独排查协议

```sh
go test ./internal/vcs -run 'TestSmartHTTP|TestRevfloeServer' -v -count=1
```

测试启动临时监听端口，不需要访问公网或配置 GitHub 凭据。测试仓库用独立临时目录和示例作者身份创建。通过验证时，可比较两端 `rev-parse HEAD` 的结果、检查工作区文件字节并运行 Git 严格校验。
