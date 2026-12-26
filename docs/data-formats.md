# 数据格式

本文只列出当前 Go 实现读写的主要格式。`NUL` 表示零字节，`LF` 表示换行字节。

## 对象

```text
type SP decimal-length NUL payload
```

对象 ID 由上述完整字节串的 SHA-1 或 SHA-256 得到。长度按 payload 的字节数计算。松散对象保存其 zlib 压缩结果。示例 `hello` 加 LF 的 blob 长度为 6，SHA-1 ID 为 `ce013625030ba8dba906f756967f9e9ca394464a`。

- blob 保存暂存方向转换后的内容。
- tree 的每个条目由八进制模式、空格、单个名称、NUL 和 20 或 32 字节二进制 ID 构成。排序时目录名按尾部带斜杠处理。
- commit 的头部包含 tree、可重复的 parent、author 和 committer。空行之后是消息。
- 附注 tag 头部包含 object、type、tag 和 tagger，消息位于空行之后。轻量标签直接写入引用。

## 索引 v2、v3、v4

[Git 索引格式](https://git-scm.com/docs/gitformat-index)使用大端整数。文件由 `DIRC`、版本号、条目数、条目、扩展和尾校验组成。条目含 10 个 32 位 stat 字段、20 或 32 字节对象 ID、标志与路径。基本标志包含长度、冲突阶段和 assume-valid 位。

- v2 存储完整路径，每条记录补零到 8 字节边界。
- v3 可用额外的 16 位标志记录 `skip-worktree` 和 `intent-to-add`，沿用 v2 的填充规则。
- v4 先用与 OFS_DELTA 距离相同的变长整数表示从前一路径末尾删除的字节数，再附加以 NUL 结尾的后缀。记录间没有填充。

`link` 引用共享索引，两个 EWAH 位图标识删除和替换的基础条目。`sdir` 允许使用树对象描述稀疏目录。Revfloe 展开后按路径及阶段排序，写回时保留 `REUC` 冲突解决记录，丢弃因偏移或内容变动而失效的缓存。未知强制扩展会中止操作。

写入时始终按仓库算法重算 20 或 32 字节的尾校验。读取时只有开启 `index.skipHash` 才接受全零校验。早期 `.revfloe` 中恰好在 v2 条目末尾结束的无尾校验索引仍可读取。

## Pack 与网络

[Git pack 格式](https://git-scm.com/docs/gitformat-pack)允许同一个包里包含完整对象和差分。包头为 `PACK`、版本和对象数。读取 v2、v3，写出 v2。OFS_DELTA 按向后的相对距离定位基对象，REF_DELTA 使用基对象 ID。写入时在有容量上限的窗口中寻找基对象，按连续区域生成复制与插入指令。接收时临时保存压缩流，延迟解析前向引用，核对包尾后再补齐缺失的本地基对象。

包索引 `.idx` v2 包含 256 项累计计数表、按字节排序的对象 ID、压缩记录 CRC32、32 位偏移表、可选的 64 位大偏移表、包校验与索引校验。`.mtimes` v1 按同样的 ID 顺序保存不可达对象的修改时间，尾部同时校验包身份和时间表。

提交图和多包索引通过分块目录定位 `OIDF`、`OIDL` 及专用数据。位图使用 EWAH 压缩。Reftable 包含前缀压缩的引用、压缩的日志块和定位各区段的文件尾。详见[大仓库指南](large-repositories.md)。

[Smart HTTP](https://git-scm.com/docs/gitprotocol-http)请求先发现引用，再调用上传或接收端点。协商消息的长度用四位十六进制数编码，计入自身四个字节，`0000` 表示 flush。[协议 v2](https://git-scm.com/docs/gitprotocol-v2) 中，`0001` 分隔段落，`0002` 标记无状态响应结束。v2 的 `packfile` 和协商过 `side-band-64k` 的旧协议传输以首字节区分对象数据、进度和错误。SSH、只读 `git://` 和 HTTP 共用[协议处理](network.md)。
