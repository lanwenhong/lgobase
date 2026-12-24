package gpool

import (
	"context"
	"testing"
)

func TestGpoolIdleReuseOrder(t *testing.T) {
	for _, tt := range []struct {
		name     string
		fifo     bool
		legacy   bool
		selector bool
	}{
		{name: "default LIFO"},
		{name: "explicit FIFO", fifo: true},
		{name: "legacy initializer defaults to LIFO", legacy: true},
		{name: "selector defaults to LIFO", selector: true},
		{name: "selector explicit FIFO", selector: true, fifo: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			var created []*internalTestConn
			conf := &GPoolConfig[internalTestClient]{
				Addrs:        "test:1234/1000",
				MaxConns:     3,
				MaxIdleConns: 3,
				PoolFIFO:     tt.fifo,
				Cfunc: func(context.Context, string, int, int) (Conn[internalTestClient], error) {
					conn := &internalTestConn{}
					_ = conn.Open()
					created = append(created, conn)
					return conn, nil
				},
			}
			pool := &Gpool[internalTestClient]{}
			switch {
			case tt.selector:
				selector, err := NewRpcPoolSelectorWithError(ctx, conf)
				if err != nil {
					t.Fatal(err)
				}
				pool = selector.Slist[0].(*RpcSvr[internalTestClient]).Gp
				t.Cleanup(func() {
					if err := selector.Close(ctx); err != nil {
						t.Errorf("selector Close() error = %v", err)
					}
				})
			case tt.legacy:
				pool.GpoolInit("test", 1234, 1000, 3, 3, 0, conf.Cfunc, nil)
			default:
				pool.GpoolInit2(ctx, "test", 1234, 1000, conf)
			}
			t.Cleanup(func() {
				if err := pool.Close(ctx); err != nil {
					t.Errorf("Close() error = %v", err)
				}
				for i, conn := range created {
					if n := conn.closeCalls.Load(); n != 1 {
						t.Errorf("connection %d closed %d times, want 1", i, n)
					}
				}
			})
			if len(created) != 3 {
				t.Fatalf("created %d connections, want 3", len(created))
			}

			// Hold all three connections to check the initial selection order.
			var borrowed []*PoolConn[internalTestClient]
			for i := 0; i < 3; i++ {
				pc, err := pool.Get(ctx)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { pc.Close(ctx) })
				borrowed = append(borrowed, pc)
				want := i
				if !tt.fifo {
					want = 2 - i
				}
				if pc.Gc != created[want] {
					t.Fatalf("initial borrow %d got %p, want %p", i, pc.Gc, created[want])
				}
			}
			for _, pc := range borrowed {
				pc.Close(ctx)
			}
			// Serial calls should keep one connection hot under LIFO, while FIFO
			// continues rotating through all three idle connections.
			for i := 0; i < 6; i++ {
				pc, err := pool.Get(ctx)
				if err != nil {
					t.Fatal(err)
				}
				want := borrowed[2]
				if tt.fifo {
					want = borrowed[i%3]
				}
				pc.Close(ctx)
				if pc != want {
					t.Fatalf("serial borrow %d got %p, want %p", i, pc, want)
				}
			}
			assertInternalPoolState(t, pool, 3, 0)
			if len(created) != 3 {
				t.Fatalf("reuse created extra connections: got %d, want 3", len(created))
			}
		})
	}
}

func TestGpoolLIFOReusesRecentConnectionWhenOldestIsClosed(t *testing.T) {
	ctx := context.Background()
	for _, fifo := range []bool{false, true} {
		name := "LIFO"
		if fifo {
			name = "FIFO"
		}
		t.Run(name, func(t *testing.T) {
			var created []*internalTestConn
			conf := &GPoolConfig[internalTestClient]{
				MaxConns:     3,
				MaxIdleConns: 3,
				PoolFIFO:     fifo,
				Cfunc: func(context.Context, string, int, int) (Conn[internalTestClient], error) {
					conn := &internalTestConn{}
					_ = conn.Open()
					created = append(created, conn)
					return conn, nil
				},
			}
			pool := &Gpool[internalTestClient]{}
			pool.GpoolInit2(ctx, "test", 1234, 1000, conf)
			t.Cleanup(func() {
				if err := pool.Close(ctx); err != nil {
					t.Errorf("Close() error = %v", err)
				}
			})
			// Simulate the peer closing an older, unused connection while the
			// newest idle connection remains available for immediate reuse.
			created[0].open.Store(false)
			pc, err := pool.Get(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer pc.Close(ctx)
			if fifo {
				if len(created) != 4 || pc.Gc != created[3] {
					t.Fatal("FIFO did not replace the closed oldest connection")
				}
			} else if len(created) != 3 || pc.Gc != created[2] {
				t.Fatal("LIFO did not reuse the newest connection without reconnecting")
			}
		})
	}
}
