<h1 align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="assets/brand/on-dark/lockup.svg">
    <img src="assets/brand/on-light/lockup.svg" alt="Revfloe" width="358">
  </picture>
</h1>

Revfloe 是一个用 Python 开发的版本控制系统，目标是实现完整的分布式版本控制，并兼容 Git 的常用命令和仓库格式。

当前版本支持本地暂存、提交、标签和历史查询。部分对象和索引可以与 Git 互读。远程同步、分支合并等功能尚未实现，详见[与 Git 的互操作性](docs/compatibility.md)和[已知限制](docs/limitations.md)。

## 环境要求

- Python 3.10 及以上，无第三方运行时依赖
- 创建提交时需要在 Git 用户配置中设置 `user.name` 和 `user.email`

## 安装与运行

在项目根目录执行以下命令即可安装 `revfloe` 并查看帮助。

```bash
python -m pip install --editable .
revfloe --help
```

也可以直接运行源码入口。

```bash
python ./src/revfloe --help
```

## 创建第一个提交

```bash
revfloe init ./demo
cd demo
echo hello > hello.txt
revfloe add hello.txt
revfloe commit -m "first commit"
revfloe log
```

新仓库将数据保存在 `.revfloe/` 中，Git 仍使用 `.git/`。旧版的 `.minigit/` 仓库可以直接用 `revfloe` 读写，无需迁移或重新初始化。

## 已实现的命令

| 命令 | 作用 |
| --- | --- |
| `init` | 初始化一个 `.revfloe` 仓库 |
| `hash-object` | 计算对象的 SHA-1，使用 `-w` 时写入对象库 |
| `cat-file` | 查看对象的类型与内容 |
| `ls-tree` | 列出树对象内容（支持 `-r` 递归） |
| `checkout` | 把树对象导出到目录 |
| `rev-parse` | 解析 `HEAD`、分支、标签或对象 ID |
| `show-ref` | 列出仓库引用 |
| `tag` | 创建引用作为标签 |
| `log` | 输出提交历史（DOT 格式） |
| `ls-files` | 列出索引中的文件 |
| `check-ignore` | 检查路径是否被 ignore 规则忽略 |
| `status` | 显示工作区、索引与仓库之间的差异 |
| `add` | 写入对象库并更新索引（暂存） |
| `rm` | 从索引和工作区删除文件 |
| `commit` | 从索引生成提交对象并更新 HEAD |

## 文档

从[文档目录](docs/index.md)查看[命令参考](docs/commands.md)、[常见工作流](docs/workflows.md)、[仓库格式](docs/repository-layout.md)和[代码架构](docs/architecture.md)。

## 测试

```bash
python -m pytest
```

运行测试需要安装 `pytest`。互操作测试还需要系统中有可用的 `git` 命令。

## 项目起源

Revfloe 起源于对 [Write yourself a Git（WYAG）](https://wyag.thb.lt/) 教程的逐章实践。感谢 [thblt/write-yourself-a-git](https://github.com/thblt/write-yourself-a-git) 提供的参考实现。仓库保留了原始的 [`wyag.zip`](wyag.zip) 供对照阅读。
