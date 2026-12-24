//go:build !race

// The Apache Thrift TLS server has a race in its Stop/Accept implementation.
// Keep these functional TLS tests in normal runs and exclude them from race
// runs until the upstream implementation is fixed.

package gpool_test

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net"
	"os"
	"testing"
	"time"

	"github.com/apache/thrift/lib/go/thrift"
	"github.com/lanwenhong/lgobase/gpool"
	"github.com/lanwenhong/lgobase/gpool/gen-go/echo"
)

const (
	testCertDir   = "testdata/certs"
	tlsServerName = "localhost" // 必须匹配 server.crt 的 SAN
)

// ---------------------------------------------------------------------------
// 测试证书
// ---------------------------------------------------------------------------

type testCerts struct {
	caPEM     []byte
	serverPEM []byte
	serverKey []byte
	clientPEM []byte
	clientKey []byte
}

func loadTestCerts(t *testing.T) testCerts {
	t.Helper()
	read := func(name string) []byte {
		b, err := os.ReadFile(testCertDir + "/" + name)
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		return b
	}
	return testCerts{
		caPEM:     read("ca.crt"),
		serverPEM: read("server.crt"),
		serverKey: read("server.key"),
		clientPEM: read("client.crt"),
		clientKey: read("client.key"),
	}
}

