package middleware_test

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/lanwenhong/lgobase/orm"
	"github.com/lanwenhong/lgobase/web"
	"github.com/lanwenhong/lgobase/web/middleware"
)

func TestRequestIDValidatesAndPropagatesID(t *testing.T) {
	engine := web.New()
	engine.Use(middleware.RequestID())
	if err := engine.GET("/id", func(c *web.Context) {
		requestID := middleware.GetRequestID(c.RequestContext())
		if requestID == "" || strings.ContainsAny(requestID, "\r\n") {
			t.Fatalf("request id = %q", requestID)
		}
		if err := c.NoContent(http.StatusNoContent); err != nil {
			t.Fatal(err)
		}
	}); err != nil {
		t.Fatal(err)
	}
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/id", nil)
	request.Header.Set(middleware.RequestIDHeader, "bad id\nvalue")
	engine.ServeHTTP(recorder, request)
	requestID := recorder.Header().Get(middleware.RequestIDHeader)
	if requestID == "" || requestID == "bad id\nvalue" || strings.ContainsAny(requestID, "\r\n") {
		t.Fatalf("response request id = %q", requestID)
	}
}

func TestRecoveryHidesPanicValue(t *testing.T) {
	engine := web.New()
	engine.Use(middleware.Recovery())
	if err := engine.GET("/panic", func(c *web.Context) {
		panic("secret panic value")
	}); err != nil {
		t.Fatal(err)
	}
	recorder := httptest.NewRecorder()
	engine.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/panic", nil))
	if recorder.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d", recorder.Code)
	}
	if strings.Contains(recorder.Body.String(), "secret panic value") {
		t.Fatal("panic value leaked into response")
	}
}

func TestTimeoutPropagatesCancellationAndWrites504(t *testing.T) {
	engine := web.New()
	engine.Use(middleware.Timeout(10 * time.Millisecond))
	if err := engine.GET("/slow", func(c *web.Context) {
		<-c.RequestContext().Done()
	}); err != nil {
		t.Fatal(err)
	}
	recorder := httptest.NewRecorder()
	engine.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/slow", nil))
	if recorder.Code != http.StatusGatewayTimeout {
		t.Fatalf("status = %d", recorder.Code)
	}
}

func TestTimeoutLeavesSuccessfulResponseUntouched(t *testing.T) {
	engine := web.New()
	engine.Use(middleware.Timeout(time.Second))
	if err := engine.GET("/fast", func(c *web.Context) {
		if err := c.String(http.StatusOK, "ok"); err != nil {
			t.Fatal(err)
		}
	}); err != nil {
		t.Fatal(err)
	}
	recorder := httptest.NewRecorder()
	engine.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/fast", nil))
	if recorder.Code != http.StatusOK || recorder.Body.String() != "ok" {
		t.Fatalf("response = %d %q", recorder.Code, recorder.Body.String())
	}
}

func TestRecoveryDoesNotReplaceCommittedResponse(t *testing.T) {
	engine := web.New()
	engine.Use(middleware.Recovery())
	if err := engine.GET("/partial", func(c *web.Context) {
		if err := c.String(http.StatusOK, "partial"); err != nil {
			t.Fatal(err)
		}
		panic(errors.New("after commit"))
	}); err != nil {
		t.Fatal(err)
	}
	recorder := httptest.NewRecorder()
	engine.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/partial", nil))
	if recorder.Code != http.StatusOK || recorder.Body.String() != "partial" {
		t.Fatalf("response = %d %q", recorder.Code, recorder.Body.String())
	}
}

func TestTraceContextPropagatesSafeValues(t *testing.T) {
	engine := web.New()
	engine.Use(middleware.TraceContext())
	if err := engine.GET("/trace", func(c *web.Context) {
		if middleware.GetTraceID(c.RequestContext()) == "" {
			t.Fatal("trace id was not propagated")
		}
		if value, ok := c.Get("trace_id"); !ok || value == nil {
			t.Fatal("trace id was not stored in context values")
		}
		if got := c.RequestContext().Value("client_service"); got != "orders" {
			t.Fatalf("client service = %v", got)
		}
		if got := c.RequestContext().Value("trace_depth"); got != "2" {
			t.Fatalf("trace depth = %v", got)
		}
		if err := c.NoContent(http.StatusNoContent); err != nil {
			t.Fatal(err)
		}
	}); err != nil {
		t.Fatal(err)
	}
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/trace", nil)
	request.Header.Set(middleware.TraceIDHeader, "bad trace id\nvalue")
	request.Header.Set(middleware.ClientServiceHeader, "orders")
	request.Header.Set(middleware.TraceDepthHeader, "2")
	engine.ServeHTTP(recorder, request)
	if recorder.Header().Get(middleware.TraceIDHeader) == "" || strings.ContainsAny(recorder.Header().Get(middleware.TraceIDHeader), "\r\n") {
		t.Fatalf("trace response header = %q", recorder.Header().Get(middleware.TraceIDHeader))
	}
}

func TestWithORMInjectsExplicitRequestDependencies(t *testing.T) {
	db := &orm.DB{}
	router := &orm.Router{}
	engine := web.New()
	engine.Use(middleware.WithORM(db, router))
	if err := engine.GET("/db", func(c *web.Context) {
		gotDB, ok := c.DB()
		if !ok || gotDB != db {
			t.Fatal("database was not injected")
		}
		gotRouter, ok := c.Router()
		if !ok || gotRouter != router {
			t.Fatal("router was not injected")
		}
		if contextDB, ok := web.DBFromContext(c.RequestContext()); !ok || contextDB != db {
			t.Fatal("database was not propagated to request context")
		}
		if contextRouter, ok := web.RouterFromContext(c.RequestContext()); !ok || contextRouter != router {
			t.Fatal("router was not propagated to request context")
		}
		if err := c.NoContent(http.StatusNoContent); err != nil {
			t.Fatal(err)
		}
	}); err != nil {
		t.Fatal(err)
	}
	engine.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/db", nil))
}
