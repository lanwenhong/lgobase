package integration_test

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lanwenhong/lgobase/orm"
	"github.com/lanwenhong/lgobase/web"
	"github.com/lanwenhong/lgobase/web/binding"
	"github.com/lanwenhong/lgobase/web/middleware"
)

type userRequest struct {
	ID   int64  `path:"id" validate:"gt=0"`
	Name string `json:"name" validate:"required,min=2,max=40"`
}

func TestFullRequestPipeline(t *testing.T) {
	engine := web.New()
	engine.Use(
		middleware.Recovery(),
		middleware.RequestID(),
		middleware.TraceContext(),
		middleware.WithORM(&orm.DB{}, &orm.Router{}),
		middleware.Logger(),
	)
	if err := engine.POST("/users/:id", func(c *web.Context) {
		var input userRequest
		if err := c.ShouldBind(&input); err != nil {
			_ = c.Error(http.StatusBadRequest, "invalid_request", "invalid request")
			return
		}
		if _, ok := c.DB(); !ok {
			t.Fatal("ORM database was not injected")
		}
		if _, ok := c.Router(); !ok {
			t.Fatal("ORM router was not injected")
		}
		if _, ok := web.DBFromContext(c.RequestContext()); !ok {
			t.Fatal("ORM database was not propagated")
		}
		_ = c.JSON(http.StatusCreated, input)
	}); err != nil {
		t.Fatal(err)
	}

	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/users/7", strings.NewReader(`{"name":"alice"}`))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set(middleware.TraceIDHeader, "trace-7")
	engine.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusCreated || recorder.Body.String() != `{"ID":7,"name":"alice"}` {
		t.Fatalf("success response = %d %q", recorder.Code, recorder.Body.String())
	}
	if recorder.Header().Get(middleware.RequestIDHeader) == "" || recorder.Header().Get(middleware.TraceIDHeader) != "trace-7" {
		t.Fatalf("correlation headers = request_id=%q trace_id=%q", recorder.Header().Get(middleware.RequestIDHeader), recorder.Header().Get(middleware.TraceIDHeader))
	}

	recorder = httptest.NewRecorder()
	request = httptest.NewRequest(http.MethodPost, "/users/7", strings.NewReader(`{"name":"a","unexpected":"secret"}`))
	request.Header.Set("Content-Type", "application/json")
	engine.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusBadRequest || strings.Contains(recorder.Body.String(), "secret") {
		t.Fatalf("safe validation response = %d %q", recorder.Code, recorder.Body.String())
	}
}

func TestSecurityRegressionCases(t *testing.T) {
	engine := web.New()
	engine.Use(middleware.Recovery(), middleware.Timeout(20*time.Millisecond))
	if err := engine.GET("/panic", func(c *web.Context) { panic("sensitive panic value") }); err != nil {
		t.Fatal(err)
	}
	if err := engine.GET("/slow", func(c *web.Context) { <-c.RequestContext().Done() }); err != nil {
		t.Fatal(err)
	}
	if err := engine.GET("/redirect", func(c *web.Context) {
		if err := c.Redirect(http.StatusFound, "/safe\r\nX-Injected: yes"); err != nil {
			_ = c.Error(http.StatusBadRequest, "invalid_redirect", "invalid redirect")
		}
	}); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		path   string
		status int
		body   string
	}{
		{path: "/panic", status: http.StatusInternalServerError, body: "internal server error"},
		{path: "/slow", status: http.StatusGatewayTimeout, body: "request timed out"},
		{path: "/redirect", status: http.StatusBadRequest, body: "invalid redirect"},
	}
	for _, test := range tests {
		recorder := httptest.NewRecorder()
		engine.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, test.path, nil))
		if recorder.Code != test.status || !strings.Contains(recorder.Body.String(), test.body) {
			t.Fatalf("path %q response = %d %q", test.path, recorder.Code, recorder.Body.String())
		}
		if strings.Contains(recorder.Body.String(), "sensitive panic value") || strings.Contains(recorder.Body.String(), "X-Injected") {
			t.Fatalf("sensitive data leaked for %q", test.path)
		}
	}
}

func TestTemplateAndMethodRegression(t *testing.T) {
	directory := t.TempDir()
	file := filepath.Join(directory, "index.html")
	if err := os.WriteFile(file, []byte(`<p>{{.Value}}</p>`), 0o600); err != nil {
		t.Fatal(err)
	}
	engine := web.New()
	if err := engine.LoadTemplates(filepath.Join(directory, "*.html")); err != nil {
		t.Fatal(err)
	}
	if err := engine.GET("/page", func(c *web.Context) {
		_ = c.HTML(http.StatusOK, "index.html", map[string]string{"Value": `<script>`})
	}); err != nil {
		t.Fatal(err)
	}
	if err := engine.POST("/page", func(c *web.Context) { _ = c.NoContent(http.StatusNoContent) }); err != nil {
		t.Fatal(err)
	}
	recorder := httptest.NewRecorder()
	engine.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/page", nil))
	if recorder.Code != http.StatusOK || recorder.Body.String() != "<p>&lt;script&gt;</p>" {
		t.Fatalf("template response = %d %q", recorder.Code, recorder.Body.String())
	}
	recorder = httptest.NewRecorder()
	engine.ServeHTTP(recorder, httptest.NewRequest(http.MethodPut, "/page", nil))
	if recorder.Code != http.StatusMethodNotAllowed || recorder.Header().Get("Allow") != "GET, POST" {
		t.Fatalf("method response = %d allow=%q", recorder.Code, recorder.Header().Get("Allow"))
	}
}

func TestBindingConfigCanUseExplicitUnknownFieldPolicy(t *testing.T) {
	engine := web.New()
	if err := engine.SetBindingConfig(binding.Config{MaxBodyBytes: 1024, DisallowUnknownFields: false}); err != nil {
		t.Fatal(err)
	}
	if err := engine.POST("/", func(c *web.Context) {
		var payload struct {
			Name string `json:"name"`
		}
		if err := c.ShouldBindJSON(&payload); err != nil {
			t.Fatal(err)
		}
		_ = c.NoContent(http.StatusNoContent)
	}); err != nil {
		t.Fatal(err)
	}
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"name":"ok","extra":"ignored"}`))
	request.Header.Set("Content-Type", "application/json")
	engine.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusNoContent {
		t.Fatalf("status = %d", recorder.Code)
	}
}
