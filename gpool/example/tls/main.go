// 可运行的 gpool TLS 连接池示例（在 lgobase 模块根目录下运行）：
//
//	go run ./gpool/example/tls -mode oneway   # 单向 TLS（只验服务端）
//	go run ./gpool/example/tls -mode mutual   # 双向 mTLS（客户端也出示证书）
//
// 证书在 gpool/testdata/certs 下（纯测试证书，用 gen.sh 可重新生成）。
package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"flag"
	"fmt"
	"net"
	"os"

	"github.com/apache/thrift/lib/go/thrift"
	"github.com/lanwenhong/lgobase/gpool"
	"github.com/lanwenhong/lgobase/gpool/gen-go/echo"
)

// certDir 相对 lgobase 模块根，指向测试证书。
const certDir = "gpool/testdata/certs"

type echoHandler struct{}

func (h *echoHandler) Echo(_ context.Context, req *echo.EchoReq) (*echo.EchoRes, error) {
	return &echo.EchoRes{Msg: "pong:" + req.GetMsg()}, nil
}
func (h *echoHandler) Ping(_ context.Context) (string, error) { return "OK", nil }

// startServer 启动 TLS 版 echo 服务，返回实际监听端口和停止函数。
func startServer(addr string, serverTLS *tls.Config) (int, func(), error) {
	st, err := thrift.NewTSSLServerSocket(addr, serverTLS)
	if err != nil {
		return 0, nil, err
	}
	if err := st.Listen(); err != nil {
		return 0, nil, err
	}
	port := st.Addr().(*net.TCPAddr).Port
	server := thrift.NewTSimpleServer4(
		echo.NewEchoProcessor(&echoHandler{}),
		st,
		thrift.NewTBufferedTransportFactory(8192),
		thrift.NewTBinaryProtocolFactoryDefault(),
	)
	go func() { _ = server.Serve() }()
	return port, func() { _ = server.Stop() }, nil
}

func main() {
	mode := flag.String("mode", "oneway", "TLS 模式：oneway(单向) | mutual(双向)")
	addr := flag.String("addr", "127.0.0.1:0", "echo 服务监听地址（默认随机端口）")
	flag.Parse()

	read := func(name string) []byte {
		b, err := os.ReadFile(certDir + "/" + name)
		if err != nil {
			panic(fmt.Sprintf("read %s: %v", name, err))
		}
		return b
	}
	caPEM := read("ca.crt")
	serverCert, err := tls.X509KeyPair(read("server.crt"), read("server.key"))
	if err != nil {
		panic(err)
	}

	serverTLS := &tls.Config{
		Certificates: []tls.Certificate{serverCert},
		MinVersion:   tls.VersionTLS12,
	}

	var clientMode gpool.TlsMode
	var certPEM, keyPEM []byte
	switch *mode {
	case "oneway":
		clientMode = gpool.TlsModeOneWay
	case "mutual":
		clientMode = gpool.TlsModeMutual
		certPEM, keyPEM = read("client.crt"), read("client.key")
		// 服务端要求并校验客户端证书
		clientCAs := x509.NewCertPool()
		if !clientCAs.AppendCertsFromPEM(caPEM) {
			panic("parse CA failed")
		}
		serverTLS.ClientCAs = clientCAs
		serverTLS.ClientAuth = tls.RequireAndVerifyClientCert
	default:
		panic("mode 只能是 oneway 或 mutual")
	}

	// 先起服务端；defer stop 先注册、最后执行。
	port, stop, err := startServer(*addr, serverTLS)
	if err != nil {
		panic(err)
	}
	defer stop()

	// 客户端 tls.Config（生产环境从 Secrets Manager 读入内存字节）。
	clientTLS, err := gpool.BuildTlsClientConfig(clientMode, caPEM, certPEM, keyPEM, "localhost")
	if err != nil {
		panic(err)
	}

	// ===== 初始化 gpool TLS 连接池 =====
	gp := &gpool.Gpool[echo.EchoClient]{}
	gp.GpoolInit2(context.Background(), "127.0.0.1", port, 1000, &gpool.GPoolConfig[echo.EchoClient]{
		MaxConns:     4,
		MaxIdleConns: 2,
		CfuncTls:     gpool.CreateThriftBufferConnTls[echo.EchoClient], // TLS 工厂
		TlsConf:      clientTLS,                                        // 决定单向还是双向
		Nc:           echo.NewEchoClientFactory,
	})
	// 后注册、先执行：先关连接池（关闭客户端连接），再停服务端，避免 Stop 挂住。
	defer func() { _ = gp.Close(context.Background()) }()

	// ===== 通过连接池调用 =====
	var reply string
	if err := gp.ThriftCall2(context.Background(), func(client interface{}) (string, error) {
		res, err := client.(*echo.EchoClient).Echo(context.Background(), &echo.EchoReq{Msg: "hello-pool"})
		if err != nil {
			return "", err
		}
		reply = res.GetMsg()
		return "Echo", nil
	}); err != nil {
		panic(err)
	}
	fmt.Printf("mode=%s reply=%s\n", *mode, reply)
}
