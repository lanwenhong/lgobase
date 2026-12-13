package gpool

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"reflect"
	"time"

	"github.com/apache/thrift/lib/go/thrift"
	"github.com/lanwenhong/lgobase/logger"
)

type NewThriftClient[T any] func(thrift.TTransport, thrift.TProtocolFactory) *T

const (
	TH_PRO_FRAMED = iota
	TH_PRO_BUFFER
)

type TConn[T any] struct {
	Addr     string
	Port     int
	TimeOut  int
	Protocol int
	TSock    *thrift.TSocket
	TSSock   *thrift.TSSLSocket
	Tft      thrift.TTransport
	Tbt      *thrift.TBufferedTransport
	Tbp      thrift.TProtocolFactory
	isOpen   bool
	Nc       NewThriftClient[T]
	Client   *T
	//Tbp      *thrift.TBinaryProtocolFactory
}

func (tc *TConn[T]) GetThrfitClient() *T {
	return tc.Client
}

// init builds the transport for the connection. When tlsConf is nil a plain
// TCP socket is used (historical behavior); otherwise a TLS socket is created,
// which supports both one-way and mutual TLS depending on the supplied config.
func (tc *TConn[T]) init(addr string, port int, timeout int, tlsConf *tls.Config) error {
	tc.Addr = addr
	tc.Port = port
	tc.TimeOut = timeout
	hostPort := fmt.Sprintf("%s:%d", addr, port)
	ct := time.Duration(timeout) * time.Millisecond

	if tc.Protocol == TH_PRO_FRAMED {
		transportFactory := thrift.NewTFramedTransportFactory(thrift.NewTTransportFactory())
		tc.Tbp = thrift.NewTBinaryProtocolFactoryDefault()
		if tlsConf != nil {
			sock, err := thrift.NewTSSLSocketTimeout(hostPort, tlsConf, ct, ct)
			if err != nil {
				return err
			}
			tc.TSSock = sock
			tc.Tft, _ = transportFactory.GetTransport(sock)
		} else {
			sock, err := thrift.NewTSocketTimeout(hostPort, ct, ct)
			if err != nil {
				return err
			}
			tc.TSock = sock
			tc.Tft, _ = transportFactory.GetTransport(sock)
		}
	} else if tc.Protocol == TH_PRO_BUFFER {
		tc.Tbp = thrift.NewTBinaryProtocolFactoryDefault()
		if tlsConf != nil {
			sock, err := thrift.NewTSSLSocketTimeout(hostPort, tlsConf, ct, ct)
			if err != nil {
				return err
			}
			tc.TSSock = sock
			tc.Tbt = thrift.NewTBufferedTransport(sock, 8192)
		} else {
			sock, err := thrift.NewTSocketTimeout(hostPort, ct, ct)
			if err != nil {
				return err
			}
			tc.TSock = sock
			tc.Tbt = thrift.NewTBufferedTransport(sock, 8192)
		}
	}
	return nil
}

func (tc *TConn[T]) Init(addr string, port int, timeout int) error {
	return tc.init(addr, port, timeout, nil)
}

func (tc *TConn[T]) InitThriftExt(addr string, port int, timeout int) error {
	if err := tc.init(addr, port, timeout, nil); err != nil {
		return err
	}
	tc.Tbp = NewThriftExtProtocolClient(tc.Tbp)
	return nil
}

func (tc *TConn[T]) InitTls(addr string, port int, timeout int, tlsConf *tls.Config) error {
	return tc.init(addr, port, timeout, tlsConf)
}

func (tc *TConn[T]) InitThriftExtTls(addr string, port int, timeout int, tlsConf *tls.Config) error {
	if err := tc.init(addr, port, timeout, tlsConf); err != nil {
		return err
	}
	tc.Tbp = NewThriftExtProtocolClient(tc.Tbp)
	return nil
}

func (tc *TConn[T]) Open() error {
	if tc.Protocol == TH_PRO_FRAMED {
		err := tc.Tft.Open()
		if err == nil {
			tc.isOpen = tc.Tft.IsOpen()
		}
		return err
	} else if tc.Protocol == TH_PRO_BUFFER {
		err := tc.Tbt.Open()
		if err == nil {
			tc.isOpen = tc.Tbt.IsOpen()
		}
		return err
	}
	return errors.New("not support")
}

