package integration_test

import (
	"bytes"
	"context"
	"html/template"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	gingzip "github.com/gin-contrib/gzip"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/lanwenhong/lgobase/orm"
	"github.com/lanwenhong/lgobase/web"
	"github.com/lanwenhong/lgobase/web/binding"
	"github.com/lanwenhong/lgobase/web/middleware"
	"github.com/lanwenhong/lgobase/web/render"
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

func BenchmarkLgoTimeoutMiddleware(b *testing.B) {
	engine := web.New()
	engine.Use(middleware.Timeout(time.Hour))
	if err := engine.GET("/health", func(c *web.Context) { c.Status(http.StatusNoContent) }); err != nil {
		b.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodGet, "/health", nil)
	writer := newBenchmarkResponseWriter()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		writer.reset()
		engine.ServeHTTP(writer, request)
		if writer.status != http.StatusNoContent {
			b.Fatalf("status = %d", writer.status)
		}
	}
}

func BenchmarkGinTimeoutMiddleware(b *testing.B) {
	gin.SetMode(gin.ReleaseMode)
	engine := gin.New()
	engine.Use(func(c *gin.Context) {
		requestContext, cancel := context.WithTimeout(c.Request.Context(), time.Hour)
		defer cancel()
		c.Request = c.Request.WithContext(requestContext)
		c.Next()
	})
	engine.GET("/health", func(c *gin.Context) { c.Status(http.StatusNoContent) })
	request := httptest.NewRequest(http.MethodGet, "/health", nil)
	writer := newBenchmarkResponseWriter()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		writer.reset()
		engine.ServeHTTP(writer, request)
		if writer.status != http.StatusNoContent {
			b.Fatalf("status = %d", writer.status)
		}
	}
}

func BenchmarkLgoMetadataORMContext(b *testing.B) {
	engine := web.New()
	engine.Use(middleware.RequestID(), middleware.TraceContext(), middleware.WithORM(&orm.DB{}, &orm.Router{}))
	if err := engine.GET("/health", func(c *web.Context) { c.Status(http.StatusNoContent) }); err != nil {
		b.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodGet, "/health", nil)
	request.Header.Set(middleware.RequestIDHeader, "request-id")
	request.Header.Set(middleware.TraceIDHeader, "trace-id")
	writer := newBenchmarkResponseWriter()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		writer.reset()
		engine.ServeHTTP(writer, request)
		if writer.status != http.StatusNoContent {
			b.Fatalf("status = %d", writer.status)
		}
	}
}

func BenchmarkGinMetadataORMContext(b *testing.B) {
	gin.SetMode(gin.ReleaseMode)
	engine := gin.New()
	engine.Use(func(c *gin.Context) {
		requestContext := c.Request.Context()
		requestID := c.GetHeader(middleware.RequestIDHeader)
		traceID := c.GetHeader(middleware.TraceIDHeader)
		requestContext = context.WithValue(requestContext, "request_id", requestID)
		requestContext = context.WithValue(requestContext, "trace_id", traceID)
		requestContext = context.WithValue(requestContext, "db", &orm.DB{})
		requestContext = context.WithValue(requestContext, "router", &orm.Router{})
		c.Request = c.Request.WithContext(requestContext)
		c.Header(middleware.RequestIDHeader, requestID)
		c.Header(middleware.TraceIDHeader, traceID)
		c.Next()
	})
	engine.GET("/health", func(c *gin.Context) { c.Status(http.StatusNoContent) })
	request := httptest.NewRequest(http.MethodGet, "/health", nil)
	request.Header.Set(middleware.RequestIDHeader, "request-id")
	request.Header.Set(middleware.TraceIDHeader, "trace-id")
	writer := newBenchmarkResponseWriter()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		writer.reset()
		engine.ServeHTTP(writer, request)
		if writer.status != http.StatusNoContent {
			b.Fatalf("status = %d", writer.status)
		}
	}
}

func BenchmarkLgoORMMiddlewareChain(b *testing.B) {
	engine := web.New()
	engine.Use(middleware.WithORM(&orm.DB{}, &orm.Router{}))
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

func BenchmarkLgoParallelRouteJSON(b *testing.B) {
	engine := comparableLgoEngine(false)
	request := httptest.NewRequest(http.MethodGet, "/health/42", nil)
	b.ReportAllocs()
	b.RunParallel(func(pb *testing.PB) {
		writer := newBenchmarkResponseWriter()
		for pb.Next() {
			writer.reset()
			engine.ServeHTTP(writer, request)
			if writer.status != http.StatusOK {
				b.Fatalf("status = %d", writer.status)
			}
		}
	})
}

func BenchmarkGinParallelRouteJSON(b *testing.B) {
	engine := comparableGinEngine(false)
	request := httptest.NewRequest(http.MethodGet, "/health/42", nil)
	b.ReportAllocs()
	b.RunParallel(func(pb *testing.PB) {
		writer := newBenchmarkResponseWriter()
		for pb.Next() {
			writer.reset()
			engine.ServeHTTP(writer, request)
			if writer.status != http.StatusOK {
				b.Fatalf("status = %d", writer.status)
			}
		}
	})
}

func BenchmarkLgoParallelMiddlewareChain(b *testing.B) {
	engine := comparableLgoEngine(true)
	request := httptest.NewRequest(http.MethodGet, "/health/42", nil)
	b.ReportAllocs()
	b.RunParallel(func(pb *testing.PB) {
		writer := newBenchmarkResponseWriter()
		for pb.Next() {
			writer.reset()
			engine.ServeHTTP(writer, request)
			if writer.status != http.StatusOK {
				b.Fatalf("status = %d", writer.status)
			}
		}
	})
}

func BenchmarkGinParallelMiddlewareChain(b *testing.B) {
	engine := comparableGinEngine(true)
	request := httptest.NewRequest(http.MethodGet, "/health/42", nil)
	b.ReportAllocs()
	b.RunParallel(func(pb *testing.PB) {
		writer := newBenchmarkResponseWriter()
		for pb.Next() {
			writer.reset()
			engine.ServeHTTP(writer, request)
			if writer.status != http.StatusOK {
				b.Fatalf("status = %d", writer.status)
			}
		}
	})
}

func BenchmarkLgoStringResponse(b *testing.B) {
	engine := web.New()
	if err := engine.GET("/health", func(c *web.Context) {
		if err := c.String(http.StatusOK, "ok"); err != nil {
			b.Fatal(err)
		}
	}); err != nil {
		b.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodGet, "/health", nil)
	writer := newStringBenchmarkResponseWriter()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		writer.reset()
		engine.ServeHTTP(writer, request)
		if writer.status != http.StatusOK {
			b.Fatalf("status = %d", writer.status)
		}
	}
}

