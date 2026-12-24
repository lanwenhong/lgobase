//go:build external

// These tests call a developer-specific Thrift service on port 9090. Run them
// explicitly with `go test -tags external ./gpool` when that service exists.

package gpool_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/lanwenhong/lgobase/gpool"
	"github.com/lanwenhong/lgobase/gpool/gen-go/server"
	"github.com/lanwenhong/lgobase/logger"
	"github.com/lanwenhong/lgobase/util"
)

func TestAdd1(t *testing.T) {
	ctx := context.Background()
	ctx = context.WithValue(ctx, "trace_id", util.NewProcessID())
	myconf := &logger.Glogconf{
		RotateMethod: logger.ROTATE_FILE_DAILY,
		Stdout:       true,
		Colorful:     true,
		Loglevel:     logger.INFO,
		//CtxValueKey:  "trace_id,request_id,client_service,depth",
	}
	logger.Newglog("./", "test.log", "test.log.err", myconf)

	g_conf := &gpool.GPoolConfig[server.ServerTestClient]{
		Addrs: "127.0.0.1:9090/30000",
		//Cfunc: gpool.CreateThriftFramedConnThriftExt[server.ServerTestClient],
		//Cfunc: gpool.CreateThriftFramedConn[server.ServerTestClient],
		Cfunc: gpool.CreateThriftBufferConnThriftExt[server.ServerTestClient],
		//Cfunc: gpool.CreateThriftBufferConn[server.ServerTestClient],
		Nc:              server.NewServerTestClientFactory,
		MaxConnLife:     500,
		MaxIdleConnLife: 50,
		MaxConns:        300,
		MaxIdleConns:    5,
	}
	addPool := gpool.NewRpcPoolSelector[server.ServerTestClient](ctx, g_conf)

	wg := sync.WaitGroup{}
	for i := 0; i < 1; i++ {
		wg.Add(1)
		go func() {
			//ctx := context.WithValue(ctx, "trace_id", util.NewRequestID())
			//request_id := util.NewRequestID()
			pid := util.NewProcessID()
			ctx := context.WithValue(ctx, "trace_id", pid)
			defer wg.Done()
			for i := 0; i < 1; i++ {
				process := func(ctx context.Context, client interface{}) (string, error) {
					//process := func(client interface{}) (string, error) {
					c := client.(*server.ServerTestClient)
					//magic := int16(0x7FFF)
					//ver := int16(1)
					//ext := make(map[string]string)
					//ext["request_id"] = gpool.GenerateRequestID()
					//r, err := c.Add(ctx, magic, ver, ext, 1, 1)
					r, err := c.Add(ctx, 1, 1)
					if err != nil {
						logger.Warn(ctx, "request id rpc failed", "method", "Add", "err", err)
					}
					logger.Debug(ctx, "request id rpc completed", "method", "Add", "result", r)
					return "add", err
				}
				ctx := context.WithValue(ctx, "request_id", util.NewRequestID())
				ctx = context.WithValue(ctx, "trace_depth", "4")
				ctx = context.WithValue(ctx, "client_service", "callAdd")

				//callCtx := context.WithValue(ctx, "client_service", "testAdd")
				callCtx := gpool.NewExtContext(ctx)
				callCtx = callCtx.SetReqExtCallClientService(callCtx, "testAdd")
				//nctx := gpool.NewExtContext(ctx)
				//ctx = nctx.SetReqExtData(ctx, "client_service", "testAdd")
				//ctx = nctx.SetReqExtData(ctx, "depth", "4")
				//nctx = nctx.SetReqExtData(nctx, "request_id", util.NewRequestID())
				//addPool.ThriftExtCall(nctx, process)
				//nctx := gpool.NewExtContext(callCtx)

				addPool.ThriftWithTimeOutExtCall(callCtx, 1*time.Second, process)
				logger.Debug(ctx, "testAddClient", "do", "test")
				//time.Sleep(6 * time.Second)
				//nctx = nctx.SetReqExtData(nctx, "request_id", util.NewRequestID())
				//addPool.ThriftExtCall(nctx, process)
				//addPool.ThriftCall(ctx, process)
			}
		}()
	}
	wg.Wait()
}