// newSelfSignedCA 生成一张与测试 CA 无关的自签 CA，用于负例「不信任的 CA」。
func newSelfSignedCA(t *testing.T) []byte {
	t.Helper()
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "untrusted-ca"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(24 * time.Hour),
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &priv.PublicKey, priv)
	if err != nil {
		t.Fatalf("create cert: %v", err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
}

// ---------------------------------------------------------------------------
// 服务端
// ---------------------------------------------------------------------------

type tlsEchoHandler struct{}

func (h *tlsEchoHandler) Echo(_ context.Context, req *echo.EchoReq) (*echo.EchoRes, error) {
	return &echo.EchoRes{Msg: "pong:" + req.GetMsg()}, nil
}

func (h *tlsEchoHandler) Ping(_ context.Context) (string, error) {
	return "OK", nil
}

// buildServerTLSConfig 构造服务端 tls.Config。mutual=true 时要求并校验客户端证书。
func buildServerTLSConfig(t *testing.T, c testCerts, mutual bool) *tls.Config {
	t.Helper()
	cert, err := tls.X509KeyPair(c.serverPEM, c.serverKey)
	if err != nil {
		t.Fatalf("server key pair: %v", err)
	}
	cfg := &tls.Config{
		Certificates: []tls.Certificate{cert},
		MinVersion:   tls.VersionTLS12,
	}
	if mutual {
		clientCAs := x509.NewCertPool()
		if !clientCAs.AppendCertsFromPEM(c.caPEM) {
			t.Fatalf("append client CA failed")
		}
		cfg.ClientCAs = clientCAs
		cfg.ClientAuth = tls.RequireAndVerifyClientCert
	}
	return cfg
}

// startTLSEchoServer 启动一个 TLS 版 echo thrift 服务，返回随机端口和停止函数。
func startTLSEchoServer(t *testing.T, serverTLS *tls.Config) (int, func()) {
	t.Helper()
	serverTransport, err := thrift.NewTSSLServerSocket("127.0.0.1:0", serverTLS)
	if err != nil {
		t.Fatalf("NewTSSLServerSocket: %v", err)
	}
	if err := serverTransport.Listen(); err != nil {
		t.Fatalf("Listen: %v", err)
	}
	port := serverTransport.Addr().(*net.TCPAddr).Port

	processor := echo.NewEchoProcessor(&tlsEchoHandler{})
	transportFactory := thrift.NewTBufferedTransportFactory(8192)
	protocolFactory := thrift.NewTBinaryProtocolFactoryDefault()
	server := thrift.NewTSimpleServer4(processor, serverTransport, transportFactory, protocolFactory)

	go func() { _ = server.Serve() }()
	return port, func() { _ = server.Stop() }
}

// ---------------------------------------------------------------------------
// 客户端
// ---------------------------------------------------------------------------

// dialEchoClient 用 gpool 的 TLS 工厂建立连接并返回 echo 客户端。
// 返回的 close 用于关闭客户端连接；必须在停止服务端之前调用，否则
// TSimpleServer.Stop 会一直等待仍在读的连接 goroutine 退出而挂住。
func dialEchoClient(t *testing.T, port int, tlsConf *tls.Config) (*echo.EchoClient, func()) {
	t.Helper()
	conn, err := gpool.CreateThriftBufferConnTls[echo.EchoClient](
		context.Background(), "127.0.0.1", port, 1000, tlsConf)
	if err != nil {
		t.Fatalf("CreateThriftBufferConnTls: %v", err)
	}
	tc := conn.(*gpool.TConn[echo.EchoClient])
	tc.NewThClient(echo.NewEchoClientFactory)
	return tc.GetThrfitClient(), func() { _ = conn.Close() }
}

func mustEcho(t *testing.T, c *echo.EchoClient, msg string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	res, err := c.Echo(ctx, &echo.EchoReq{Msg: msg})
	if err != nil {
		t.Fatalf("echo call: %v", err)
	}
	return res.GetMsg()
}

// ---------------------------------------------------------------------------
// 单元测试：BuildTlsClientConfig
// ---------------------------------------------------------------------------

func TestBuildTlsClientConfig(t *testing.T) {
	c := loadTestCerts(t)

	t.Run("none 返回 nil", func(t *testing.T) {
		cfg, err := gpool.BuildTlsClientConfig(gpool.TlsModeNone, c.caPEM, nil, nil, "")
		if err != nil || cfg != nil {
			t.Fatalf("TlsModeNone 应返回 (nil, nil)，got (%v, %v)", cfg, err)
		}
	})

	t.Run("oneway 只有 RootCAs 无客户端证书", func(t *testing.T) {
		cfg, err := gpool.BuildTlsClientConfig(gpool.TlsModeOneWay, c.caPEM, nil, nil, tlsServerName)
		if err != nil {
			t.Fatalf("oneway: %v", err)
		}
		if cfg.RootCAs == nil || cfg.ServerName != tlsServerName {
			t.Fatalf("oneway 配置不完整: %+v", cfg)
		}
		if len(cfg.Certificates) != 0 {
			t.Fatalf("oneway 不应携带客户端证书，got %d", len(cfg.Certificates))
		}
	})

	t.Run("mutual 有 RootCAs + 客户端证书", func(t *testing.T) {
		cfg, err := gpool.BuildTlsClientConfig(gpool.TlsModeMutual, c.caPEM, c.clientPEM, c.clientKey, tlsServerName)
		if err != nil {
			t.Fatalf("mutual: %v", err)
		}
		if cfg.RootCAs == nil || len(cfg.Certificates) != 1 {
			t.Fatalf("mutual 应包含 RootCAs 和 1 个客户端证书，got certs=%d", len(cfg.Certificates))
		}
	})

	t.Run("参数错误", func(t *testing.T) {
		cases := []struct {
			name   string
			mode   gpool.TlsMode
			ca     []byte
			cert   []byte
			key    []byte
			server string
		}{
			{"未知模式", gpool.TlsMode(99), c.caPEM, nil, nil, ""},
			{"oneway 缺 CA", gpool.TlsModeOneWay, nil, nil, nil, ""},
			{"mutual 缺客户端证书", gpool.TlsModeMutual, c.caPEM, nil, c.clientKey, tlsServerName},
			{"mutual 缺客户端私钥", gpool.TlsModeMutual, c.caPEM, c.clientPEM, nil, tlsServerName},
			{"CA 不是合法 PEM", gpool.TlsModeOneWay, []byte("not-a-pem"), nil, nil, tlsServerName},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				if _, err := gpool.BuildTlsClientConfig(tc.mode, tc.ca, tc.cert, tc.key, tc.server); err == nil {
					t.Fatalf("期望报错，实际返回 nil")
				}
			})
		}
	})
}

// ---------------------------------------------------------------------------
// 端到端：单向 TLS
// ---------------------------------------------------------------------------