func BenchmarkGinStringResponse(b *testing.B) {
	gin.SetMode(gin.ReleaseMode)
	engine := gin.New()
	engine.GET("/health", func(c *gin.Context) { c.String(http.StatusOK, "ok") })
	request := httptest.NewRequest(http.MethodGet, "/health", nil)
	writer := newStringBenchmarkResponseWriter()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		writer.reset()
		engine.ServeHTTP(writer, request)
		if writer.status != http.StatusOK {
			b.Fatalf("status = %d", writer.status)
		}
	}
}

func BenchmarkLgoGzipResponse(b *testing.B) {
	engine := web.New()
	engine.Use(middleware.Gzip())
	if err := engine.GET("/gzip", func(c *web.Context) {
		_ = c.String(http.StatusOK, benchmarkGzipBody)
	}); err != nil {
		b.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodGet, "/gzip", nil)
	request.Header.Set("Accept-Encoding", "gzip")
	writer := newBenchmarkResponseWriter()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		writer.reset()
		engine.ServeHTTP(writer, request)
		if writer.status != http.StatusOK {
			b.Fatalf("status = %d", writer.status)
		}
	}
}

func BenchmarkGinEquivalentGzipResponse(b *testing.B) {
	gin.SetMode(gin.ReleaseMode)
	engine := gin.New()
	engine.Use(gingzip.Gzip(gingzip.DefaultCompression))
	engine.GET("/gzip", func(c *gin.Context) { c.String(http.StatusOK, benchmarkGzipBody) })
	request := httptest.NewRequest(http.MethodGet, "/gzip", nil)
	request.Header.Set("Accept-Encoding", "gzip")
	writer := newBenchmarkResponseWriter()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		writer.reset()
		engine.ServeHTTP(writer, request)
		if writer.status != http.StatusOK {
			b.Fatalf("status = %d", writer.status)
		}
	}
}

func BenchmarkLgoHTMLResponse(b *testing.B) {
	templates, err := render.New(template.Must(template.New("index.html").Parse(`<h1>{{.Name}}</h1>`)))
	if err != nil {
		b.Fatal(err)
	}
	engine := web.New()
	if err := engine.SetTemplates(templates); err != nil {
		b.Fatal(err)
	}
	if err := engine.GET("/html", func(c *web.Context) {
		if err := c.HTML(http.StatusOK, "index.html", benchmarkHTMLData); err != nil {
			b.Fatal(err)
		}
	}); err != nil {
		b.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodGet, "/html", nil)
	writer := newBenchmarkResponseWriter()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		writer.reset()
		engine.ServeHTTP(writer, request)
		if writer.status != http.StatusOK {
			b.Fatalf("status = %d", writer.status)
		}
	}
}

func BenchmarkGinHTMLResponse(b *testing.B) {
	gin.SetMode(gin.ReleaseMode)
	engine := gin.New()
	engine.SetHTMLTemplate(template.Must(template.New("index.html").Parse(`<h1>{{.Name}}</h1>`)))
	engine.GET("/html", func(c *gin.Context) { c.HTML(http.StatusOK, "index.html", benchmarkHTMLData) })
	request := httptest.NewRequest(http.MethodGet, "/html", nil)
	writer := newBenchmarkResponseWriter()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		writer.reset()
		engine.ServeHTTP(writer, request)
		if writer.status != http.StatusOK {
			b.Fatalf("status = %d", writer.status)
		}
	}
}

func BenchmarkLgoRedirectResponse(b *testing.B) {
	engine := web.New()
	if err := engine.GET("/old", func(c *web.Context) {
		if err := c.Redirect(http.StatusFound, "/new?from=old"); err != nil {
			b.Fatal(err)
		}
	}); err != nil {
		b.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodGet, "/old", nil)
	writer := newBenchmarkResponseWriter()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		writer.reset()
		engine.ServeHTTP(writer, request)
		if writer.status != http.StatusFound {
			b.Fatalf("status = %d", writer.status)
		}
	}
}

func BenchmarkGinRedirectResponse(b *testing.B) {
	gin.SetMode(gin.ReleaseMode)
	engine := gin.New()
	engine.GET("/old", func(c *gin.Context) { c.Redirect(http.StatusFound, "/new?from=old") })
	request := httptest.NewRequest(http.MethodGet, "/old", nil)
	writer := newBenchmarkResponseWriter()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		writer.reset()
		engine.ServeHTTP(writer, request)
		if writer.status != http.StatusFound {
			b.Fatalf("status = %d", writer.status)
		}
	}
}

func BenchmarkLgoHeaderResponse(b *testing.B) {
	engine := web.New()
	if err := engine.GET("/header", func(c *web.Context) {
		c.Header().Set("X-Test", "value")
		c.Status(http.StatusNoContent)
	}); err != nil {
		b.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodGet, "/header", nil)
	writer := newBenchmarkResponseWriter()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		writer.reset()
		engine.ServeHTTP(writer, request)
		if writer.status != http.StatusNoContent {
			b.Fatalf("status = %d", writer.status)
		}
	}
}

func BenchmarkGinHeaderResponse(b *testing.B) {
	gin.SetMode(gin.ReleaseMode)
	engine := gin.New()
	engine.GET("/header", func(c *gin.Context) {
		c.Header("X-Test", "value")
		c.Status(http.StatusNoContent)
	})
	request := httptest.NewRequest(http.MethodGet, "/header", nil)
	writer := newBenchmarkResponseWriter()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		writer.reset()
		engine.ServeHTTP(writer, request)
		if writer.status != http.StatusNoContent {
			b.Fatalf("status = %d", writer.status)
		}
	}
}

func BenchmarkLgoStatusResponse(b *testing.B) {
	engine := web.New()
	if err := engine.GET("/status", func(c *web.Context) {
		c.Status(http.StatusNoContent)
	}); err != nil {
		b.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodGet, "/status", nil)
	writer := newBenchmarkResponseWriter()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		writer.reset()
		engine.ServeHTTP(writer, request)
		if writer.status != http.StatusNoContent {
			b.Fatalf("status = %d", writer.status)
		}
	}
}

