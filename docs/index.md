<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../assets/brand/on-dark/icon.svg">
  <img align="right" src="../assets/brand/on-light/icon.svg" alt="" width="84">
</picture>

# Revfloe 文档

Revfloe 正在用 Python 自主实现分布式版本控制系统，目标是兼容 Git 的命令用法和数据格式。当前版本支持本地对象库、索引、引用、提交和工作区状态查询。

新仓库使用 `.revfloe` 保存数据，旧仓库沿用 `.minigit`。Revfloe 不会自动把 `.git` 当作自己的仓库目录。

## 文档导航

### 快速上手

- [安装与第一个仓库](getting-started.md)
- [常见工作流](workflows.md)
- [命令参考](commands.md)

### 核心原理

- [核心概念](concepts.md)
- [仓库目录结构](repository-layout.md)
- [对象数据库](object-database.md)
- [算法原理](algorithms.md)
- [数据格式详解](data-formats.md)
- [复杂度与性能模型](complexity.md)
- [索引与暂存区](index-and-staging.md)
- [引用与修订表达式](references.md)
- [工作区状态与忽略规则](working-tree.md)

### 源码与边界

- [代码架构](architecture.md)
- [与真实 Git 的互操作性](compatibility.md)
- [已知限制](limitations.md)
- [测试说明](testing.md)
- [开发指南](development.md)

## 推荐阅读顺序

```text
安装与第一个仓库
        ↓
核心概念
        ↓
仓库目录结构
        ↓
对象数据库
        ↓
索引与暂存区
        ↓
引用与修订表达式
        ↓
工作区状态与忽略规则
        ↓
代码架构
```

## 图表

架构图和流程图以内嵌 Mermaid 代码块描述，并在对应章节中插入渲染后的 SVG/PNG 预览。图表源码和本地工具链保留在开发环境中，不上传到公开仓库。

## 当前兼容范围

Revfloe 可以和 Git 交叉读取部分对象及索引。远程同步、合并冲突处理和对象打包仍待实现。使用前请参考[互操作性说明](compatibility.md)和[已知限制](limitations.md)。
