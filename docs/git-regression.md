# Git 兼容性回归

本页记录 Revfloe `0.13.0-dev` 的验证方法。Go 测试验证具体工作流，Git 官方脚本用于寻找尚未兼容的命令、选项和行为。两套结果分开报告。

## 项目测试

| 环境 | 本次结果 |
| --- | --- |
| Windows amd64、Go 1.23.0、Git 2.44.0.windows.1、Git LFS 3.4.1 | 192 个顶层测试通过，1 个顶层测试和 3 个子测试因 Reftable 或 OpenPGP 环境条件跳过。`internal/vcs` 语句覆盖率 76.4% |
| WSL Linux amd64、Git 2.53.0 | 193 个顶层测试通过，无跳过。包含在 Windows 跳过的 Reftable 和 OpenPGP 场景 |
| Windows 重点竞态测试 | `go test -race` 运行 21 组测试，全部通过 |

两套环境均启用了 `REVFLOE_GIT_TEST_DIR`，用 Go 适配器读取 94 条上游引用名向量。这些向量与下面的 `t1402` 有重叠，不重复累计。原生 Git LFS 客户端的 SSH 上传在 Windows 上验证，SSH 辅助进程直接连接隔离的测试服务。

## Git 官方脚本结果

**Git 官方完整脚本集未通过。** 运行器请求了 1,002 个脚本，全部返回了退出状态，超时数为 0。

| 脚本结果 | 数量 |
| --- | ---: |
| 退出码为 0，至少一项测试成功 | 60 |
| 退出码为 0，整组跳过或没有执行用例 | 161 |
| 退出码为 1 | 781 |

989 个脚本写出完整计数，共记录 27,161 项。其中 7,826 项成功、18,061 项失败、533 项跳过、738 项为预期失败、3 项为预期失败但实际通过。另有 13 个脚本提前结束，只有退出状态，未计入上述用例数。

[逐脚本明细](git-upstream-2.44.tsv)包含每个脚本的退出码和 Git 测试框架写出的计数。只有脚本名和数字会进入仓库。原始日志、测试用仓库和上游源码不纳入版本控制。

| 官方测试 | 结果 | 重点 |
| --- | ---: | --- |
| `t0000-basic.sh` | 91 / 91 | 基础命令、树前缀、原始提交、重复父节点、文件与目录互换、长索引路径 |
| `t0023-crlf-am.sh` | 2 / 2 | 自动换行转换下应用邮件补丁后，工作区应保持干净 |
| `t1402-check-ref-format.sh` | 99 / 99 | 引用名、规范化、上一次检出的分支和仓库搜索边界 |
| `t1403-show-ref.sh` | 23 / 23 | 精确查找、符号引用、悬空引用、特殊引用、错误码 |

以下几组仍有明确差异。排查时从各脚本中首个 `not ok` 及其前置步骤开始。

| 脚本 | 失败项 / 总项 | 排查方向 |
| --- | ---: | --- |
| `t0001-init.sh` | 37 / 69 | 初始化模板、共享仓库、环境变量和别名 |
| `t1092-sparse-checkout-compatibility.sh` | 79 / 95 | 稀疏检出与工作树、索引和其他操作的组合 |
| `t1300-config.sh` | 132 / 219 | 配置读写、格式及命令选项 |
| `t1400-update-ref.sh` | 170 / 193 | 批量引用事务、底层选项和错误处理 |
| `t3903-stash.sh` | 84 / 125 | 储藏与暂存区、冲突及命令输出的组合 |
| `t7600-merge.sh` | 73 / 78 | 合并选项、分支状态和诊断输出 |

脚本可能依赖前置步骤。一次初始化失败会影响同一脚本内的多个断言。环境、平台、依赖、诊断文字和程序行为都会影响结果。部分脚本只验证测试工具或平台行为，不能按脚本通过比例推算 Git 功能完成度。

## 验证仓库之间的互操作

在 Revfloe 源码目录执行下列命令。Linux 测试需要 Go 1.23 或更高版本、Git、POSIX Shell、awk 和常用系统工具。测试会在 `scratch` 下新建临时仓库，保留结果以便排查。

```sh
scratch=$(mktemp -d)
go build -o "$scratch/revfloe" ./cmd/revfloe
go test -count=1 -timeout=35m ./...
go vet ./...
sh scripts/test-git-interop.sh "$scratch/revfloe" "$scratch"
```