func BenchmarkGinStatusResponse(b *testing.B) {
	gin.SetMode(gin.ReleaseMode)
	engine := gin.New()
	engine.GET("/status", func(c *gin.Context) {
		c.Status(http.StatusNoContent)
	})
	request := httptest.NewRequest(http.MethodGet, "/status", nil)
	writer := newBenchmarkResponseWriter()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		writer.reset()
		engine.ServeHTTP(writer, request)
		if writer.status != http.StatusNoContent {
			b.Fatalf("status = %d", writer.status)
		}
	}
}

func BenchmarkLgoCookieResponse(b *testing.B) {
	engine := web.New()
	if err := engine.GET("/cookie", func(c *web.Context) {
		c.Writer.Header().Add("Set-Cookie", benchmarkCookie.String())
		c.Status(http.StatusNoContent)
	}); err != nil {
		b.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodGet, "/cookie", nil)
	writer := newBenchmarkResponseWriter()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		writer.reset()
		engine.ServeHTTP(writer, request)
		if writer.status != http.StatusNoContent {
			b.Fatalf("status = %d", writer.status)
		}
	}
}

func BenchmarkGinCookieResponse(b *testing.B) {
	gin.SetMode(gin.ReleaseMode)
	engine := gin.New()
	engine.GET("/cookie", func(c *gin.Context) {
		c.Writer.Header().Add("Set-Cookie", benchmarkCookie.String())
		c.Status(http.StatusNoContent)
	})
	request := httptest.NewRequest(http.MethodGet, "/cookie", nil)
	writer := newBenchmarkResponseWriter()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		writer.reset()
		engine.ServeHTTP(writer, request)
		if writer.status != http.StatusNoContent {
			b.Fatalf("status = %d", writer.status)
		}
	}
}

func BenchmarkLgoRouteOnlyWriteString(b *testing.B) {
	engine := web.New()
	if err := engine.GET("/health", func(c *web.Context) {
		writer, ok := c.Writer.(interface{ WriteString(string) (int, error) })
		if !ok {
			b.Fatal("lgobase writer does not implement WriteString")
		}
		if _, err := writer.WriteString("ok"); err != nil {
			b.Fatal(err)
		}
	}); err != nil {
		b.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodGet, "/health", nil)
	writer := newBenchmarkResponseWriter()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		writer.reset()
		engine.ServeHTTP(writer, request)
		if writer.status != http.StatusOK {
			b.Fatalf("status = %d", writer.status)
		}
	}
}

func BenchmarkGinRouteOnlyWriteString(b *testing.B) {
	gin.SetMode(gin.ReleaseMode)
	engine := gin.New()
	engine.GET("/health", func(c *gin.Context) {
		if _, err := c.Writer.WriteString("ok"); err != nil {
			b.Fatal(err)
		}
	})
	request := httptest.NewRequest(http.MethodGet, "/health", nil)
	writer := newBenchmarkResponseWriter()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		writer.reset()
		engine.ServeHTTP(writer, request)
		if writer.status != http.StatusOK {
			b.Fatalf("status = %d", writer.status)
		}
	}
}

func BenchmarkLgoRouteOnlyParam(b *testing.B) {
	engine := web.New()
	if err := engine.GET("/health/:id", func(c *web.Context) { c.Status(http.StatusNoContent) }); err != nil {
		b.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodGet, "/health/42", nil)
	writer := newBenchmarkResponseWriter()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		writer.reset()
		engine.ServeHTTP(writer, request)
		if writer.status != http.StatusNoContent {
			b.Fatalf("status = %d", writer.status)
		}
	}
}

func BenchmarkGinRouteOnlyParam(b *testing.B) {
	gin.SetMode(gin.ReleaseMode)
	engine := gin.New()
	engine.GET("/health/:id", func(c *gin.Context) { c.Status(http.StatusNoContent) })
	request := httptest.NewRequest(http.MethodGet, "/health/42", nil)
	writer := newBenchmarkResponseWriter()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		writer.reset()
		engine.ServeHTTP(writer, request)
		if writer.status != http.StatusNoContent {
			b.Fatalf("status = %d", writer.status)
		}
	}
}

func BenchmarkLgoRouteOnlyMultiParam(b *testing.B) {
	engine := web.New()
	if err := engine.GET("/items/:a/:b/:c/:d/:e/:f/:g/:h", func(c *web.Context) { c.Status(http.StatusNoContent) }); err != nil {
		b.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodGet, "/items/1/2/3/4/5/6/7/8", nil)
	writer := newBenchmarkResponseWriter()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		writer.reset()
		engine.ServeHTTP(writer, request)
		if writer.status != http.StatusNoContent {
			b.Fatalf("status = %d", writer.status)
		}
	}
}

func BenchmarkGinRouteOnlyMultiParam(b *testing.B) {
	gin.SetMode(gin.ReleaseMode)
	engine := gin.New()
	engine.GET("/items/:a/:b/:c/:d/:e/:f/:g/:h", func(c *gin.Context) { c.Status(http.StatusNoContent) })
	request := httptest.NewRequest(http.MethodGet, "/items/1/2/3/4/5/6/7/8", nil)
	writer := newBenchmarkResponseWriter()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		writer.reset()
		engine.ServeHTTP(writer, request)
		if writer.status != http.StatusNoContent {
			b.Fatalf("status = %d", writer.status)
		}
	}
}

func BenchmarkLgoRouteOnlyWildcard(b *testing.B) {
	engine := web.New()
	if err := engine.GET("/files/*path", func(c *web.Context) { c.Status(http.StatusNoContent) }); err != nil {
		b.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodGet, "/files/a/b.txt", nil)
	writer := newBenchmarkResponseWriter()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		writer.reset()
		engine.ServeHTTP(writer, request)
		if writer.status != http.StatusNoContent {
			b.Fatalf("status = %d", writer.status)
		}
	}
}

