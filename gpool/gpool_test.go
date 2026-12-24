//go:build external

// These tests require Thrift services listening on developer-specific ports.
// Run them explicitly with `go test -tags external ./gpool` when available.

package gpool_test

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/apache/thrift/lib/go/thrift"
	"github.com/google/uuid"
	"github.com/lanwenhong/lgobase/gpool"
	"github.com/lanwenhong/lgobase/gpool/gen-go/echo"
	"github.com/lanwenhong/lgobase/gpool/gen-go/example"
	"github.com/lanwenhong/lgobase/logger"
	"github.com/lanwenhong/lgobase/util"
)

func NewRequestID() string {
	return strings.Replace(uuid.New().String(), "-", "", -1)
}

type EchoServer struct {
}

func (e *EchoServer) Echo(ctx context.Context, req *echo.EchoReq) (*echo.EchoRes, error) {
	fmt.Printf("message from client: %v\n", req.GetMsg())

	res := &echo.EchoRes{
		Msg: "success",
	}

	return res, nil
}

type ExampleServer struct {
}

func (e *ExampleServer) Add(ctx context.Context, a int32, b int32) (int32, error) {
	c := a + b
	return c, nil
}

func (e *ExampleServer) Echo(ctx context.Context, req string) (ret *example.Myret, r error) {
	ret = example.NewMyret()
	ret.Ret = req
	r = nil
	return
}

func TestBufferClient(t *testing.T) {

	myconf := &logger.Glogconf{
		RotateMethod: logger.ROTATE_FILE_DAILY,
		Stdout:       true,
		Colorful:     true,
		Loglevel:     logger.DEBUG,
	}
	logger.Newglog("./", "test.log", "test.log.err", myconf)
	ctx := context.WithValue(context.Background(), "trace_id", NewRequestID())

	gp := &gpool.Gpool[echo.EchoClient]{}
	gp.GpoolInit("127.0.0.1", 9898, 3, 10, 5, 0, gpool.CreateThriftBufferConn[echo.EchoClient], echo.NewEchoClientFactory)

	/*gc, err := gp.Get(ctx)
	if err != nil {
		t.Fatal(err.Error())
	}*/
	req := &echo.EchoReq{Msg: "You are welcome."}
	//ret, err := gpool.ThriftCall[echo.EchoClient](ctx, gc, "Echo", req)
	ret, err := gp.ThriftCall(ctx, "Echo", req)
	if err != nil {
		t.Fatal(err.Error())
	}
	t.Log("rpc get: ", ret.(*echo.EchoRes).Msg)
}

func Test1BufferClient(t *testing.T) {
	myconf := &logger.Glogconf{
		RotateMethod: logger.ROTATE_FILE_DAILY,
		Stdout:       true,
		Colorful:     true,
		Loglevel:     logger.DEBUG,
	}
	logger.Newglog("./", "test.log", "test.log.err", myconf)
	ctx := context.WithValue(context.Background(), "trace_id", NewRequestID())

	gp := &gpool.Gpool[echo.EchoClient]{}
	gp.GpoolInit("127.0.0.1", 9898, 3, 10, 5, 0, gpool.CreateThriftBufferConn[echo.EchoClient], echo.NewEchoClientFactory)

	/*gc, err := gp.Get(ctx)
	if err != nil {
		t.Fatal(err.Error())
	}*/
	req := &echo.EchoReq{Msg: "You are welcome."}
	//ret, err := gpool.ThriftCall[echo.EchoClient](ctx, gc, "Echo", req)
	ret, err := gp.ThriftCall(ctx, "Echo", req)
	if err != nil {
		t.Fatal(err.Error())
	}
	t.Log("rpc get: ", ret.(*echo.EchoRes).Msg)

	time.Sleep(5 * time.Second)

	/*gc, err = gp.Get(ctx)
	if err != nil {
		t.Fatal(err.Error())
	}*/
	req = &echo.EchoReq{Msg: "You are welcome."}
	ret, err = gp.ThriftCall(ctx, "Echo", req)
	if err != nil {
		t.Fatal(err.Error())
	}
	t.Log("rpc2 get: ", ret.(*echo.EchoRes).Msg)

}