func (tc *TConn[T]) SetTimeOut(ctx context.Context, timeout time.Duration) {
	if tc.TSSock != nil {
		logger.Debug(ctx, "set thrift socket timeout", "socket", tc.TSSock, "timeout", timeout)
		_ = tc.TSSock.SetSocketTimeout(timeout)
		return
	}
	if tc.TSock != nil {
		logger.Debug(ctx, "set thrift socket timeout", "socket", tc.TSock, "timeout", timeout)
		_ = tc.TSock.SetSocketTimeout(timeout)
	}
}

func (tc *TConn[T]) NewThClient(nc NewThriftClient[T]) {
	tc.Nc = nc
	if tc.Protocol == TH_PRO_FRAMED {
		tc.Client = tc.Nc(tc.Tft, tc.Tbp)
	} else if tc.Protocol == TH_PRO_BUFFER {
		tc.Client = tc.Nc(tc.Tbt, tc.Tbp)
	}
}

func (tc *TConn[T]) Close() error {
	var err error
	if tc.Protocol == TH_PRO_FRAMED {
		err = tc.Tft.Close()
		tc.isOpen = tc.Tft.IsOpen()
	} else if tc.Protocol == TH_PRO_BUFFER {
		err = tc.Tbt.Close()
		tc.isOpen = tc.Tbt.IsOpen()
	} else {
		return errors.New("not support")
	}
	// Thrift's IsOpen can close a disconnected socket during its health check.
	// Closing that socket again is successful cleanup, including at pool shutdown.
	if errors.Is(err, net.ErrClosed) {
		return nil
	}
	return err
}

func (tc *TConn[T]) IsOpen() bool {
	if tc.Protocol == TH_PRO_FRAMED {
		tc.isOpen = tc.Tft.IsOpen()
	} else if tc.Protocol == TH_PRO_BUFFER {
		tc.isOpen = tc.Tbt.IsOpen()
	}
	return tc.isOpen
}

func NewTConn[T any](addr string, port int, timeout int, protocol int) *TConn[T] {
	tc := &TConn[T]{}
	tc.Protocol = protocol
	tc.isOpen = false
	tc.Init(addr, port, timeout)
	return tc
}

func CreateThriftFramedConn[T any](ctx context.Context, addr string, port int, timeout int) (c Conn[T], err error) {
	conn := NewTConn[T](addr, port, timeout, TH_PRO_FRAMED)
	err = conn.Open()
	c = conn
	return c, err
}

func CreateThriftFramedConnThriftExt[T any](ctx context.Context, addr string, port int, timeout int) (c Conn[T], err error) {
	tc := &TConn[T]{}
	tc.Protocol = TH_PRO_FRAMED
	tc.isOpen = false
	tc.InitThriftExt(addr, port, timeout)
	err = tc.Open()
	c = tc
	return c, err
}

func CreateThriftBufferConn[T any](ctx context.Context, addr string, port int, timeout int) (c Conn[T], err error) {
	logger.Debug(ctx, "create thrift buffer connection", "stage", "start", "addr", addr, "port", port, "timeout_ms", timeout)
	conn := NewTConn[T](addr, port, timeout, TH_PRO_BUFFER)
	logger.Debug(ctx, "create thrift buffer connection", "stage", "created", "addr", conn.Addr, "port", conn.Port, "timeout_ms", conn.TimeOut, "protocol", conn.Protocol)
	err = conn.Open()
	logger.Debug(ctx, "create thrift buffer connection", "stage", "opened", "err", err)
	c = conn
	return c, err
}

func CreateThriftBufferConnThriftExt[T any](ctx context.Context, addr string, port int, timeout int) (c Conn[T], err error) {
	tc := &TConn[T]{}
	tc.Protocol = TH_PRO_BUFFER
	tc.isOpen = false
	tc.InitThriftExt(addr, port, timeout)
	err = tc.Open()
	c = tc
	return c, err
}

func CreateThriftFramedConnTls[T any](ctx context.Context, addr string, port int, timeout int, tlsConf *tls.Config) (c Conn[T], err error) {
	tc := &TConn[T]{}
	tc.Protocol = TH_PRO_FRAMED
	tc.isOpen = false
	if err = tc.InitTls(addr, port, timeout, tlsConf); err != nil {
		return nil, err
	}
	err = tc.Open()
	c = tc
	return c, err
}

func CreateThriftFramedConnThriftExtTls[T any](ctx context.Context, addr string, port int, timeout int, tlsConf *tls.Config) (c Conn[T], err error) {
	tc := &TConn[T]{}
	tc.Protocol = TH_PRO_FRAMED
	tc.isOpen = false
	if err = tc.InitThriftExtTls(addr, port, timeout, tlsConf); err != nil {
		return nil, err
	}
	err = tc.Open()
	c = tc
	return c, err
}