func BenchmarkGinRouteOnlyWildcard(b *testing.B) {
	gin.SetMode(gin.ReleaseMode)
	engine := gin.New()
	engine.GET("/files/*path", func(c *gin.Context) { c.Status(http.StatusNoContent) })
	request := httptest.NewRequest(http.MethodGet, "/files/a/b.txt", nil)
	writer := newBenchmarkResponseWriter()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		writer.reset()
		engine.ServeHTTP(writer, request)
		if writer.status != http.StatusNoContent {
			b.Fatalf("status = %d", writer.status)
		}
	}
}

func BenchmarkLgoRouteOnlyStatic(b *testing.B) {
	engine := web.New()
	if err := engine.GET("/health/live", func(c *web.Context) { c.Status(http.StatusNoContent) }); err != nil {
		b.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodGet, "/health/live", nil)
	writer := newBenchmarkResponseWriter()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		writer.reset()
		engine.ServeHTTP(writer, request)
		if writer.status != http.StatusNoContent {
			b.Fatalf("status = %d", writer.status)
		}
	}
}

func BenchmarkGinRouteOnlyStatic(b *testing.B) {
	gin.SetMode(gin.ReleaseMode)
	engine := gin.New()
	engine.GET("/health/live", func(c *gin.Context) { c.Status(http.StatusNoContent) })
	request := httptest.NewRequest(http.MethodGet, "/health/live", nil)
	writer := newBenchmarkResponseWriter()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		writer.reset()
		engine.ServeHTTP(writer, request)
		if writer.status != http.StatusNoContent {
			b.Fatalf("status = %d", writer.status)
		}
	}
}

func BenchmarkLgoRouteNotFound(b *testing.B) {
	engine := web.New()
	if err := engine.GET("/health", func(c *web.Context) { c.Status(http.StatusNoContent) }); err != nil {
		b.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodGet, "/missing", nil)
	writer := newBenchmarkResponseWriter()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		writer.reset()
		engine.ServeHTTP(writer, request)
		if writer.status != http.StatusNotFound {
			b.Fatalf("status = %d", writer.status)
		}
	}
}

func BenchmarkGinRouteNotFound(b *testing.B) {
	gin.SetMode(gin.ReleaseMode)
	engine := gin.New()
	engine.NoRoute(func(c *gin.Context) {
		c.JSON(http.StatusNotFound, web.ErrorResponse{Code: "not_found", Message: "route not found"})
	})
	engine.GET("/health", func(c *gin.Context) { c.Status(http.StatusNoContent) })
	request := httptest.NewRequest(http.MethodGet, "/missing", nil)
	writer := newBenchmarkResponseWriter()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		writer.reset()
		engine.ServeHTTP(writer, request)
		if writer.status != http.StatusNotFound {
			b.Fatalf("status = %d", writer.status)
		}
	}
}

func BenchmarkLgoMethodNotAllowed(b *testing.B) {
	engine := web.New()
	if err := engine.POST("/orders", func(c *web.Context) { c.Status(http.StatusCreated) }); err != nil {
		b.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodGet, "/orders", nil)
	writer := newBenchmarkResponseWriter()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		writer.reset()
		engine.ServeHTTP(writer, request)
		if writer.status != http.StatusMethodNotAllowed {
			b.Fatalf("status = %d", writer.status)
		}
	}
}

func BenchmarkGinMethodNotAllowed(b *testing.B) {
	gin.SetMode(gin.ReleaseMode)
	engine := gin.New()
	engine.HandleMethodNotAllowed = true
	engine.NoMethod(func(c *gin.Context) {
		c.JSON(http.StatusMethodNotAllowed, web.ErrorResponse{Code: "method_not_allowed", Message: "method not allowed"})
	})
	engine.POST("/orders", func(c *gin.Context) { c.Status(http.StatusCreated) })
	request := httptest.NewRequest(http.MethodGet, "/orders", nil)
	writer := newBenchmarkResponseWriter()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		writer.reset()
		engine.ServeHTTP(writer, request)
		if writer.status != http.StatusMethodNotAllowed {
			b.Fatalf("status = %d", writer.status)
		}
	}
}

func BenchmarkLgoInvalidMethod(b *testing.B) {
	engine := web.New()
	if err := engine.GET("/health", func(c *web.Context) { c.Status(http.StatusNoContent) }); err != nil {
		b.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodGet, "/health", nil)
	request.Method = "BAD METHOD"
	writer := newBenchmarkResponseWriter()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		writer.reset()
		engine.ServeHTTP(writer, request)
		if writer.status != http.StatusMethodNotAllowed {
			b.Fatalf("status = %d", writer.status)
		}
	}
}

func BenchmarkGinInvalidMethod(b *testing.B) {
	gin.SetMode(gin.ReleaseMode)
	engine := gin.New()
	engine.NoRoute(func(c *gin.Context) {
		c.JSON(http.StatusNotFound, web.ErrorResponse{Code: "not_found", Message: "route not found"})
	})
	engine.GET("/health", func(c *gin.Context) { c.Status(http.StatusNoContent) })
	request := httptest.NewRequest(http.MethodGet, "/health", nil)
	request.Method = "BAD METHOD"
	writer := newBenchmarkResponseWriter()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		writer.reset()
		engine.ServeHTTP(writer, request)
		if writer.status != http.StatusNotFound {
			b.Fatalf("status = %d", writer.status)
		}
	}
}

func BenchmarkLgoInvalidPath(b *testing.B) {
	engine := web.New()
	if err := engine.GET("/health/:id", func(c *web.Context) { c.Status(http.StatusNoContent) }); err != nil {
		b.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodGet, "/health//42", nil)
	writer := newBenchmarkResponseWriter()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		writer.reset()
		engine.ServeHTTP(writer, request)
		if writer.status != http.StatusNotFound {
			b.Fatalf("status = %d", writer.status)
		}
	}
}

func BenchmarkGinInvalidPath(b *testing.B) {
	gin.SetMode(gin.ReleaseMode)
	engine := gin.New()
	engine.NoRoute(func(c *gin.Context) {
		c.JSON(http.StatusNotFound, web.ErrorResponse{Code: "not_found", Message: "route not found"})
	})
	engine.GET("/health/:id", func(c *gin.Context) { c.Status(http.StatusNoContent) })
	request := httptest.NewRequest(http.MethodGet, "/health//42", nil)
	writer := newBenchmarkResponseWriter()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		writer.reset()
		engine.ServeHTTP(writer, request)
		if writer.status != http.StatusNotFound {
			b.Fatalf("status = %d", writer.status)
		}
	}
}