func Test2BufferClient(t *testing.T) {
	myconf := &logger.Glogconf{
		RotateMethod: logger.ROTATE_FILE_DAILY,
		Stdout:       true,
		Colorful:     true,
		Loglevel:     logger.DEBUG,
	}
	logger.Newglog("./", "test.log", "test.log.err", myconf)
	ctx := context.WithValue(context.Background(), "trace_id", NewRequestID())

	gp := &gpool.Gpool[echo.EchoClient]{}
	gp.GpoolInit("127.0.0.1", 9898, 3, 10, 5, 0, gpool.CreateThriftBufferConn[echo.EchoClient], echo.NewEchoClientFactory)

	var r *echo.EchoRes = nil
	process := func(client interface{}) (string, error) {
		var err error = nil
		c := client.(*echo.EchoClient)
		req := &echo.EchoReq{Msg: "You are welcome."}
		r, err = c.Echo(ctx, req)
		return "echo", err
	}

	err := gp.ThriftCall2(ctx, process)
	if err != nil {
		t.Fatal(err.Error())
	}
	t.Log("rpc2 get: ", r.Msg)
}

func TestFramedClient(t *testing.T) {
	ctx := context.WithValue(context.Background(), "trace_id", NewRequestID())
	go func() {
		transport, err := thrift.NewTServerSocket(":9899")
		if err != nil {
			t.Fatal(err.Error())
		}
		handler := &ExampleServer{}
		processor := example.NewExampleProcessor(handler)
		transportFactory := thrift.NewTFramedTransportFactory(thrift.NewTTransportFactory())
		protocolFactory := thrift.NewTBinaryProtocolFactoryDefault()
		server := thrift.NewTSimpleServer4(
			processor,
			transport,
			transportFactory,
			protocolFactory,
		)
		if err = server.Serve(); err != nil {
			t.Fatal(err.Error())
		}

	}()
	time.Sleep(3 * time.Second)

	//ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	//defer cancel()

	gp := &gpool.Gpool[example.ExampleClient]{}
	gp.GpoolInit("127.0.0.1", 9899, 3, 10, 5, 0, gpool.CreateThriftFramedConn[example.ExampleClient], example.NewExampleClientFactory)

	var rpc_err error = nil
	gc, _ := gp.Get(ctx)
	defer gc.Close(ctx)

	client := gc.Gc.GetThrfitClient()
	c, rpc_err := client.Add(ctx, 1, 2)
	if rpc_err != nil {
		t.Fatal(rpc_err.Error())
	}
	t.Log("rpc get c: ", c)

	if c != 3 {
		t.Fatal("value error")
	}
	ret, err := client.Echo(ctx, "ganni")
	if err != nil {
		t.Fatal(err.Error())
	}
	t.Log("rcp get: ", ret.Ret)

}

func TestGpoolReconnect(t *testing.T) {
	//ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	//defer cancel()
	ctx := context.WithValue(context.Background(), "trace_id", NewRequestID())

	gp := &gpool.Gpool[example.ExampleClient]{}
	gp.GpoolInit("127.0.0.1", 9899, 3, 10, 5, 0, gpool.CreateThriftFramedConn[example.ExampleClient], example.NewExampleClientFactory)
	for i := 0; i < 15; i++ {
		gc, err := gp.Get(ctx)
		client := gc.Gc.GetThrfitClient()
		ret, err := client.Echo(ctx, "ganni")
		gc.Close(ctx)
		if err != nil {
			t.Log(err.Error())
			time.Sleep(1 * time.Second)
			continue
		}
		if err == nil {
			t.Log(ret.Ret)
		}
		time.Sleep(1 * time.Second)
	}
}

