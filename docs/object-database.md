# 对象数据库

![四类对象之间的关系](diagrams/object-model.svg)

对象由类型和内容共同标识，类型为 `blob`、`tree`、`commit` 或 `tag`。内容相同的普通文件可以共享同一个 blob，路径和权限由所在树保存。

## 追踪一次文件写入

在一个已有提交，且包含 `notes.txt` 的练习仓库中执行以下命令。

```sh
revfloe hash-object notes.txt
revfloe ls-files --stage
revfloe ls-tree HEAD
revfloe cat-file -p HEAD
revfloe cat-file -p HEAD:notes.txt
```

在工作区内计算 blob 时，`hash-object` 默认使用与暂存一致的[文件属性](attributes.md)。`--path 路径` 可按指定名称选择转换规则，`--no-filters` 使用原始字节。若启用了换行或编码转换，两个 ID 可能不同。

![对象写入流程](diagrams/object-write-sequence.svg)

## 读取对象

[object.go](../internal/vcs/object.go) 读取松散对象时会验证 zlib 流、原始长度和 ID。已加载包索引时可以直接定位打包对象，按需还原差分并核对目标 ID。新对象写入前会检查已有打包副本。使用 `revfloe count-objects -vH` 统计两种存储，更多操作见[维护指南](maintenance.md)。

写入提交前，文件按目录分组，自底向上生成子树和根树。每个提交保存根树 ID。未变化的文件和子树复用现有对象。完整的字节格式见[数据格式](data-formats.md)。