type benchmarkBindingRequest struct {
	Name string `json:"name"`
	Age  int    `json:"age"`
}

type benchmarkBindingNestedRequest struct {
	Name    string                  `json:"name" validate:"required" binding:"required"`
	Age     int                     `json:"age" validate:"gte=18" binding:"gte=18"`
	Address benchmarkBindingAddress `json:"address"`
	Tags    []string                `json:"tags" validate:"min=1" binding:"min=1"`
}

type benchmarkBindingAddress struct {
	City string `json:"city" validate:"required" binding:"required"`
	Zip  int    `json:"zip" validate:"gte=100000" binding:"gte=100000"`
}

func BenchmarkLgoBindValidJSON(b *testing.B) {
	benchmarkLgoBindSuccess(b, []byte(`{"name":"alice","age":30}`), false)
}

func BenchmarkGinBindValidJSON(b *testing.B) {
	benchmarkGinBindSuccess(b, []byte(`{"name":"alice","age":30}`), false)
}

func BenchmarkLgoBindValidNestedJSON(b *testing.B) {
	benchmarkLgoBindSuccess(b, []byte(`{"name":"alice","age":30,"address":{"city":"shanghai","zip":200001},"tags":["go","web"]}`), true)
}

func BenchmarkGinBindValidNestedJSON(b *testing.B) {
	benchmarkGinBindSuccess(b, []byte(`{"name":"alice","age":30,"address":{"city":"shanghai","zip":200001},"tags":["go","web"]}`), true)
}

type benchmarkQueryRequest struct {
	Name string   `query:"name" form:"name" validate:"required" binding:"required"`
	Page int      `query:"page" form:"page" validate:"gte=1" binding:"gte=1"`
	Tags []string `query:"tag" form:"tag" validate:"min=1" binding:"min=1"`
}

type benchmarkPathQueryRequest struct {
	ID   int `path:"id" uri:"id"`
	Page int `query:"page" form:"page"`
}

type benchmarkHeaderCookieRequest struct {
	Token   string `header:"X-Token"`
	Session string `cookie:"session"`
}

type benchmarkFormRequest struct {
	Name  string `form:"name" validate:"required" binding:"required"`
	Count int    `form:"count" validate:"gte=1" binding:"gte=1"`
}

type benchmarkValidationRequest struct {
	Name string `json:"name" validate:"required" binding:"required"`
	Age  int    `json:"age" validate:"gte=18" binding:"gte=18"`
}

type benchmarkValidationManyRequest struct {
	Name  string `json:"name" validate:"required" binding:"required"`
	Age   int    `json:"age" validate:"gte=18" binding:"gte=18"`
	Role  string `json:"role" validate:"oneof=admin user" binding:"oneof=admin user"`
	Items []int  `json:"items" validate:"min=1" binding:"min=1"`
}

func BenchmarkLgoBindValidationJSON(b *testing.B) {
	benchmarkLgoValidationFailure(b, []byte(`{"name":"","age":10}`), false)
}

func BenchmarkGinBindValidationJSON(b *testing.B) {
	benchmarkGinValidationFailure(b, []byte(`{"name":"","age":10}`), false)
}

func BenchmarkLgoBindValidationManyJSON(b *testing.B) {
	benchmarkLgoValidationFailure(b, []byte(`{"name":"","age":10,"role":"guest","items":[]}`), true)
}

func BenchmarkGinBindValidationManyJSON(b *testing.B) {
	benchmarkGinValidationFailure(b, []byte(`{"name":"","age":10,"role":"guest","items":[]}`), true)
}

func BenchmarkLgoBindValidationQuery(b *testing.B) {
	benchmarkLgoExternalValidationFailure(b, "/search?page=0", "/search")
}

func BenchmarkGinBindValidationQuery(b *testing.B) {
	benchmarkGinExternalValidationFailure(b, "/search?page=0", "/search")
}

func BenchmarkLgoMultipartFields(b *testing.B) {
	benchmarkLgoMultipart(b, false, false)
}

func BenchmarkGinMultipartFields(b *testing.B) {
	benchmarkGinMultipart(b, false, false)
}

func BenchmarkLgoMultipartFile(b *testing.B) {
	benchmarkLgoMultipart(b, true, false)
}

func BenchmarkGinMultipartFile(b *testing.B) {
	benchmarkGinMultipart(b, true, false)
}

func BenchmarkLgoMultipartBodyTooLarge(b *testing.B) {
	benchmarkLgoMultipart(b, true, true)
}

func BenchmarkGinMultipartBodyTooLarge(b *testing.B) {
	benchmarkGinMultipart(b, true, true)
}

func BenchmarkLgoBindQuery(b *testing.B) {
	benchmarkLgoExternalBind(b, "GET", "/search?name=alice&page=2&tag=go&tag=web", "/search", false, false, false)
}

func BenchmarkGinBindQuery(b *testing.B) {
	benchmarkGinExternalBind(b, "GET", "/search?name=alice&page=2&tag=go&tag=web", "/search", false, false, false)
}

func BenchmarkLgoBindPathQuery(b *testing.B) {
	benchmarkLgoExternalBind(b, "GET", "/users/42?page=2", "/users/:id", true, false, false)
}

func BenchmarkGinBindPathQuery(b *testing.B) {
	benchmarkGinExternalBind(b, "GET", "/users/42?page=2", "/users/:id", true, false, false)
}

func BenchmarkLgoBindHeaderCookie(b *testing.B) {
	benchmarkLgoExternalBind(b, "GET", "/session", "/session", false, true, false)
}

func BenchmarkGinBindHeaderCookie(b *testing.B) {
	benchmarkGinExternalBind(b, "GET", "/session", "/session", false, true, false)
}

func BenchmarkLgoBindForm(b *testing.B) {
	benchmarkLgoExternalBind(b, "POST", "/form", "/form", false, false, true)
}

func BenchmarkGinBindForm(b *testing.B) {
	benchmarkGinExternalBind(b, "POST", "/form", "/form", false, false, true)
}

func BenchmarkLgoBindEmptyJSON(b *testing.B) {
	benchmarkLgoBindFailure(b, nil, false)
}

func BenchmarkGinBindEmptyJSON(b *testing.B) {
	benchmarkGinBindFailure(b, nil, false)
}