func TestReqId(t *testing.T) {
	ctx := context.Background()

	myconf := &logger.Glogconf{
		RotateMethod: logger.ROTATE_FILE_DAILY,
		Stdout:       false,
		Colorful:     true,
		Loglevel:     logger.DEBUG,
	}
	logger.Newglog("./", "test.log", "test.log.err", myconf)

	g_conf := &gpool.GPoolConfig[server.ServerTestClient]{
		Addrs: "127.0.0.1:9090/30000",
		Cfunc: gpool.CreateThriftFramedConnThriftExt[server.ServerTestClient],
		//Cfunc: gpool.CreateThriftFramedConn[server.ServerTestClient],
		//Cfunc: gpool.CreateThriftBufferConnThriftExt[server.ServerTestClient],
		//Cfunc: gpool.CreateThriftBufferConn[server.ServerTestClient],
		Nc: server.NewServerTestClientFactory,

		MaxConns:     1000,
		MaxIdleConns: 500,
	}
	addPool := gpool.NewRpcPoolSelector[server.ServerTestClient](ctx, g_conf)

	wg := sync.WaitGroup{}
	for i := 0; i < 100; i++ {
		ctx = context.WithValue(ctx, "trace_id", uuid.New().String())
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 50; i++ {
				process := func(ctx context.Context, client interface{}) (string, error) {
					//process := func(client interface{}) (string, error) {
					c := client.(*server.ServerTestClient)
					r, err := c.Add(ctx, 1, 1)
					if err != nil {
						logger.Warn(ctx, "request id rpc failed", "method", "Add", "err", err)
					}
					logger.Debug(ctx, "request id rpc completed", "method", "Add", "result", r)
					return "add", err
				}

				ctx = gpool.NewExtContext(ctx)
				addPool.ThriftExtCall(ctx, process)
				//addPool.ThriftCall(ctx, process)

			}

		}()
	}
	wg.Wait()
}

/*func TestPostStru(t *testing.T) {
	ctx := context.Background()
	g_conf := &gpool.GPoolConfig[server.ServerTestClient]{
		Addrs: "127.0.0.1:9090/30000",
		Cfunc: gpool.CreateThriftFramedConnThriftExt[server.ServerTestClient],
		Nc:    server.NewServerTestClientFactory,
	}
	addPool := gpool.NewRpcPoolSelector[server.ServerTestClient](ctx, g_conf)

	wg := sync.WaitGroup{}
	req := &server.GetUserRequest{
		UserID: 1111,
		Name:   "jjjjjj",
	}
	for i := 0; i < 3; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 10; i++ {
				process := func(ctx context.Context, client interface{}) (string, error) {
					c := client.(*server.ServerTestClient)
					r, err := c.PostUser(ctx, req)
					if err != nil {
						logger.Warn(ctx, "request id rpc failed", "method", "Add", "err", err)
					}
					logger.Debug(ctx, "request id rpc completed", "method", "Add", "result", r)
					return "add", err
				}

				addPool.ThriftExtCall(ctx, process)

			}

		}()
	}
	wg.Wait()

}*/

func TestGetConnTimeOut(t *testing.T) {
	ctx := context.Background()
	g_conf := &gpool.GPoolConfig[server.ServerTestClient]{
		Addrs:        "127.0.0.1:9090/3000",
		MaxConns:     1,
		MaxIdleConns: 1,
		Cfunc:        gpool.CreateThriftFramedConnThriftExt[server.ServerTestClient],
		Nc:           server.NewServerTestClientFactory,
	}
	addPool := gpool.NewRpcPoolSelector[server.ServerTestClient](ctx, g_conf)

	wg := sync.WaitGroup{}
	for i := 0; i < 1; i++ {
		wg.Add(1)
		go func() {
			ctx = context.WithValue(ctx, "trace_id", uuid.New().String())
			defer wg.Done()
			for i := 0; i < 1; i++ {
				process := func(ctx context.Context, client interface{}) (string, error) {
					time.Sleep(5 * time.Second)
					c := client.(*server.ServerTestClient)
					r, err := c.Add(ctx, 1, 1)
					if err != nil {
						logger.Warn(ctx, "request id rpc failed", "method", "Add", "err", err)
					}
					logger.Debug(ctx, "request id rpc completed", "method", "Add", "result", r)
					return "add", err
				}
				nCtx := gpool.NewExtContext(ctx)
				addPool.ThriftExtCall(nCtx, process)

			}

		}()
	}
	time.Sleep(1 * time.Second)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			ctx = context.WithValue(ctx, "trace_id", uuid.New().String())
			defer wg.Done()
			for i := 0; i < 1; i++ {
				process := func(ctx context.Context, client interface{}) (string, error) {
					c := client.(*server.ServerTestClient)
					r, err := c.Add(ctx, 1, 1)
					if err != nil {
						logger.Warn(ctx, "request id rpc failed", "method", "Add", "err", err)
					}
					logger.Debug(ctx, "request id rpc completed", "method", "Add", "result", r)
					return "add", err
				}
				nCtx := gpool.NewExtContext(ctx)
				addPool.ThriftExtCall(nCtx, process)
			}

		}()
	}

	wg.Wait()
}
