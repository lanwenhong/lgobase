package server_test

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/lanwenhong/lgobase/web/server"
)

func TestNewAppliesSecureDefaults(t *testing.T) {
	handler := http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.WriteHeader(http.StatusNoContent)
	})
	instance, err := server.New(handler, server.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if instance.Config().ReadHeaderTimeout <= 0 || instance.Config().ReadTimeout <= 0 || instance.Config().WriteTimeout <= 0 || instance.Config().IdleTimeout <= 0 || instance.Config().MaxHeaderBytes <= 0 {
		t.Fatalf("insecure zero defaults = %#v", instance.Config())
	}
	if instance.HTTPServer().Handler == nil {
		t.Fatal("underlying handler is nil")
	}
}

func TestNewRejectsUnsafeTLSAndInvalidTimeout(t *testing.T) {
	handler := http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {})
	if _, err := server.New(handler, server.Config{ReadTimeout: -time.Second}); !errors.Is(err, server.ErrInvalidTimeout) {
		t.Fatalf("timeout error = %v", err)
	}
	if _, err := server.New(handler, server.Config{TLSConfig: &tls.Config{InsecureSkipVerify: true}}); !errors.Is(err, server.ErrInvalidTLS) {
		t.Fatalf("TLS error = %v", err)
	}
}

func TestServeAndShutdown(t *testing.T) {
	instance, err := server.New(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		_, _ = writer.Write([]byte("ok"))
	}), server.Config{Addr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	serveErr := make(chan error, 1)
	go func() { serveErr <- instance.Serve(listener) }()
	client := &http.Client{Timeout: time.Second}
	var response *http.Response
	for attempt := 0; attempt < 20; attempt++ {
		response, err = client.Get("http://" + listener.Addr().String())
		if err == nil {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if err := instance.ShutdownWithTimeout(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-serveErr:
		if !errors.Is(err, http.ErrServerClosed) {
			t.Fatalf("serve error = %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("server did not stop")
	}
}

func TestProxyHeadersRequireTrustedPeer(t *testing.T) {
	request := httptest.NewRequest(http.MethodGet, "/", nil)
	request.RemoteAddr = "198.51.100.10:1234"
	request.Header.Set("X-Forwarded-For", "203.0.113.8")
	if got := server.ClientIP(request, nil); got != "198.51.100.10" {
		t.Fatalf("untrusted client IP = %q", got)
	}
	trusted, err := server.ParseTrustedProxies([]string{"198.51.100.0/24"})
	if err != nil {
		t.Fatal(err)
	}
	if got := server.ClientIP(request, trusted); got != "203.0.113.8" {
		t.Fatalf("trusted client IP = %q", got)
	}
}

func TestShutdownNilContextIsSafe(t *testing.T) {
	instance, err := server.New(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {}), server.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := instance.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
}