func BenchmarkLgoBindInvalidJSON(b *testing.B) {
	benchmarkLgoBindFailure(b, []byte(`{"name":`), false)
}

func BenchmarkGinBindInvalidJSON(b *testing.B) {
	benchmarkGinBindFailure(b, []byte(`{"name":`), false)
}

func BenchmarkLgoBindUnknownField(b *testing.B) {
	benchmarkLgoBindFailure(b, []byte(`{"name":"alice","unknown":true}`), false)
}

func BenchmarkGinBindUnknownField(b *testing.B) {
	benchmarkGinBindFailure(b, []byte(`{"name":"alice","unknown":true}`), false)
}

func BenchmarkLgoBindTypeError(b *testing.B) {
	benchmarkLgoBindFailure(b, []byte(`{"age":"not-a-number"}`), false)
}

func BenchmarkGinBindTypeError(b *testing.B) {
	benchmarkGinBindFailure(b, []byte(`{"age":"not-a-number"}`), false)
}

func BenchmarkLgoBindBodyTooLarge(b *testing.B) {
	benchmarkLgoBindFailure(b, []byte(`{"name":"this body is too large"}`), true)
}

func BenchmarkGinBindBodyTooLarge(b *testing.B) {
	benchmarkGinBindFailure(b, []byte(`{"name":"this body is too large"}`), true)
}

func benchmarkLgoBindFailure(b *testing.B, payload []byte, bodyLimit bool) {
	engine := web.New()
	if bodyLimit {
		if err := engine.SetBindingConfig(binding.Config{MaxBodyBytes: 16, UseDefault: true}); err != nil {
			b.Fatal(err)
		}
	}
	if err := engine.POST("/bind", func(c *web.Context) {
		var input benchmarkBindingRequest
		if err := c.ShouldBindJSON(&input); err != nil {
			c.Status(http.StatusBadRequest)
			return
		}
		c.Status(http.StatusNoContent)
	}); err != nil {
		b.Fatal(err)
	}
	request, body := benchmarkBindingRequestWithBody(payload)
	writer := newBenchmarkResponseWriter()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		body.reset()
		writer.reset()
		engine.ServeHTTP(writer, request)
		if writer.status != http.StatusBadRequest {
			b.Fatalf("status = %d", writer.status)
		}
	}
}

func benchmarkGinBindFailure(b *testing.B, payload []byte, bodyLimit bool) {
	gin.SetMode(gin.ReleaseMode)
	gin.EnableJsonDecoderDisallowUnknownFields()
	engine := gin.New()
	engine.POST("/bind", func(c *gin.Context) {
		if bodyLimit {
			c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 16)
		}
		var input benchmarkBindingRequest
		if err := c.ShouldBindJSON(&input); err != nil {
			c.Status(http.StatusBadRequest)
			return
		}
		c.Status(http.StatusNoContent)
	})
	request, body := benchmarkBindingRequestWithBody(payload)
	writer := newBenchmarkResponseWriter()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		body.reset()
		writer.reset()
		engine.ServeHTTP(writer, request)
		if writer.status != http.StatusBadRequest {
			b.Fatalf("status = %d", writer.status)
		}
	}
}

func benchmarkLgoBindSuccess(b *testing.B, payload []byte, nested bool) {
	engine := web.New()
	if err := engine.POST("/bind", func(c *web.Context) {
		var err error
		if nested {
			var input benchmarkBindingNestedRequest
			err = c.ShouldBindJSON(&input)
		} else {
			var input benchmarkBindingRequest
			err = c.ShouldBindJSON(&input)
		}
		if err != nil {
			c.Status(http.StatusBadRequest)
			return
		}
		c.Status(http.StatusNoContent)
	}); err != nil {
		b.Fatal(err)
	}
	request, body := benchmarkBindingRequestWithBody(payload)
	writer := newBenchmarkResponseWriter()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		body.reset()
		writer.reset()
		engine.ServeHTTP(writer, request)
		if writer.status != http.StatusNoContent {
			b.Fatalf("status = %d", writer.status)
		}
	}
}

func benchmarkGinBindSuccess(b *testing.B, payload []byte, nested bool) {
	gin.SetMode(gin.ReleaseMode)
	gin.EnableJsonDecoderDisallowUnknownFields()
	engine := gin.New()
	engine.POST("/bind", func(c *gin.Context) {
		var err error
		if nested {
			var input benchmarkBindingNestedRequest
			err = c.ShouldBindJSON(&input)
		} else {
			var input benchmarkBindingRequest
			err = c.ShouldBindJSON(&input)
		}
		if err != nil {
			c.Status(http.StatusBadRequest)
			return
		}
		c.Status(http.StatusNoContent)
	})
	request, body := benchmarkBindingRequestWithBody(payload)
	writer := newBenchmarkResponseWriter()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		body.reset()
		writer.reset()
		engine.ServeHTTP(writer, request)
		if writer.status != http.StatusNoContent {
			b.Fatalf("status = %d", writer.status)
		}
	}
}

func benchmarkLgoExternalBind(b *testing.B, method, path, route string, pathQuery, headerCookie, form bool) {
	engine := web.New()
	handler := func(c *web.Context) {
		var err error
		switch {
		case pathQuery:
			var input benchmarkPathQueryRequest
			err = c.ShouldBind(&input)
		case headerCookie:
			var input benchmarkHeaderCookieRequest
			err = c.ShouldBind(&input)
		case form:
			var input benchmarkFormRequest
			err = c.ShouldBind(&input)
		default:
			var input benchmarkQueryRequest
			err = c.ShouldBind(&input)
		}
		if err != nil {
			c.Status(http.StatusBadRequest)
			return
		}
		c.Status(http.StatusNoContent)
	}
	if route == "" {
		route = path
	}
	if method == http.MethodPost {
		if err := engine.POST(route, handler); err != nil {
			b.Fatal(err)
		}
	} else if err := engine.GET(route, handler); err != nil {
		b.Fatal(err)
	}
	payload, contentType := []byte(nil), ""
	if form {
		payload = []byte("name=alice&count=2")
		contentType = "application/x-www-form-urlencoded"
	}
	request, body := benchmarkExternalRequest(method, path, payload, contentType)
	if headerCookie {
		request.Header.Set("X-Token", "token-1")
		request.AddCookie(&http.Cookie{Name: "session", Value: "session-1"})
	}
	writer := newBenchmarkResponseWriter()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		body.reset()
		writer.reset()
		engine.ServeHTTP(writer, request)
		if writer.status != http.StatusNoContent {
			b.Fatalf("status = %d", writer.status)
		}
	}
}