func CreateThriftBufferConnTls[T any](ctx context.Context, addr string, port int, timeout int, tlsConf *tls.Config) (c Conn[T], err error) {
	tc := &TConn[T]{}
	tc.Protocol = TH_PRO_BUFFER
	tc.isOpen = false
	if err = tc.InitTls(addr, port, timeout, tlsConf); err != nil {
		return nil, err
	}
	err = tc.Open()
	c = tc
	return c, err
}

func CreateThriftBufferConnThriftExtTls[T any](ctx context.Context, addr string, port int, timeout int, tlsConf *tls.Config) (c Conn[T], err error) {
	tc := &TConn[T]{}
	tc.Protocol = TH_PRO_BUFFER
	tc.isOpen = false
	if err = tc.InitThriftExtTls(addr, port, timeout, tlsConf); err != nil {
		return nil, err
	}
	err = tc.Open()
	c = tc
	return c, err
}

func ThriftCall[T any](ctx context.Context, pc *PoolConn[T], method string, arguments ...interface{}) (interface{}, error) {
	var err error
	err = nil
	//c := reflect.ValueOf(client)
	tconn := pc.Gc.(*TConn[T])
	c := reflect.ValueOf(tconn.Client)
	starttime := time.Now().UnixNano()
	//defer pc.Close(ctx, err)
	defer func() {
		endTime := time.Now().UnixNano()
		logger.Info(ctx, "thrift rpc call",
			"func", "ThriftCallFramed",
			"module", c.Elem().Type().Name(),
			"method", method,
			"addr", tconn.Addr,
			"port", tconn.Port,
			"timeout_ms", tconn.TimeOut,
			"cost_us", (endTime-starttime)/1000,
			"err", err)
	}()
	function := c.MethodByName(method)
	if !function.IsValid() || function.IsNil() {
		return nil, errors.New("method not found")
	}

	if need := function.Type().NumIn(); need != len(arguments)+1 {
		return nil, errors.New(fmt.Sprintf("arguments number not match, need %d but got %d", need, len(arguments)))
	}

	//callArgs := make([]reflect.Value, len(arguments))
	callArgs := make([]reflect.Value, 0)
	callArgs = append(callArgs, reflect.ValueOf(ctx))
	for _, arg := range arguments {
		//callArgs[i] = reflect.ValueOf(arg)
		callArgs = append(callArgs, reflect.ValueOf(arg))
	}

	var rets []interface{}
	for _, arg := range function.Call(callArgs) {
		rets = append(rets, arg.Interface())
	}
	retlen := len(rets)
	if retlen == 1 && rets[0] != nil {
		err = rets[0].(error)
	} else if rets[1] != nil {
		err = rets[1].(error)
	}
	if retlen == 1 {
		return nil, err
	} else {
		return rets[0], err
	}
}

func ThriftCall2[T any](ctx context.Context, pc *PoolConn[T], fn interface{}, params ...interface{}) (interface{}, error) {
	var err error
	err = nil

	tconn := pc.Gc.(*TConn[T])
	starttime := time.Now().UnixNano()
	//defer pc.Close(ctx, err)
	defer func() {
		endTime := time.Now().UnixNano()
		logger.Info(ctx, "thrift rpc call",
			"func", "ThriftCall",
			"method", fn,
			"addr", tconn.Addr,
			"port", tconn.Port,
			"timeout_ms", tconn.TimeOut,
			"cost_us", (endTime-starttime)/1000,
			"err", err)
	}()

	v := reflect.ValueOf(fn)
	if len(params) != v.Type().NumIn()-1 {
		return nil, errors.New("The number of params is not adapted.")
		//return
	}
	//in := make([]reflect.Value, len(params))
	in := make([]reflect.Value, 0)
	//in := make([]reflect.Value, len(params)+1)
	in = append(in, reflect.ValueOf(ctx))
	for _, param := range params {
		//in[k] = reflect.ValueOf(param)
		in = append(in, reflect.ValueOf(param))
	}

	logger.Debug(ctx, "prepare thrift rpc arguments", "count", len(in))
	var rets []interface{}
	for _, arg := range v.Call(in) {
		rets = append(rets, arg.Interface())
	}

	retlen := len(rets)
	if retlen == 1 && rets[0] != nil {
		err = rets[0].(error)
	} else if rets[1] != nil {
		err = rets[1].(error)
	}
	if retlen == 1 {
		return nil, err
	} else {
		return rets[0], err
	}
}
