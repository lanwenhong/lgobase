package integration_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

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