func benchmarkGinExternalBind(b *testing.B, method, path, route string, pathQuery, headerCookie, form bool) {
	gin.SetMode(gin.ReleaseMode)
	engine := gin.New()
	if route == "" {
		route = path
	}
	engineHandler := func(c *gin.Context) {
		var err error
		switch {
		case pathQuery:
			var input benchmarkPathQueryRequest
			err = c.ShouldBind(&input)
			if err == nil {
				err = c.ShouldBindUri(&input)
			}
		case headerCookie:
			var input benchmarkHeaderCookieRequest
			err = c.ShouldBindHeader(&input)
			if err == nil {
				value, cookieErr := c.Cookie("session")
				if cookieErr != nil || value == "" {
					err = cookieErr
				}
			}
		case form:
			var input benchmarkFormRequest
			err = c.ShouldBind(&input)
		default:
			var input benchmarkQueryRequest
			err = c.ShouldBind(&input)
		}
		if err != nil {
			c.Status(http.StatusBadRequest)
			return
		}
		c.Status(http.StatusNoContent)
	}
	if method == http.MethodPost {
		engine.POST(route, engineHandler)
	} else {
		engine.GET(route, engineHandler)
	}
	payload, contentType := []byte(nil), ""
	if form {
		payload = []byte("name=alice&count=2")
		contentType = "application/x-www-form-urlencoded"
	}
	request, body := benchmarkExternalRequest(method, path, payload, contentType)
	if headerCookie {
		request.Header.Set("X-Token", "token-1")
		request.AddCookie(&http.Cookie{Name: "session", Value: "session-1"})
	}
	writer := newBenchmarkResponseWriter()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		body.reset()
		// Gin caches parsed query values on Request.Form. Clear the cache so
		// every iteration represents a fresh request like the lgobase path.
		if form || pathQuery || !headerCookie {
			request.Form = nil
			request.PostForm = nil
			request.MultipartForm = nil
		}
		writer.reset()
		engine.ServeHTTP(writer, request)
		if writer.status != http.StatusNoContent {
			b.Fatalf("status = %d", writer.status)
		}
	}
}

func benchmarkLgoValidationFailure(b *testing.B, payload []byte, many bool) {
	engine := web.New()
	if err := engine.POST("/validate", func(c *web.Context) {
		var err error
		if many {
			var input benchmarkValidationManyRequest
			err = c.ShouldBindJSON(&input)
		} else {
			var input benchmarkValidationRequest
			err = c.ShouldBindJSON(&input)
		}
		if err != nil {
			c.Status(http.StatusBadRequest)
			return
		}
		c.Status(http.StatusNoContent)
	}); err != nil {
		b.Fatal(err)
	}
	request, body := benchmarkExternalRequest(http.MethodPost, "/validate", payload, "application/json")
	writer := newBenchmarkResponseWriter()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		body.reset()
		writer.reset()
		engine.ServeHTTP(writer, request)
		if writer.status != http.StatusBadRequest {
			b.Fatalf("status = %d", writer.status)
		}
	}
}

func benchmarkGinValidationFailure(b *testing.B, payload []byte, many bool) {
	gin.SetMode(gin.ReleaseMode)
	gin.EnableJsonDecoderDisallowUnknownFields()
	engine := gin.New()
	engine.POST("/validate", func(c *gin.Context) {
		var err error
		if many {
			var input benchmarkValidationManyRequest
			err = c.ShouldBindJSON(&input)
		} else {
			var input benchmarkValidationRequest
			err = c.ShouldBindJSON(&input)
		}
		if err != nil {
			c.Status(http.StatusBadRequest)
			return
		}
		c.Status(http.StatusNoContent)
	})
	request, body := benchmarkExternalRequest(http.MethodPost, "/validate", payload, "application/json")
	writer := newBenchmarkResponseWriter()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		body.reset()
		writer.reset()
		engine.ServeHTTP(writer, request)
		if writer.status != http.StatusBadRequest {
			b.Fatalf("status = %d", writer.status)
		}
	}
}

func benchmarkLgoExternalValidationFailure(b *testing.B, path, route string) {
	engine := web.New()
	if err := engine.GET(route, func(c *web.Context) {
		var input benchmarkQueryRequest
		if err := c.ShouldBind(&input); err == nil {
			c.Status(http.StatusNoContent)
			return
		}
		c.Status(http.StatusBadRequest)
	}); err != nil {
		b.Fatal(err)
	}
	request, body := benchmarkExternalRequest(http.MethodGet, path, nil, "")
	writer := newBenchmarkResponseWriter()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		body.reset()
		writer.reset()
		engine.ServeHTTP(writer, request)
		if writer.status != http.StatusBadRequest {
			b.Fatalf("status = %d", writer.status)
		}
	}
}

func benchmarkGinExternalValidationFailure(b *testing.B, path, route string) {
	gin.SetMode(gin.ReleaseMode)
	engine := gin.New()
	engine.GET(route, func(c *gin.Context) {
		var input benchmarkQueryRequest
		if err := c.ShouldBind(&input); err == nil {
			c.Status(http.StatusNoContent)
			return
		}
		c.Status(http.StatusBadRequest)
	})
	request, body := benchmarkExternalRequest(http.MethodGet, path, nil, "")
	writer := newBenchmarkResponseWriter()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		body.reset()
		request.Form = nil
		request.PostForm = nil
		request.MultipartForm = nil
		writer.reset()
		engine.ServeHTTP(writer, request)
		if writer.status != http.StatusBadRequest {
			b.Fatalf("status = %d", writer.status)
		}
	}
}