[双向验证脚本](../scripts/test-git-interop.sh)使用系统 Git 客户端，请求 Revfloe 的 `upload-pack`。它检查 `tree:0`、`tree:1` 和 `tree:2` 各自应当缺失的树 ID，按需读取深层文件，补齐内容后再次运行 `git fsck --strict`。

脚本还用 `git fast-import` 生成 1,200 个提交，按 600 个提交一层写入两层提交图。Git 和 Revfloe 分别校验图。对单个文件、目录和不存在的路径，逐字节比较 Git、Revfloe 开启提交图和关闭提交图三种查询的结果。样本的四组提交数依次是 12、60、0、1,188。

## 运行 Git 官方脚本

使用独立、无私人凭据的临时 Linux 环境。推荐与网络及开发目录隔离，只给测试源码和临时输出目录提供写入权限。上游脚本会执行外部工具并反复创建和清理临时仓库。

本次使用 [Git v2.44.0 源码](https://github.com/git/git/tree/v2.44.0/t)，对应 [kernel.org 发布包](https://www.kernel.org/pub/software/scm/git/git-2.44.0.tar.xz) 的 SHA-256 为 `e358738dcb5b5ea340ce900a0015c03ae86e804e7ff64e47aa4631ddee681de3`。测试平台为 WSL Linux amd64，脚本在断网的隔离环境下执行。使用系统 C 编译器和 zlib 开发文件构建上游测试工具。为复现本次依赖条件，构建时关闭了部分可选组件。

```sh
src=/path/to/git-2.44.0
make -C "$src" -j4 CFLAGS="-std=gnu11 -O1" \
  NO_CURL=1 NO_EXPAT=1 NO_GETTEXT=1 NO_OPENSSL=1 \
  NO_PERL=1 NO_PYTHON=1 NO_TCLTK=1 all
test -x "$src/t/helper/test-tool"
```

沿用前面构建的 Revfloe 和临时目录。先运行四组确定通过的脚本。

```sh
sh scripts/test-git-upstream.sh "$src" "$scratch/revfloe" "$scratch/focused" \
  t0000-basic.sh t0023-crlf-am.sh t1402-check-ref-format.sh t1403-show-ref.sh
```

省略脚本名时，[运行器](../scripts/test-git-upstream.sh)会选择 `t/` 顶层所有 `tNNNN-*.sh`。本次共 1,002 个常规脚本。性能套件、不同哈希算法和所有平台配置的排列组合没有重复执行。

```sh
JOBS=8 TEST_TIMEOUT=240 sh scripts/test-git-upstream.sh \
  "$src" "$scratch/revfloe" "$scratch/full"
```

运行器通过 `GIT_TEST_INSTALLED` 和 `GIT_TEST_EXEC_PATH` 指定临时命令目录。入口适配无参数调用、`--exec-path` 和默认仓库布局。`REVFLOE_GIT_LAYOUT=1` 让普通 `init` 与 `clone` 使用 `.git`。其余命令交给 Revfloe，缺失的子命令不会回退调用系统 Git。测试框架仍会使用 Git 官方的 `test-tool` 等辅助程序。

## 读取结果和检查新增失败

任一脚本未成功，运行器会以非零状态结束。保留终端输出中的 `run.XXXXXXXX` 目录，检查 `logs/脚本名.log` 和 `results.tsv`。下例假定刚创建的 `full` 下只有一次运行记录。

```sh
sh scripts/summarize-git-tests.sh "$scratch"/full/run.* >"$scratch/current.tsv"
sh scripts/compare-git-tests.sh docs/git-upstream-2.44.tsv "$scratch/current.tsv"
```

[汇总工具](../scripts/summarize-git-tests.sh)读取 Git 测试框架的 `.counts`。`total`、`success`、`failed`、`skipped` 分别是总数、成功、失败和跳过数。`broken` 是测试已标注的预期失败，`fixed` 是预期失败但实际成功。`-` 表示没有完整计数，通常需要检查提前退出时的日志。

[比较工具](../scripts/compare-git-tests.sh)要求使用相同的 Git 版本、构建参数和环境。脚本缺失、原有成功脚本转为非零退出、新增超时、丢失计数、失败数上升或成功数下降都会触发非零退出。基线比较只能发现这些指标的退步，无法识别同样数量的不同断言失败。完整套件仍按原始退出状态报告。

[项目测试方法](testing.md) · [互操作范围](compatibility.md) · [已知限制](limitations.md)
