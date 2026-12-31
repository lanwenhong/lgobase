# token 动态库兼容验证版

用于验证现有协议互通。历史格式的校验不能可靠验证报文完整性，旧格式也不提供可靠认证。上线前应先确定带版本号的认证加密迁移方案。不能仅凭解包成功授权交易。时效、会话状态和业务权限仍由调用方检查。

## Go 接入

保留原有 Token 字段、JSON 标签和 Pack、UnPack、UnPackOld、PackReplace、UnpackReplace、TkMac 方法。调用方继续通过 Tkey 传入 32 字节密钥。密钥不内置到动态库。

```go
src := token.Token{Ver: 1, Idc: 2, FlagUC: "u", Uid: 42, Tkey: key}
text, err := src.Pack(ctx)
if err != nil {
    return err
}
dst := token.Token{Tkey: key}
if err := dst.UnPack(ctx, text); err != nil {
    return err
}
```

Go 负责随机数、外层 Base64、参数和返回值。平台库处理二进制字段、历史校验和加解密。每次调用的临时数据独立，多个 goroutine 不要同时修改同一个 Token 实例。

## 编译和加载

支持 macOS 和 Linux glibc 的 amd64、arm64。编译时开启 CGO，并为目标平台提供 C 编译器。Go 只嵌入当前平台的 libtoken.so，发布应用无需另带该文件或安装 OpenSSL。库内含 BearSSL 的 AES 实现，许可见 LICENSE-BearSSL.txt。token_abi.h 只定义数据布局和接口类型。

第一次调用会创建私有临时目录，写出库并调用 dlopen 和 dlsym，然后尝试删除文件及目录。临时目录须可写并允许映射可执行代码。加载结果在进程内缓存，包括首次加载错误。调整权限后需要重启进程。禁用 CGO 或未支持的平台会返回错误。动态库无法提供密钥隔离或阻止提取内嵌代码。

## 已知兼容差异

- 修正了旧 Go 读取 64 位 UID 的偏移。新库可以读取旧服务写出的 64 位 UID，仍使用旧解包端的服务必须先修正读取位置。
- 重复打包时重新设置版本中的随机位和宽度位，使用 crypto/rand。FlagUC 必须恰好一个字节，Udid 最多保留前 21 字节。
- 解包失败不修改接收者。限制输入长度并严格检查字段边界，畸形输入和错误文本可能与旧版不同。
- 不打印密钥、明文或完整 token。没有变更已有协议的认证方式。

## 验证

```sh
go test -count=1 ./token
go test -race ./token
CGO_ENABLED=0 go test ./token
```

基于 7d4ab14 的外部交叉测试覆盖 macOS 和 Linux 的两个架构。两个 amd64 运行使用了架构转译。每个平台均完成 552 组同随机值的逐字节对比和旧 Go 打包到新库解包、276 组 32 位 UID 反向解包，以及历史样本显式和自动识别测试。未使用生产 token。