func benchmarkLgoMultipart(b *testing.B, withFile, bodyLimit bool) {
	engine := web.New()
	if bodyLimit {
		if err := engine.SetBindingConfig(binding.Config{MaxBodyBytes: 32, UseDefault: true}); err != nil {
			b.Fatal(err)
		}
	}
	if err := engine.POST("/upload", func(c *web.Context) {
		form, err := c.MultipartForm()
		if err != nil {
			c.Status(http.StatusRequestEntityTooLarge)
			return
		}
		if withFile {
			if len(form.File["attachment"]) == 0 {
				c.Status(http.StatusBadRequest)
				return
			}
		} else if len(form.Value["title"]) == 0 || form.Value["title"][0] != "invoice" {
			c.Status(http.StatusBadRequest)
			return
		}
		c.Status(http.StatusNoContent)
	}); err != nil {
		b.Fatal(err)
	}
	payload, contentType := benchmarkMultipartPayload(withFile, bodyLimit)
	request, body := benchmarkExternalRequest(http.MethodPost, "/upload", payload, contentType)
	writer := newBenchmarkResponseWriter()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		body.reset()
		request.Body = body
		request.MultipartForm = nil
		request.Form = nil
		request.PostForm = nil
		writer.reset()
		engine.ServeHTTP(writer, request)
		expected := http.StatusNoContent
		if bodyLimit {
			expected = http.StatusRequestEntityTooLarge
		}
		if writer.status != expected {
			b.Fatalf("status = %d", writer.status)
		}
	}
}

func benchmarkGinMultipart(b *testing.B, withFile, bodyLimit bool) {
	gin.SetMode(gin.ReleaseMode)
	engine := gin.New()
	engine.POST("/upload", func(c *gin.Context) {
		if bodyLimit {
			c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 32)
		}
		if err := c.Request.ParseMultipartForm(32); err != nil {
			c.Status(http.StatusRequestEntityTooLarge)
			return
		}
		if withFile {
			if len(c.Request.MultipartForm.File["attachment"]) == 0 {
				c.Status(http.StatusBadRequest)
				return
			}
		} else if len(c.Request.MultipartForm.Value["title"]) == 0 || c.Request.MultipartForm.Value["title"][0] != "invoice" {
			c.Status(http.StatusBadRequest)
			return
		}
		c.Status(http.StatusNoContent)
	})
	payload, contentType := benchmarkMultipartPayload(withFile, bodyLimit)
	request, body := benchmarkExternalRequest(http.MethodPost, "/upload", payload, contentType)
	writer := newBenchmarkResponseWriter()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		body.reset()
		request.Body = body
		request.MultipartForm = nil
		request.Form = nil
		request.PostForm = nil
		writer.reset()
		engine.ServeHTTP(writer, request)
		expected := http.StatusNoContent
		if bodyLimit {
			expected = http.StatusRequestEntityTooLarge
		}
		if writer.status != expected {
			b.Fatalf("status = %d", writer.status)
		}
	}
}

func benchmarkMultipartPayload(withFile, bodyLimit bool) ([]byte, string) {
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	if withFile {
		fileWriter, err := writer.CreateFormFile("attachment", "invoice.txt")
		if err != nil {
			panic(err)
		}
		content := []byte("file contents")
		if bodyLimit {
			content = bytes.Repeat([]byte("x"), 256)
		}
		if _, err := fileWriter.Write(content); err != nil {
			panic(err)
		}
	} else {
		if err := writer.WriteField("title", "invoice"); err != nil {
			panic(err)
		}
	}
	if err := writer.Close(); err != nil {
		panic(err)
	}
	return body.Bytes(), writer.FormDataContentType()
}

func benchmarkExternalRequest(method, path string, payload []byte, contentType string) (*http.Request, *benchmarkReadCloser) {
	request := httptest.NewRequest(method, path, nil)
	body := &benchmarkReadCloser{data: payload}
	if len(payload) == 0 {
		request.Body = http.NoBody
	} else {
		request.Body = body
	}
	request.ContentLength = int64(len(payload))
	if contentType != "" {
		request.Header.Set("Content-Type", contentType)
	}
	return request, body
}

func benchmarkBindingRequestWithBody(payload []byte) (*http.Request, *benchmarkReadCloser) {
	body := &benchmarkReadCloser{data: payload}
	request := httptest.NewRequest(http.MethodPost, "/bind", nil)
	request.Header.Set("Content-Type", "application/json")
	if len(payload) == 0 {
		request.Body = http.NoBody
	} else {
		request.Body = body
	}
	request.ContentLength = int64(len(payload))
	return request, body
}

type benchmarkReadCloser struct {
	data []byte
	off  int
}

func (r *benchmarkReadCloser) Read(p []byte) (int, error) {
	if r.off >= len(r.data) {
		return 0, io.EOF
	}
	n := copy(p, r.data[r.off:])
	r.off += n
	return n, nil
}

func (r *benchmarkReadCloser) Close() error { return nil }

func (r *benchmarkReadCloser) reset() { r.off = 0 }

type benchmarkResponseWriter struct {
	header http.Header
	status int
}

const benchmarkGzipBody = "compressible response compressible response compressible response compressible response compressible response compressible response compressible response compressible response compressible response compressible response "

var benchmarkHTMLData = map[string]string{"Name": "alice"}

var benchmarkCookie = &http.Cookie{
	Name:     "session",
	Value:    "abc123",
	Path:     "/",
	HttpOnly: true,
	Secure:   true,
}

type stringBenchmarkResponseWriter struct {
	header http.Header
	status int
}

func newStringBenchmarkResponseWriter() *stringBenchmarkResponseWriter {
	return &stringBenchmarkResponseWriter{header: make(http.Header)}
}

func (w *stringBenchmarkResponseWriter) reset() {
	for key := range w.header {
		delete(w.header, key)
	}
	w.status = 0
}

func (w *stringBenchmarkResponseWriter) Header() http.Header { return w.header }

func (w *stringBenchmarkResponseWriter) WriteHeader(status int) {
	if w.status == 0 {
		w.status = status
	}
}

func (w *stringBenchmarkResponseWriter) Write(body []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return len(body), nil
}

func (w *stringBenchmarkResponseWriter) WriteString(body string) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return len(body), nil
}

func newBenchmarkResponseWriter() *benchmarkResponseWriter {
	return &benchmarkResponseWriter{header: make(http.Header)}
}

func (w *benchmarkResponseWriter) reset() {
	for key := range w.header {
		delete(w.header, key)
	}
	w.status = 0
}

func (w *benchmarkResponseWriter) Header() http.Header { return w.header }

func (w *benchmarkResponseWriter) WriteHeader(status int) {
	if w.status == 0 {
		w.status = status
	}
}

func (w *benchmarkResponseWriter) Write(body []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return len(body), nil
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
