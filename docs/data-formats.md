# 数据格式

本文只列出当前 Go 实现读写的主要格式。`NUL` 表示零字节，`LF` 表示换行字节。

## 对象

```text
type SP decimal-length NUL payload
```

对象 ID 由上述完整字节串的 SHA-1 得到。长度按 payload 的字节数计算。松散对象保存其 zlib 压缩结果。示例 `hello` 加 LF 的 blob 长度为 6，ID 为 `ce013625030ba8dba906f756967f9e9ca394464a`。

- blob 保存原始内容。
- tree 的每个条目由八进制模式、空格、单个名称、NUL 和 20 字节二进制 ID 构成。排序时目录名按尾部带斜杠处理。
- commit 的头部包含 tree、可重复的 parent、author 和 committer。空行之后是消息。
- 附注 tag 头部包含 object、type、tag 和 tagger，消息位于空行之后。轻量标签直接写入引用。

## 索引 v2

[Git 索引格式](https://git-scm.com/docs/gitformat-index)使用大端整数。文件由 `DIRC`、版本号、条目数、条目、可选扩展及尾校验组成。每个条目包括 10 个 32 位 stat 字段、20 字节 ID、16 位标志、路径及零填充，整体按 8 字节对齐。标志包含路径长度、阶段和 assume-valid 位。

Revfloe 写入时重新排序并计算尾部 20 字节校验和。无法理解的强制扩展会中止操作。旧版 `.revfloe` 的无校验尾索引若刚好在条目末尾结束，可以读取并在下一次写入时升级。

## Pack 与网络

[Git pack 格式](https://git-scm.com/docs/gitformat-pack)允许同一个包里包含完整对象和差分。包头为 `PACK`、版本和对象数。协议接收 v2 pack，校验包尾后重建对象。OFS_DELTA 按相对距离定位基对象，REF_DELTA 使用基对象 ID。发送时使用完整对象并逐个压缩。

[Smart HTTP](https://git-scm.com/docs/gitprotocol-http)请求先发现引用，再调用上传或接收端点。协商消息的长度用四位十六进制数编码，计入自身四个字节，`0000` 表示 flush。协议细节见 [Git pack 协议](https://git-scm.com/docs/gitprotocol-pack)。
