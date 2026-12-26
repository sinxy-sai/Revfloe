# 命令参考

## `init`

初始化仓库。

```bash
revfloe init [directory]
```

默认在当前目录创建 `.revfloe`。如果目标目录已有非空的 `.revfloe` 或旧版 `.minigit` 仓库，初始化会失败。

## `hash-object`

计算对象 SHA-1，可选择写入对象库。

```bash
revfloe hash-object [-t type] [-w] path
```

`type` 可为 `blob`、`commit`、`tree` 或 `tag`，默认是 `blob`。

```bash
revfloe hash-object hello.txt
revfloe hash-object -w hello.txt
```

## `cat-file`

显示对象的序列化内容。

```bash
revfloe cat-file {blob|commit|tree|tag} object
```

## `ls-tree`

展示 Tree 对象。

```bash
revfloe ls-tree tree-ish
revfloe ls-tree -r tree-ish
```

`-r` 会递归展开子目录，并使用 `/` 输出路径。

## `checkout`

把 Commit 或 Tree 导出到空目录。

```bash
revfloe checkout commit-or-tree empty-directory
```

目标目录必须为空；如果目标不存在，Revfloe 会创建它。

## `rev-parse`

解析引用或对象名称。

```bash
revfloe rev-parse name
revfloe rev-parse --revfloe-type tree name
```

## `show-ref`

列出所有引用。

```bash
revfloe show-ref
```

## `tag`

列出或创建标签。

```bash
revfloe tag
revfloe tag name [object]
revfloe tag -a name [object]
```

不带 `-a` 创建轻量标签；带 `-a` 创建附注 Tag 对象。

## `log`

输出从指定提交开始的提交历史，格式是 Graphviz DOT。

```bash
revfloe log [commit]
```

可以把结果保存为 `.dot` 文件后交给 Graphviz 渲染。

## `ls-files`

列出索引中的路径。

```bash
revfloe ls-files
revfloe ls-files --verbose
```

## `check-ignore`

检查路径是否被 ignore 规则匹配。

```bash
revfloe check-ignore path [path ...]
```

被忽略的路径会打印出来。

## `status`

显示 HEAD、索引和工作区之间的差异。

```bash
revfloe status
```

## `add`

把文件内容写入 Blob，并更新索引。

```bash
revfloe add path [path ...]
```

当前实现要求输入路径是工作区内的文件。

## `rm`

从工作区删除文件，并从索引移除对应条目。

```bash
revfloe rm path [path ...]
```

## `commit`

根据索引创建 Tree 和 Commit，并更新活动分支。

```bash
revfloe commit -m "message"
```

提交身份从用户 Git 配置中的 `user.name` 和 `user.email` 读取。
