package integration_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/lanwenhong/lgobase/web"
	"github.com/lanwenhong/lgobase/web/middleware"
)

func BenchmarkRouteJSON(b *testing.B) {
	engine := web.New()
	engine.Use(middleware.RequestID())
	if err := engine.GET("/health/:id", func(c *web.Context) {
		_ = c.JSON(http.StatusOK, map[string]string{"status": "ok", "id": c.Param("id")})
	}); err != nil {
		b.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodGet, "/health/42", nil)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		recorder := httptest.NewRecorder()
		engine.ServeHTTP(recorder, request)
		if recorder.Code != http.StatusOK {
			b.Fatalf("status = %d", recorder.Code)
		}
	}
}

func BenchmarkRouteMiddlewareChain(b *testing.B) {
	engine := web.New()
	// Access logging writes to the configured application sink and would make
	// this CPU benchmark measure I/O. Logging behavior is covered by integration
	// tests separately.
	engine.Use(middleware.Recovery(), middleware.RequestID(), middleware.TraceContext())
	if err := engine.GET("/health", func(c *web.Context) { _ = c.NoContent(http.StatusNoContent) }); err != nil {
		b.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodGet, "/health", nil)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		recorder := httptest.NewRecorder()
		engine.ServeHTTP(recorder, request)
		if recorder.Code != http.StatusNoContent {
			b.Fatalf("status = %d", recorder.Code)
		}
	}
}

func BenchmarkLgoComparableRouteJSON(b *testing.B) {
	engine := comparableLgoEngine(false)
	request := httptest.NewRequest(http.MethodGet, "/health/42", nil)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		recorder := httptest.NewRecorder()
		engine.ServeHTTP(recorder, request)
		if recorder.Code != http.StatusOK {
			b.Fatalf("status = %d", recorder.Code)
		}
	}
}

func BenchmarkGinComparableRouteJSON(b *testing.B) {
	engine := comparableGinEngine(false)
	request := httptest.NewRequest(http.MethodGet, "/health/42", nil)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		recorder := httptest.NewRecorder()
		engine.ServeHTTP(recorder, request)
		if recorder.Code != http.StatusOK {
			b.Fatalf("status = %d", recorder.Code)
		}
	}
}

func BenchmarkLgoComparableMiddlewareChain(b *testing.B) {
	engine := comparableLgoEngine(true)
	request := httptest.NewRequest(http.MethodGet, "/health/42", nil)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		recorder := httptest.NewRecorder()
		engine.ServeHTTP(recorder, request)
		if recorder.Code != http.StatusOK {
			b.Fatalf("status = %d", recorder.Code)
		}
	}
}

func BenchmarkGinComparableMiddlewareChain(b *testing.B) {
	engine := comparableGinEngine(true)
	request := httptest.NewRequest(http.MethodGet, "/health/42", nil)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		recorder := httptest.NewRecorder()
		engine.ServeHTTP(recorder, request)
		if recorder.Code != http.StatusOK {
			b.Fatalf("status = %d", recorder.Code)
		}
	}
}

func comparableLgoEngine(withMiddleware bool) *web.Engine {
	engine := web.New()
	if withMiddleware {
		engine.Use(middleware.Recovery(), middleware.RequestID(), middleware.TraceContext())
	}
	if err := engine.GET("/health/:id", func(c *web.Context) {
		_ = c.JSON(http.StatusOK, map[string]string{"status": "ok", "id": c.Param("id")})
	}); err != nil {
		panic(err)
	}
	return engine
}

func comparableGinEngine(withMiddleware bool) *gin.Engine {
	gin.SetMode(gin.ReleaseMode)
	engine := gin.New()
	if withMiddleware {
		engine.Use(gin.Recovery(), ginRequestID(), ginTraceContext())
	}
	engine.GET("/health/:id", func(c *gin.Context) {
		c.JSON(http.StatusOK, map[string]string{"status": "ok", "id": c.Param("id")})
	})
	return engine
}

func ginRequestID() gin.HandlerFunc {
	return func(c *gin.Context) {
		requestID := c.GetHeader("X-Request-ID")
		if requestID == "" {
			requestID = uuid.NewString()
		}
		requestContext := context.WithValue(c.Request.Context(), ginRequestIDKey{}, requestID)
		requestContext = context.WithValue(requestContext, "request_id", requestID)
		c.Request = c.Request.WithContext(requestContext)
		c.Header("X-Request-ID", requestID)
		c.Set("request_id", requestID)
		c.Next()
	}
}

func ginTraceContext() gin.HandlerFunc {
	return func(c *gin.Context) {
		traceID := c.GetHeader("X-Trace-ID")
		if traceID == "" {
			traceID = uuid.NewString()
		}
		requestContext := context.WithValue(c.Request.Context(), ginTraceIDKey{}, traceID)
		requestContext = context.WithValue(requestContext, "trace_id", traceID)
		c.Request = c.Request.WithContext(requestContext)
		c.Header("X-Trace-ID", traceID)
		c.Set("trace_id", traceID)
		c.Next()
	}
}

type ginRequestIDKey struct{}
type ginTraceIDKey struct{}
