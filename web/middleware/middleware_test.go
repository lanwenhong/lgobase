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

func TestCORSAllowsConfiguredOriginAndPreflight(t *testing.T) {
	handler, err := middleware.NewCORS(middleware.CORSConfig{
		AllowedOrigins:   []string{"https://app.example.com"},
		AllowedMethods:   []string{http.MethodGet, http.MethodPost},
		AllowedHeaders:   []string{"Content-Type", "X-Request-ID"},
		ExposedHeaders:   []string{"X-Request-ID"},
		AllowCredentials: true,
		MaxAge:           10 * time.Minute,
	})
	if err != nil {
		t.Fatal(err)
	}
	engine := web.New()
	engine.Use(handler)
	if err := engine.POST("/orders", func(c *web.Context) { _ = c.String(http.StatusCreated, "ok") }); err != nil {
		t.Fatal(err)
	}

	preflight := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodOptions, "/orders", nil)
	request.Header.Set("Origin", "https://app.example.com")
	request.Header.Set("Access-Control-Request-Method", http.MethodPost)
	request.Header.Set("Access-Control-Request-Headers", "content-type, x-request-id")
	engine.ServeHTTP(preflight, request)
	if preflight.Code != http.StatusNoContent || preflight.Body.Len() != 0 {
		t.Fatalf("preflight response = %d %q", preflight.Code, preflight.Body.String())
	}
	if preflight.Header().Get("Access-Control-Allow-Origin") != "https://app.example.com" || preflight.Header().Get("Access-Control-Allow-Credentials") != "true" {
		t.Fatalf("preflight CORS headers = %#v", preflight.Header())
	}
	if preflight.Header().Get("Access-Control-Allow-Methods") != "GET, POST" || preflight.Header().Get("Access-Control-Max-Age") != "600" {
		t.Fatalf("preflight policy headers = %#v", preflight.Header())
	}

	actual := httptest.NewRecorder()
	request = httptest.NewRequest(http.MethodPost, "/orders", nil)
	request.Header.Set("Origin", "https://app.example.com")
	engine.ServeHTTP(actual, request)
	if actual.Code != http.StatusCreated || actual.Header().Get("Access-Control-Expose-Headers") != "X-Request-Id" {
		t.Fatalf("actual response = %d %#v", actual.Code, actual.Header())
	}
}

func TestCORSRejectsUntrustedOriginAndHeader(t *testing.T) {
	engine := web.New()
	engine.Use(middleware.CORS(middleware.CORSConfig{
		AllowedOrigins: []string{"https://app.example.com"},
		AllowedMethods: []string{http.MethodGet},
		AllowedHeaders: []string{"Content-Type"},
	}))
	if err := engine.GET("/orders", func(c *web.Context) { _ = c.NoContent(http.StatusNoContent) }); err != nil {
		t.Fatal(err)
	}
	for _, request := range []*http.Request{
		func() *http.Request {
			r := httptest.NewRequest(http.MethodOptions, "/orders", nil)
			r.Header.Set("Origin", "https://evil.example.com")
			r.Header.Set("Access-Control-Request-Method", http.MethodGet)
			return r
		}(),
		func() *http.Request {
			r := httptest.NewRequest(http.MethodOptions, "/orders", nil)
			r.Header.Set("Origin", "https://app.example.com")
			r.Header.Set("Access-Control-Request-Method", http.MethodGet)
			r.Header.Set("Access-Control-Request-Headers", "X-Not-Allowed")
			return r
		}(),
	} {
		recorder := httptest.NewRecorder()
		engine.ServeHTTP(recorder, request)
		if recorder.Code != http.StatusForbidden {
			t.Fatalf("denied preflight status = %d body=%q", recorder.Code, recorder.Body.String())
		}
	}
}

func TestCORSRejectsCredentialsWithWildcardOrigin(t *testing.T) {
	if _, err := middleware.NewCORS(middleware.CORSConfig{
		AllowedOrigins:   []string{"*"},
		AllowCredentials: true,
	}); !errors.Is(err, middleware.ErrInvalidCORSConfig) {
		t.Fatalf("wildcard credentials error = %v", err)
	}
}