func TestGpoolList(t *testing.T) {
	//ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	//defer cancel()
	ctx := context.WithValue(context.Background(), "trace_id", NewRequestID())
	gp := &gpool.Gpool[example.ExampleClient]{}
	gp.GpoolInit("127.0.0.1", 9899, 3, 201, 5, 0, gpool.CreateThriftFramedConn[example.ExampleClient], example.NewExampleClientFactory)

	cs := make(chan string)
	for i := 0; i < 200; i++ {
		go func() {
			for j := 0; j < 20; j++ {
				gc, err := gp.Get(ctx)
				if err != nil {
					cs <- "error"
					break
				}
				t.Log("<<<<<DEBUG>>>>>")
				client := gc.Gc.GetThrfitClient()
				ret, err := client.Echo(ctx, "ganni")
				gc.Close(ctx)
				if err != nil {
					t.Log(err.Error())
					cs <- "ferror"
				}
				t.Log("+++++++++++++", ret.Ret)
			}
			cs <- "ok"
		}()

	}

	i := 0
	for s := range cs {
		t.Log(s)
		i++
		if i >= 200 {
			break
		}
		t.Log("<<<<<<>>>>>", i)
	}

	if gp.IdleCount() != 5 {
		t.Fatal("free len error")
	}
}

func TestSelectPool(t *testing.T) {
	myconf := &logger.Glogconf{
		RotateMethod: logger.ROTATE_FILE_DAILY,
		Stdout:       true,
		Colorful:     true,
		Loglevel:     logger.DEBUG,
	}
	logger.Newglog("./", "test.log", "test.log.err", myconf)

	ctx := context.WithValue(context.Background(), "trace_id", NewRequestID())
	g_conf := &gpool.GPoolConfig[echo.EchoClient]{
		//Addrs:        "127.0.0.1:9898/3000,127.0.0.1:9898/3000",
		Addrs:        "127.0.0.1:9898/3000",
		MaxConns:     100,
		MaxIdleConns: 10,
		Cfunc:        gpool.CreateThriftBufferConn[echo.EchoClient],
		Nc:           echo.NewEchoClientFactory,
	}
	rps := gpool.RpcPoolSelector[echo.EchoClient]{}
	rps.RpcPoolInit(ctx, g_conf)

	for i := 1; i < 10; i++ {
		var r *echo.EchoRes = nil
		process := func(client interface{}) (string, error) {
			var err error = nil
			c := client.(*echo.EchoClient)
			req := &echo.EchoReq{Msg: "You are welcome."}
			r, err = c.Echo(ctx, req)
			return "echo", err
		}
		err := rps.ThriftCall(ctx, process)
		if err != nil {
			t.Log(err)
		}
		if r != nil {
			t.Log("rpc get: ", r.Msg)
		}
		//time.Sleep(1 * time.Second)
	}
}

func TestPing(t *testing.T) {
	myconf := &logger.Glogconf{
		RotateMethod: logger.ROTATE_FILE_DAILY,
		Stdout:       true,
		Colorful:     true,
		Loglevel:     logger.DEBUG,
	}
	logger.Newglog("./", "test.log", "test.log.err", myconf)
	ctx := context.WithValue(context.Background(), "trace_id", NewRequestID())

	ping := func(client interface{}) (string, error) {
		var err error = nil
		c := client.(*echo.EchoClient)
		_, err = c.Ping(ctx)
		return "ping", err
	}

	g_conf := &gpool.GPoolConfig[echo.EchoClient]{
		Addrs:        "127.0.0.1:9898/3000,127.0.0.1:9899/3000",
		MaxConns:     100,
		MaxIdleConns: 10,
		Cfunc:        gpool.CreateThriftBufferConn[echo.EchoClient],
		Nc:           echo.NewEchoClientFactory,
		Ping:         ping,
		PingTicker:   1,
	}
	rps := gpool.RpcPoolSelector[echo.EchoClient]{}
	rps.RpcPoolInit(ctx, g_conf)

	for i := 0; i < 2; i++ {
		go func() {
			for i := 0; i < 100; i++ {
				var r *echo.EchoRes = nil
				process := func(client interface{}) (string, error) {
					var err error = nil
					c := client.(*echo.EchoClient)
					req := &echo.EchoReq{Msg: "You are welcome."}
					r, err = c.Echo(ctx, req)
					return "echo", err
				}
				err := rps.ThriftCall(ctx, process)
				if err != nil {
					t.Log(err)
				}
				if r != nil {
					t.Log("rpc get: ", r.Msg)
				}
				time.Sleep(2 * time.Second)
			}
		}()
	}
	time.Sleep(10000000 * time.Second)
}