func TestTLSOneWay(t *testing.T) {
	c := loadTestCerts(t)
	port, stop := startTLSEchoServer(t, buildServerTLSConfig(t, c, false))
	defer stop()

	clientTLS, err := gpool.BuildTlsClientConfig(gpool.TlsModeOneWay, c.caPEM, nil, nil, tlsServerName)
	if err != nil {
		t.Fatalf("client config: %v", err)
	}
	client, closeClient := dialEchoClient(t, port, clientTLS)
	defer closeClient()
	if got := mustEcho(t, client, "hello-oneway"); got != "pong:hello-oneway" {
		t.Fatalf("echo 返回 %q", got)
	}
}

// ---------------------------------------------------------------------------
// 端到端：双向 mTLS
// ---------------------------------------------------------------------------

func TestTLSMutual(t *testing.T) {
	c := loadTestCerts(t)
	port, stop := startTLSEchoServer(t, buildServerTLSConfig(t, c, true))
	defer stop()

	clientTLS, err := gpool.BuildTlsClientConfig(gpool.TlsModeMutual, c.caPEM, c.clientPEM, c.clientKey, tlsServerName)
	if err != nil {
		t.Fatalf("client config: %v", err)
	}
	client, closeClient := dialEchoClient(t, port, clientTLS)
	defer closeClient()
	if got := mustEcho(t, client, "hello-mutual"); got != "pong:hello-mutual" {
		t.Fatalf("echo 返回 %q", got)
	}
}

// ---------------------------------------------------------------------------
// 负例
// ---------------------------------------------------------------------------

func TestTLSOneWayRejectsUntrustedCA(t *testing.T) {
	c := loadTestCerts(t)
	port, stop := startTLSEchoServer(t, buildServerTLSConfig(t, c, false))
	defer stop()

	// 用一张与 server 证书无关的 CA 作信任锚 → 客户端校验 server 证书必失败
	clientTLS, err := gpool.BuildTlsClientConfig(gpool.TlsModeOneWay, newSelfSignedCA(t), nil, nil, tlsServerName)
	if err != nil {
		t.Fatalf("client config: %v", err)
	}
	_, err = gpool.CreateThriftBufferConnTls[echo.EchoClient](
		context.Background(), "127.0.0.1", port, 1000, clientTLS)
	if err == nil {
		t.Fatalf("期望因证书不受信任而建连失败，实际成功")
	}
}

func TestTLSMutualRejectsMissingClientCert(t *testing.T) {
	c := loadTestCerts(t)
	port, stop := startTLSEchoServer(t, buildServerTLSConfig(t, c, true))
	defer stop()

	// 客户端只做单向（不带客户端证书），服务端要求客户端证书 → 应被拒。
	clientTLS, err := gpool.BuildTlsClientConfig(gpool.TlsModeOneWay, c.caPEM, nil, nil, tlsServerName)
	if err != nil {
		t.Fatalf("client config: %v", err)
	}

	conn, err := gpool.CreateThriftBufferConnTls[echo.EchoClient](
		context.Background(), "127.0.0.1", port, 1000, clientTLS)
	if err != nil {
		// 握手阶段即被拒，符合预期
		return
	}
	defer func() { _ = conn.Close() }()
	tc := conn.(*gpool.TConn[echo.EchoClient])
	tc.NewThClient(echo.NewEchoClientFactory)
	client := tc.GetThrfitClient()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if _, err := client.Echo(ctx, &echo.EchoReq{Msg: "no-cert"}); err == nil {
		t.Fatalf("期望因缺客户端证书被服务端拒绝，实际调用成功")
	}
}

// ---------------------------------------------------------------------------
// 组合：thrift 扩展协议 + TLS
// ---------------------------------------------------------------------------

