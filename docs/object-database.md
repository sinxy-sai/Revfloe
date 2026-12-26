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

`hash-object` 默认使用磁盘原始字节。文件未修改且暂存时未转换换行的情况下，第一条命令输出的 ID 与索引和树中的 blob 一致。

![对象写入流程](diagrams/object-write-sequence.svg)

## 读取对象

[object.go](../internal/vcs/object.go) 先查找以 ID 前两个十六进制字符分目录保存的松散对象。读取时验证 zlib 流、原始长度和 ID。没有对应文件时，通过 [pack.go](../internal/vcs/pack.go) 查找索引、定位对象、重建差分并核对目标 ID。

写入提交前，文件按目录分组，自底向上生成子树和根树。每个提交保存根树 ID。未变化的文件和子树复用现有对象。完整的字节格式见[数据格式](data-formats.md)。
