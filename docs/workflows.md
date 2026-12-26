# 常见工作流

## 创建并提交文件

```bash
revfloe init demo
cd demo
echo hello > hello.txt
revfloe add hello.txt
revfloe commit -m "add hello"
revfloe status
```

首次提交前运行 `status` 仍有[已知限制](limitations.md)。有了第一个提交之后，可以按下面的流程检查暂存前后的变化。

```mermaid
flowchart LR
    Edit[编辑文件] --> Status1[revfloe status]
    Status1 --> Add[revfloe add]
    Add --> Status2[revfloe status]
    Status2 --> Commit[revfloe commit]
    Commit --> Clean[工作区干净]
```

![add 到 commit 的用户工作流](diagrams/add-commit-flow.svg)

## 修改后再次提交

```bash
echo "hello v2" > hello.txt
revfloe status
revfloe add hello.txt
revfloe commit -m "update hello"
revfloe log
```

第二个 Commit 会通过 `parent` 指向第一个 Commit。

## 查看提交内容

```bash
revfloe rev-parse HEAD
revfloe cat-file commit HEAD
revfloe ls-tree HEAD
revfloe ls-tree -r HEAD
```

## 导出一个版本

```bash
mkdir out
revfloe checkout HEAD out
```

`checkout` 不会改变当前工作区，它把提交对应的 Tree 写入另一个空目录。

## 创建标签

```bash
revfloe tag v1
revfloe tag -a v1-annotated
revfloe show-ref
```

## 删除文件并提交删除

```bash
revfloe rm hello.txt
revfloe status
revfloe commit -m "remove hello"
```

此时新的根 Tree 不再包含 `hello.txt`。

## 使用忽略规则

```bash
echo "*.tmp" > .gitignore
revfloe add .gitignore
echo scratch > scratch.tmp
revfloe check-ignore scratch.tmp
revfloe status
```

当前实现要求 `.gitignore` 先进入索引，规则才会被 `check-ignore` 和 `status` 使用。

## 与真实 Git 交叉检查

Revfloe 生成的仓库可以交给真实 Git 读取：

```bash
git --git-dir=.revfloe ls-files
git --git-dir=.revfloe log --oneline
git --git-dir=.revfloe cat-file -p HEAD
```

真实 Git 创建的 `.git` 目录也可以改名为 `.revfloe`，再用 Revfloe 读取其中的对象和索引，适合做互操作实验。
