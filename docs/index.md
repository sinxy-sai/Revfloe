<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../assets/brand/on-dark/icon.svg">
  <img align="right" src="../assets/brand/on-light/icon.svg" alt="" width="84">
</picture>

# Revfloe 文档

本文档针对 Go 版本 0.13.0-dev。先运行 `revfloe --version` 确认正在使用的程序。

## 使用 Revfloe

- [安装与第一个仓库](getting-started.md)
- [多仓库、大文件、日常开发和离线协作](projects.md)
- [签名、钩子、分层配置和 IDE 机器输出](integration.md)
- [远端管理、refspec、过期清理与浅克隆](remotes.md)
- [历史查询、按块暂存和补丁交换](history-patches.md)
- [文件改名、合并冲突与交互式变基](merge-rebase.md)
- [SSH、HTTPS 与 Git 网络协议](network.md)
- [大仓库格式、索引、文件监控与后台维护](large-repositories.md)
- [Pack、增量打包与垃圾回收](maintenance.md)
- [文件属性、换行和编码](attributes.md)
- [找回提交与恢复事务](recovery.md)
- [命令与参数](commands.md)
- [分支、撤销与多人协作](workflows.md)
- [与 Git 的互操作性](compatibility.md)
- [Git 官方测试结果与复现](git-regression.md)
- [当前限制与下一步](limitations.md)

## 理解仓库

- [核心概念](concepts.md)和[仓库目录](repository-layout.md)
- [对象数据库](object-database.md)和[二进制格式](data-formats.md)
- [暂存区](index-and-staging.md)和[工作区状态](working-tree.md)
- [引用和修订表达式](references.md)

## 参与开发

- [代码架构](architecture.md)
- [主要算法](algorithms.md)及[复杂度与性能](complexity.md)
- [开发指南](development.md)和[测试方法](testing.md)

[返回项目主页](../README.md)