func TestPingWait(t *testing.T) {
	myconf := &logger.Glogconf{
		RotateMethod: logger.ROTATE_FILE_DAILY,
		Stdout:       false,
		Colorful:     true,
		Loglevel:     logger.DEBUG,
	}
	logger.Newglog("./", "test.log", "test.log.err", myconf)
	ctx := context.WithValue(context.Background(), "trace_id", NewRequestID())

	ping := func(client interface{}) (string, error) {
		var err error = nil
		c := client.(*echo.EchoClient)
		_, err = c.Ping(ctx)
		return "ping", err
	}

	g_conf := &gpool.GPoolConfig[echo.EchoClient]{
		//Addrs: "127.0.0.1:9897/3000,127.0.0.1:9898/3000",
		Addrs:        "127.0.0.1:9898/3000",
		MaxConns:     140,
		MaxIdleConns: 130,
		Cfunc:        gpool.CreateThriftBufferConn[echo.EchoClient],
		Nc:           echo.NewEchoClientFactory,
		Ping:         ping,
		PingTicker:   1,
	}
	rps := gpool.RpcPoolSelector[echo.EchoClient]{}
	rps.RpcPoolInit(ctx, g_conf)

	wg := sync.WaitGroup{}

	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ctx := context.WithValue(ctx, "trace_id", util.GenXid())
			for i := 0; i < 400; i++ {
				var r *echo.EchoRes = nil
				process := func(client interface{}) (string, error) {
					var err error = nil
					c := client.(*echo.EchoClient)
					req := &echo.EchoReq{Msg: "You are welcome."}
					r, err = c.Echo(ctx, req)
					return "echo", err
				}
				err := rps.ThriftCall(ctx, process)

				if err != nil {
					//t.Log(err)
					logger.Warn(ctx, "rpc pool thrift call failed", "err", err)
				}
				if r != nil {
					t.Log("rpc get: ", r.Msg)
				}
				//time.Sleep(1 * time.Second)
			}
		}()
	}
	wg.Wait()
	//time.Sleep(10000000 * time.Second)
}

func TestMaxConnLife(t *testing.T) {
	myconf := &logger.Glogconf{
		RotateMethod: logger.ROTATE_FILE_DAILY,
		Stdout:       true,
		Colorful:     true,
		Loglevel:     logger.DEBUG,
	}
	logger.Newglog("./", "test.log", "test.log.err", myconf)
	ctx := context.WithValue(context.Background(), "trace_id", NewRequestID())

	/*ping := func(client interface{}) (string, error) {
		var err error = nil
		c := client.(*echo.EchoClient)
		_, err = c.Ping(ctx)
		return "ping", err
	}*/

	g_conf := &gpool.GPoolConfig[echo.EchoClient]{
		Addrs:        "127.0.0.1:9898/3000",
		MaxConns:     100,
		MaxIdleConns: 10,
		MaxConnLife:  10,
		PurgeRate:    0.5,
		Cfunc:        gpool.CreateThriftBufferConn[echo.EchoClient],
		Nc:           echo.NewEchoClientFactory,
		//Ping:         ping,
		PingTicker: 1,
	}
	rps := gpool.RpcPoolSelector[echo.EchoClient]{}
	rps.RpcPoolInit(ctx, g_conf)

	for i := 0; i < 1; i++ {
		var r *echo.EchoRes = nil
		process := func(client interface{}) (string, error) {
			var err error = nil
			c := client.(*echo.EchoClient)
			req := &echo.EchoReq{Msg: "You are welcome."}
			r, err = c.Echo(ctx, req)
			return "echo", err
		}
		/*err := rps.ThriftCall(ctx, process)
		if err != nil {
			t.Log(err)
		}*/
		if r != nil {
			t.Log("rpc get: ", r.Msg)
		}
		rps.ThriftCall(ctx, process)
		time.Sleep(2 * time.Second)
	}
	time.Sleep(10000000 * time.Second)
}
