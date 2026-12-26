# 开发指南

使用 Go 1.23 或更高版本。仓库根目录的 [go.mod](../go.mod) 声明模块路径。`golang.org/x/text` 用于 Unicode 规范化和编码转换。`github.com/fsnotify/fsnotify` 接收系统文件事件。依赖版本与校验记录分别见 `go.mod` 和 `go.sum`。

```sh
go mod verify
go build ./cmd/revfloe
go run ./cmd/revfloe --help
gofmt -w cmd internal
go vet ./...
go test -count=1 -v ./...
```

## 增加一个命令

1. 对照[架构](architecture.md)确定状态变化和所在文件，在 `cli.go` 中登记用法、参数和分发逻辑。需要工作区的命令应检查裸仓库。
2. 把对象、引用和索引处理放到相应的仓库方法。对用户提供的路径先做工作区边界验证，拒绝不支持的格式和未知选项。
3. 先用 `testing.T.TempDir` 创建隔离仓库。对成功路径检查结果，对失败路径检查分支、索引、磁盘文件和已有锁。
4. 对可互操作的行为，使用 Git 独立读取新数据，再交换角色。同步更新[命令参考](commands.md)和[兼容性](compatibility.md)。

`Run` 处理 `-C` 时会短暂改变进程工作目录。使用它的测试不要调用 `t.Parallel`。测试中的系统 Git 仅作交叉验证和本机协议对端。
