package gpool_test

import (
	"fmt"
	"os"

	"github.com/lanwenhong/lgobase/gpool"
)

// 下面的示例展示如何用 BuildTlsClientConfig 构造客户端 tls.Config。
// 生产环境中证书/私钥应从 Secrets Manager 等安全存储读入内存（[]byte），
// 这里用 testdata 里的测试证书演示，启动时构建一次、进程内全局复用。

// Example_buildTlsClientConfig_oneWay 演示单向 TLS：
// 客户端只信任 CA 并校验服务端证书，自己不提供证书。
func Example_buildTlsClientConfig_oneWay() {
	caPEM, _ := os.ReadFile("testdata/certs/ca.crt")

	cfg, err := gpool.BuildTlsClientConfig(
		gpool.TlsModeOneWay, // 单向：只验服务端
		caPEM,               // 信任的 CA 证书
		nil, nil,            // 单向不需要客户端证书/私钥
		"localhost",         // 必须匹配服务端证书 SAN
	)
	if err != nil {
		panic(err)
	}
	fmt.Printf("RootCAs=%v Certificates=%d\n", cfg.RootCAs != nil, len(cfg.Certificates))
	// Output: RootCAs=true Certificates=0
}

// Example_buildTlsClientConfig_mutual 演示双向 mTLS：
// 在单向基础上再提供客户端自己的证书和私钥。
func Example_buildTlsClientConfig_mutual() {
	caPEM, _ := os.ReadFile("testdata/certs/ca.crt")
	certPEM, _ := os.ReadFile("testdata/certs/client.crt")
	keyPEM, _ := os.ReadFile("testdata/certs/client.key")

	cfg, err := gpool.BuildTlsClientConfig(
		gpool.TlsModeMutual, // 双向：客户端也出示证书
		caPEM,               // 信任的 CA 证书
		certPEM, keyPEM,     // 客户端自己的证书 + 私钥
		"localhost",         // 必须匹配服务端证书 SAN
	)
	if err != nil {
		panic(err)
	}
	fmt.Printf("RootCAs=%v Certificates=%d\n", cfg.RootCAs != nil, len(cfg.Certificates))
	// Output: RootCAs=true Certificates=1
}