func TestTLSWithThriftExtProtocol(t *testing.T) {
	c := loadTestCerts(t)

	// 服务端用 gpool 的 ExtProcessor 包一层，处理 thrift 扩展协议头。
	serverTLS := buildServerTLSConfig(t, c, false)
	serverTransport, err := thrift.NewTSSLServerSocket("127.0.0.1:0", serverTLS)
	if err != nil {
		t.Fatalf("NewTSSLServerSocket: %v", err)
	}
	if err := serverTransport.Listen(); err != nil {
		t.Fatalf("Listen: %v", err)
	}
	port := serverTransport.Addr().(*net.TCPAddr).Port

	protocolFactory := thrift.NewTBinaryProtocolFactoryDefault()
	extProcessor := gpool.NewExtProcessor(echo.NewEchoProcessor(&tlsEchoHandler{}), protocolFactory)
	server := thrift.NewTSimpleServer4(
		extProcessor,
		serverTransport,
		thrift.NewTBufferedTransportFactory(8192),
		protocolFactory,
	)
	go func() { _ = server.Serve() }()
	defer func() { _ = server.Stop() }()

	// 客户端走 CreateThriftBufferConnThriftExtTls（扩展协议 + TLS）。
	clientTLS, err := gpool.BuildTlsClientConfig(gpool.TlsModeOneWay, c.caPEM, nil, nil, tlsServerName)
	if err != nil {
		t.Fatalf("client config: %v", err)
	}
	conn, err := gpool.CreateThriftBufferConnThriftExtTls[echo.EchoClient](
		context.Background(), "127.0.0.1", port, 1000, clientTLS)
	if err != nil {
		t.Fatalf("CreateThriftBufferConnThriftExtTls: %v", err)
	}
	defer func() { _ = conn.Close() }()
	tc := conn.(*gpool.TConn[echo.EchoClient])
	tc.NewThClient(echo.NewEchoClientFactory)
	client := tc.GetThrfitClient()

	// 扩展协议要求 ctx 为 *gpool.ExtContext（写入 magic+map 头时做类型断言）。
	baseCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	extCtx := gpool.NewExtContext(baseCtx)

	res, err := client.Echo(extCtx, &echo.EchoReq{Msg: "hello-ext"})
	if err != nil {
		t.Fatalf("echo call (ext protocol): %v", err)
	}
	if got := res.GetMsg(); got != "pong:hello-ext" {
		t.Fatalf("echo 返回 %q", got)
	}
}

// ---------------------------------------------------------------------------
// 连接池路径：GpoolInit2 + GPoolConfig{CfuncTls, TlsConf} + ThriftCall2
// ---------------------------------------------------------------------------

func TestTLSThroughPool(t *testing.T) {
	for _, mutual := range []bool{false, true} {
		name := "oneway"
		if mutual {
			name = "mutual"
		}
		t.Run(name, func(t *testing.T) {
			c := loadTestCerts(t)
			port, stop := startTLSEchoServer(t, buildServerTLSConfig(t, c, mutual))
			defer stop()

			mode := gpool.TlsModeOneWay
			var certPEM, keyPEM []byte
			if mutual {
				mode = gpool.TlsModeMutual
				certPEM, keyPEM = c.clientPEM, c.clientKey
			}
			clientTLS, err := gpool.BuildTlsClientConfig(mode, c.caPEM, certPEM, keyPEM, tlsServerName)
			if err != nil {
				t.Fatalf("client config: %v", err)
			}

			gp := &gpool.Gpool[echo.EchoClient]{}
			gp.GpoolInit2(context.Background(), "127.0.0.1", port, 1000, &gpool.GPoolConfig[echo.EchoClient]{
				MaxConns:     2,
				MaxIdleConns: 1,
				CfuncTls:     gpool.CreateThriftBufferConnTls[echo.EchoClient],
				TlsConf:      clientTLS,
				Nc:           echo.NewEchoClientFactory,
			})
			defer func() { _ = gp.Close(context.Background()) }()

			var reply string
			err = gp.ThriftCall2(context.Background(), func(client interface{}) (string, error) {
				res, err := client.(*echo.EchoClient).Echo(context.Background(), &echo.EchoReq{Msg: "pool"})
				if err != nil {
					return "", err
				}
				reply = res.GetMsg()
				return "Echo", nil
			})
			if err != nil {
				t.Fatalf("ThriftCall2: %v", err)
			}
			if reply != "pong:pool" {
				t.Fatalf("reply = %q", reply)
			}
		})
	}
}
