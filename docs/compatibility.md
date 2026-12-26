# 与真实 Git 的互操作性

Revfloe 与 Git 使用相同的部分对象和索引格式。下文列出了已验证的读写场景和仍有差异的部分。示例中的新仓库使用 `.revfloe`，在旧仓库中请将 `--git-dir` 指向 `.minigit`。

## Revfloe 写、Git 读

对象和提交创建后，可以使用真实 Git 查看：

```bash
git --git-dir=.revfloe cat-file -p HEAD
git --git-dir=.revfloe ls-tree HEAD
git --git-dir=.revfloe rev-list --count HEAD
```

索引也可以被真实 Git 的常用命令读取：

```bash
git --git-dir=.revfloe ls-files
```

## Git 写、Revfloe 读

在临时目录中用 Git 创建一个测试仓库。

```bash
git init
echo hello > hello.txt
git add .
git commit -m "fixture"
mv .git .revfloe
```

把测试仓库的元数据目录改名后，就可以用 Revfloe 读取 Git 创建的索引和提交。请勿在日常使用的 Git 仓库中改名。

```bash
revfloe ls-files
revfloe status
revfloe check-ignore path
```

项目测试已经覆盖了读取 Git 写入的常见索引、对象、ignore 规则和提交结构。

## 已知兼容性边界

### 索引 trailer

当前 `index_write` 写入条目后没有追加标准的 20 字节索引校验 trailer。真实 Git 的普通运行时命令通常可以容忍或修复它，但 `git fsck` 可能报告索引文件损坏。

### 索引排序

当前 `add` 追加条目，不能保证所有操作顺序下都保持 Git 要求的字典序。真实 Git 对部分命令仍能读取，但格式兼容性还可以继续改进。

### Tree mode

教程实现中的目录 mode 序列化与 Git 的严格格式仍有细节差异，可能触发 `zeroPaddedFilemode` 等检查提示。

### ignore 规则

Revfloe 的规则解析使用 Python `fnmatch` 和索引中的 `.gitignore` 内容，目录模式、全局规则和已跟踪文件的细节与完整 Git 不完全相同。

## 互操作实验原则

建议将真实 Git 当作验证器：

1. 用固定输入创建仓库。
2. 用 Revfloe 和 Git 分别读取同一个对象或索引。
3. 比较对象类型、树内容、引用和文件列表。
4. 对差异记录为当前限制或待修复项。
