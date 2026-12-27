package web_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/lanwenhong/lgobase/orm"
	"github.com/lanwenhong/lgobase/web"
	"github.com/lanwenhong/lgobase/web/binding"
	"github.com/lanwenhong/lgobase/web/render"
)

func TestEngineImplementsHTTPHandler(t *testing.T) {
	var _ http.Handler = web.New()
}

func TestEngineRunsHandlersInOrder(t *testing.T) {
	engine := web.New()
	var order []string
	engine.Use(func(c *web.Context) {
		order = append(order, "before")
		c.Next()
		order = append(order, "after")
	}, func(c *web.Context) {
		order = append(order, "handler")
		if err := c.String(http.StatusOK, "ok"); err != nil {
			t.Fatal(err)
		}
	})

	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/", nil)
	engine.ServeHTTP(recorder, request)

	if !reflect.DeepEqual(order, []string{"before", "handler", "after"}) {
		t.Fatalf("handler order = %#v", order)
	}
	if recorder.Code != http.StatusOK || recorder.Body.String() != "ok" {
		t.Fatalf("response = %d %q", recorder.Code, recorder.Body.String())
	}
}

func TestContextAbortStopsRemainingHandlers(t *testing.T) {
	engine := web.New()
	called := false
	engine.Use(func(c *web.Context) {
		c.Abort()
		if err := c.Error(http.StatusUnauthorized, "unauthorized", "login required"); err != nil {
			t.Fatal(err)
		}
	}, func(c *web.Context) {
		called = true
	})

	recorder := httptest.NewRecorder()
	engine.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/", nil))

	if called {
		t.Fatal("aborted handler chain continued")
	}
	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d", recorder.Code)
	}
	if got := recorder.Header().Get("Content-Type"); got != "application/json; charset=utf-8" {
		t.Fatalf("content type = %q", got)
	}
}

func TestContextCarriesRequestContextAndValues(t *testing.T) {
	type contextKey string
	requestContext := context.WithValue(context.Background(), contextKey("trace"), "trace-1")
	request := httptest.NewRequest(http.MethodGet, "/", nil).WithContext(requestContext)
	engine := web.New()
	engine.Use(func(c *web.Context) {
		if got := c.RequestContext().Value(contextKey("trace")); got != "trace-1" {
			t.Fatalf("request context value = %v", got)
		}
		c.Set("user_id", int64(7))
		value, ok := c.Get("user_id")
		if !ok || value != int64(7) {
			t.Fatalf("context value = %v, %v", value, ok)
		}
		if err := c.NoContent(http.StatusNoContent); err != nil {
			t.Fatal(err)
		}
	})

	recorder := httptest.NewRecorder()
	engine.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusNoContent || recorder.Body.Len() != 0 {
		t.Fatalf("response = %d %q", recorder.Code, recorder.Body.String())
	}
}

func TestEngineDefaultsToJSONNotFound(t *testing.T) {
	engine := web.New()
	recorder := httptest.NewRecorder()
	engine.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/missing", nil))

	if recorder.Code != http.StatusNotFound {
		t.Fatalf("status = %d", recorder.Code)
	}
	if recorder.Header().Get("Content-Type") != "application/json; charset=utf-8" {
		t.Fatalf("content type = %q", recorder.Header().Get("Content-Type"))
	}
	if recorder.Body.String() != `{"code":"not_found","message":"route not found"}` {
		t.Fatalf("body = %q", recorder.Body.String())
	}
}

func TestJSONContentTypeIsRequestLocal(t *testing.T) {
	engine := web.New()
	if err := engine.GET("/mutate", func(c *web.Context) {
		if err := c.JSON(http.StatusOK, map[string]string{"status": "ok"}); err != nil {
			t.Fatal(err)
		}
		c.Header()["Content-Type"][0] = "text/plain; charset=utf-8"
	}); err != nil {
		t.Fatal(err)
	}
	if err := engine.GET("/normal", func(c *web.Context) {
		if err := c.JSON(http.StatusOK, map[string]string{"status": "ok"}); err != nil {
			t.Fatal(err)
		}
	}); err != nil {
		t.Fatal(err)
	}

	mutated := httptest.NewRecorder()
	engine.ServeHTTP(mutated, httptest.NewRequest(http.MethodGet, "/mutate", nil))
	recorder := httptest.NewRecorder()
	engine.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/normal", nil))
	if got := recorder.Header().Get("Content-Type"); got != "application/json; charset=utf-8" {
		t.Fatalf("content type leaked between requests = %q", got)
	}
	if got := mutated.Header().Get("Content-Type"); got != "text/plain; charset=utf-8" {
		t.Fatalf("previous response content type changed = %q", got)
	}
}

func TestResponseCannotBeWrittenTwice(t *testing.T) {
	engine := web.New()
	engine.Use(func(c *web.Context) {
		if err := c.String(http.StatusOK, "first"); err != nil {
			t.Fatal(err)
		}
		if err := c.String(http.StatusCreated, "second"); !errors.Is(err, web.ErrResponseCommitted) {
			t.Fatalf("second response error = %v", err)
		}
	})

	recorder := httptest.NewRecorder()
	engine.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/", nil))
	if recorder.Code != http.StatusOK || recorder.Body.String() != "first" {
		t.Fatalf("response = %d %q", recorder.Code, recorder.Body.String())
	}
}

func TestContextSetDBAndRouterKeepsLatestRequestDependencies(t *testing.T) {
	firstDB := &orm.DB{}
	secondDB := &orm.DB{}
	firstRouter := &orm.Router{}
	secondRouter := &orm.Router{}
	engine := web.New()
	if err := engine.GET("/dependencies", func(c *web.Context) {
		c.SetDB(firstDB)
		c.SetRouter(firstRouter)
		c.SetDB(secondDB)
		c.SetRouter(secondRouter)
		if db, ok := web.DBFromContext(c.RequestContext()); !ok || db != secondDB {
			t.Fatalf("request database = %p, %v", db, ok)
		}
		if router, ok := web.RouterFromContext(c.RequestContext()); !ok || router != secondRouter {
			t.Fatalf("request router = %p, %v", router, ok)
		}
		_ = c.NoContent(http.StatusNoContent)
	}); err != nil {
		t.Fatal(err)
	}
	recorder := httptest.NewRecorder()
	engine.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/dependencies", nil))
	if recorder.Code != http.StatusNoContent {
		t.Fatalf("status = %d", recorder.Code)
	}
}

func TestResponseWriterPreservesStandardCapabilities(t *testing.T) {
	engine := web.New()
	engine.Use(func(c *web.Context) {
		flusher, ok := c.Writer.(http.Flusher)
		if !ok {
			t.Fatal("response writer does not implement http.Flusher")
		}
		if writer, ok := c.Writer.(interface{ WriteString(string) (int, error) }); !ok {
			t.Fatal("response writer does not implement WriteString")
		} else if _, err := writer.WriteString("stream"); err != nil {
			t.Fatal(err)
		}
		flusher.Flush()
	})

	recorder := httptest.NewRecorder()
	engine.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/", nil))
	if recorder.Code != http.StatusOK || recorder.Body.String() != "stream" {
		t.Fatalf("response = %d %q", recorder.Code, recorder.Body.String())
	}
}

type stringTrackingResponseWriter struct {
	header       http.Header
	status       int
	body         strings.Builder
	writeCalls   int
	stringWrites int
}

func (w *stringTrackingResponseWriter) Header() http.Header {
	if w.header == nil {
		w.header = make(http.Header)
	}
	return w.header
}

func (w *stringTrackingResponseWriter) WriteHeader(status int) {
	if w.status == 0 {
		w.status = status
	}
}

func (w *stringTrackingResponseWriter) Write(body []byte) (int, error) {
	w.writeCalls++
	return w.body.Write(body)
}

func (w *stringTrackingResponseWriter) WriteString(body string) (int, error) {
	w.stringWrites++
	return w.body.WriteString(body)
}

func TestStringUsesUnderlyingStringWriter(t *testing.T) {
	engine := web.New()
	if err := engine.GET("/plain", func(c *web.Context) {
		if err := c.String(http.StatusOK, "plain response"); err != nil {
			t.Fatal(err)
		}
	}); err != nil {
		t.Fatal(err)
	}
	writer := new(stringTrackingResponseWriter)
	engine.ServeHTTP(writer, httptest.NewRequest(http.MethodGet, "/plain", nil))
	if writer.status != http.StatusOK || writer.body.String() != "plain response" {
		t.Fatalf("response = %d %q", writer.status, writer.body.String())
	}
	if writer.stringWrites != 1 || writer.writeCalls != 0 {
		t.Fatalf("write calls = string:%d bytes:%d", writer.stringWrites, writer.writeCalls)
	}
}

func TestEngineRoutesRequestsAndExposesParams(t *testing.T) {
	engine := web.New()
	if err := engine.GET("/users/:id", func(c *web.Context) {
		if err := c.String(http.StatusOK, c.Param("id")); err != nil {
			t.Fatal(err)
		}
	}); err != nil {
		t.Fatal(err)
	}
	if err := engine.GET("/users/list", func(c *web.Context) {
		if err := c.String(http.StatusOK, "static"); err != nil {
			t.Fatal(err)
		}
	}); err != nil {
		t.Fatal(err)
	}
	if err := engine.GET("/files/*path", func(c *web.Context) {
		if err := c.String(http.StatusOK, c.Param("path")); err != nil {
			t.Fatal(err)
		}
	}); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		path string
		body string
	}{
		{path: "/users/list", body: "static"},
		{path: "/users/42", body: "42"},
		{path: "/files/a/b.txt", body: "a/b.txt"},
	}
	for _, test := range tests {
		recorder := httptest.NewRecorder()
		engine.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, test.path, nil))
		if recorder.Code != http.StatusOK || recorder.Body.String() != test.body {
			t.Fatalf("path %q response = %d %q", test.path, recorder.Code, recorder.Body.String())
		}
	}
}

func TestEngineReturns405AndAllow(t *testing.T) {
	engine := web.New()
	if err := engine.POST("/orders", func(c *web.Context) {
		if err := c.NoContent(http.StatusCreated); err != nil {
			t.Fatal(err)
		}
	}); err != nil {
		t.Fatal(err)
	}
	recorder := httptest.NewRecorder()
	engine.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/orders", nil))
	if recorder.Code != http.StatusMethodNotAllowed || recorder.Header().Get("Allow") != http.MethodPost {
		t.Fatalf("response = %d allow=%q", recorder.Code, recorder.Header().Get("Allow"))
	}
}

func TestEngineRejectsInvalidAndLateRouteRegistration(t *testing.T) {
	engine := web.New()
	if err := engine.GET("/items", func(c *web.Context) {}); err != nil {
		t.Fatal(err)
	}
	if err := engine.GET("/items", func(c *web.Context) {}); !errors.Is(err, web.ErrRouteConflict) {
		t.Fatalf("duplicate route error = %v", err)
	}
	if err := engine.GET("/items/:id", nil); !errors.Is(err, web.ErrNoHandler) {
		t.Fatalf("nil handler error = %v", err)
	}
	engine.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/items", nil))
	if err := engine.GET("/later", func(c *web.Context) {}); !errors.Is(err, web.ErrRoutesFrozen) {
		t.Fatalf("late route error = %v", err)
	}
}

func TestEngineRunsGlobalMiddlewareBeforeRouteHandler(t *testing.T) {
	engine := web.New()
	var order []string
	engine.Use(func(c *web.Context) {
		order = append(order, "before")
		c.Next()
		order = append(order, "after")
	})
	if err := engine.GET("/ready", func(c *web.Context) {
		order = append(order, "route")
		if err := c.NoContent(http.StatusNoContent); err != nil {
			t.Fatal(err)
		}
	}); err != nil {
		t.Fatal(err)
	}
	engine.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/ready", nil))
	if !reflect.DeepEqual(order, []string{"before", "route", "after"}) {
		t.Fatalf("order = %#v", order)
	}
}

func TestEngineRendersHTMLTemplate(t *testing.T) {
	directory := t.TempDir()
	file := filepath.Join(directory, "index.html")
	if err := os.WriteFile(file, []byte(`<h1>{{.Title}}</h1>`), 0o600); err != nil {
		t.Fatal(err)
	}
	engine := web.New()
	if err := engine.LoadTemplates(filepath.Join(directory, "*.html")); err != nil {
		t.Fatal(err)
	}
	if err := engine.GET("/", func(c *web.Context) {
		if err := c.HTML(http.StatusOK, "index.html", map[string]string{"Title": `<unsafe>`}); err != nil {
			t.Fatal(err)
		}
	}); err != nil {
		t.Fatal(err)
	}
	recorder := httptest.NewRecorder()
	engine.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/", nil))
	if recorder.Code != http.StatusOK || recorder.Body.String() != "<h1>&lt;unsafe&gt;</h1>" {
		t.Fatalf("response = %d %q", recorder.Code, recorder.Body.String())
	}
}

func TestContextRedirect(t *testing.T) {
	engine := web.New()
	if err := engine.GET("/old", func(c *web.Context) {
		if err := c.Redirect(http.StatusMovedPermanently, "/new"); err != nil {
			t.Fatal(err)
		}
	}); err != nil {
		t.Fatal(err)
	}
	recorder := httptest.NewRecorder()
	engine.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/old", nil))
	if recorder.Code != http.StatusMovedPermanently || recorder.Header().Get("Location") != "/new" {
		t.Fatalf("response = %d location=%q", recorder.Code, recorder.Header().Get("Location"))
	}
}

func TestEngineCustomizesFrameworkErrors(t *testing.T) {
	engine := web.New()
	if err := engine.SetErrorHandler(func(c *web.Context, status int, code, message string) {
		if err := c.String(status, code); err != nil {
			t.Fatal(err)
		}
	}); err != nil {
		t.Fatal(err)
	}
	recorder := httptest.NewRecorder()
	engine.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/missing", nil))
	if recorder.Code != http.StatusNotFound || recorder.Body.String() != "not_found" {
		t.Fatalf("response = %d %q", recorder.Code, recorder.Body.String())
	}
}

func TestEngineSetTemplatesRejectsNil(t *testing.T) {
	engine := web.New()
	if err := engine.SetTemplates(nil); !errors.Is(err, web.ErrTemplatesNotConfigured) {
		t.Fatalf("nil templates error = %v", err)
	}
	if _, err := render.New(nil); !errors.Is(err, render.ErrNilTemplateSet) {
		t.Fatalf("nil template set error = %v", err)
	}
}

func TestEngineAcceptsCustomRenderer(t *testing.T) {
	engine := web.New()
	if err := engine.SetRenderer(render.RendererFunc(func(name string, data any) ([]byte, error) {
		if name != "dashboard" || data.(string) != "alice" {
			t.Fatalf("renderer input = %q %#v", name, data)
		}
		return []byte("custom dashboard"), nil
	})); err != nil {
		t.Fatal(err)
	}
	if err := engine.GET("/dashboard", func(c *web.Context) {
		if err := c.HTML(http.StatusOK, "dashboard", "alice"); err != nil {
			t.Fatal(err)
		}
	}); err != nil {
		t.Fatal(err)
	}
	recorder := httptest.NewRecorder()
	engine.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/dashboard", nil))
	if recorder.Code != http.StatusOK || recorder.Body.String() != "custom dashboard" {
		t.Fatalf("custom renderer response = %d %q", recorder.Code, recorder.Body.String())
	}
}

func TestContextShouldBindUsesRouteAndQueryValues(t *testing.T) {
	type request struct {
		ID   int64  `path:"id" validate:"gt=0"`
		Name string `query:"name" validate:"required"`
	}
	engine := web.New()
	if err := engine.GET("/users/:id", func(c *web.Context) {
		var input request
		if err := c.ShouldBind(&input); err != nil {
			t.Fatalf("bind error = %v", err)
		}
		if err := c.JSON(http.StatusOK, input); err != nil {
			t.Fatal(err)
		}
	}); err != nil {
		t.Fatal(err)
	}
	recorder := httptest.NewRecorder()
	engine.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/users/9?name=alice", nil))
	if recorder.Code != http.StatusOK || recorder.Body.String() != `{"ID":9,"Name":"alice"}` {
		t.Fatalf("response = %d %q", recorder.Code, recorder.Body.String())
	}
}

func TestContextShouldBindJSONAndBindingConfig(t *testing.T) {
	type inputRequest struct {
		Name string `json:"name" validate:"required"`
	}
	engine := web.New()
	if err := engine.SetBindingConfig(binding.Config{MaxBodyBytes: 8}); err != nil {
		t.Fatal(err)
	}
	if err := engine.POST("/users", func(c *web.Context) {
		var input inputRequest
		if err := c.ShouldBindJSON(&input); err != nil {
			if writeErr := c.Error(http.StatusBadRequest, "invalid_request", "invalid request"); writeErr != nil {
				t.Fatal(writeErr)
			}
			return
		}
		if err := c.NoContent(http.StatusCreated); err != nil {
			t.Fatal(err)
		}
	}); err != nil {
		t.Fatal(err)
	}
	recorder := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/users", strings.NewReader(`{"name":"too-long"}`))
	req.Header.Set("Content-Type", "application/json")
	engine.ServeHTTP(recorder, req)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status = %d", recorder.Code)
	}
}

func TestRouterGroupsPrefixMiddlewareAndNesting(t *testing.T) {
	engine := web.New()
	order := make([]string, 0, 4)
	group, err := engine.Group("/api/", func(c *web.Context) {
		order = append(order, "group")
		c.Next()
	})
	if err != nil {
		t.Fatal(err)
	}
	nested, err := group.Group("/v1", func(c *web.Context) {
		order = append(order, "nested")
		c.Next()
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := nested.GET("/users/:id", func(c *web.Context) {
		order = append(order, "route")
		_ = c.String(http.StatusOK, c.Param("id"))
	}); err != nil {
		t.Fatal(err)
	}
	recorder := httptest.NewRecorder()
	engine.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/v1/users/42", nil))
	if recorder.Code != http.StatusOK || recorder.Body.String() != "42" {
		t.Fatalf("response = %d %q", recorder.Code, recorder.Body.String())
	}
	if !reflect.DeepEqual(order, []string{"group", "nested", "route"}) {
		t.Fatalf("middleware order = %#v", order)
	}
}

func TestRouterGroupRejectsInvalidPrefixAndLateRegistration(t *testing.T) {
	engine := web.New()
	for _, prefix := range []string{"api", "/api//v1", "/files/*path"} {
		if _, err := engine.Group(prefix); !errors.Is(err, web.ErrInvalidPath) {
			t.Fatalf("prefix %q error = %v", prefix, err)
		}
	}
	group, err := engine.Group("/api")
	if err != nil {
		t.Fatal(err)
	}
	if err := group.GET("/health", func(c *web.Context) { _ = c.NoContent(http.StatusNoContent) }); err != nil {
		t.Fatal(err)
	}
	engine.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/api/health", nil))
	if _, err := engine.Group("/later"); !errors.Is(err, web.ErrRoutesFrozen) {
		t.Fatalf("late group error = %v", err)
	}
}

func TestStaticServesFilesWithSafeHeadersAndHEAD(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "app.js"), []byte("console.log('ok')"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(root, "nested"), 0o755); err != nil {
		t.Fatal(err)
	}
	engine := web.New()
	if err := engine.Static("/assets/", root); err != nil {
		t.Fatal(err)
	}

	recorder := httptest.NewRecorder()
	engine.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/assets/app.js", nil))
	if recorder.Code != http.StatusOK || recorder.Body.String() != "console.log('ok')" {
		t.Fatalf("static response = %d %q", recorder.Code, recorder.Body.String())
	}
	if got := recorder.Header().Get("Cache-Control"); got != "public, max-age=3600" {
		t.Fatalf("cache control = %q", got)
	}
	if got := recorder.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Fatalf("content type options = %q", got)
	}

	head := httptest.NewRecorder()
	engine.ServeHTTP(head, httptest.NewRequest(http.MethodHead, "/assets/app.js", nil))
	if head.Code != http.StatusOK || head.Body.Len() != 0 {
		t.Fatalf("HEAD response = %d body=%d", head.Code, head.Body.Len())
	}
}

func TestStaticRejectsTraversalDirectoriesAndEscapingSymlinks(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "public.txt"), []byte("public"), 0o644); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	secret := filepath.Join(outside, "secret.txt")
	if err := os.WriteFile(secret, []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secret, filepath.Join(root, "link.txt")); err != nil {
		t.Skipf("symlink is unavailable: %v", err)
	}
	if err := os.Mkdir(filepath.Join(root, "dir"), 0o755); err != nil {
		t.Fatal(err)
	}
	engine := web.New()
	if err := engine.Static("/assets", root); err != nil {
		t.Fatal(err)
	}
	for _, requestPath := range []string{"/assets/../secret.txt", "/assets/dir", "/assets/link.txt"} {
		recorder := httptest.NewRecorder()
		engine.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, requestPath, nil))
		if recorder.Code != http.StatusNotFound || strings.Contains(recorder.Body.String(), "secret") {
			t.Fatalf("unsafe path %q response = %d %q", requestPath, recorder.Code, recorder.Body.String())
		}
	}
}

func TestStaticRegistrationIsAtomicOnRouteConflict(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "app.js"), []byte("original"), 0o644); err != nil {
		t.Fatal(err)
	}
	engine := web.New()
	if err := engine.GET("/assets/*path", func(c *web.Context) { _ = c.String(http.StatusOK, "existing") }); err != nil {
		t.Fatal(err)
	}
	if err := engine.Static("/assets", root); !errors.Is(err, web.ErrRouteConflict) {
		t.Fatalf("static conflict error = %v", err)
	}
	recorder := httptest.NewRecorder()
	engine.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/assets/app.js", nil))
	if recorder.Code != http.StatusOK || recorder.Body.String() != "existing" {
		t.Fatalf("route changed after failed static registration = %d %q", recorder.Code, recorder.Body.String())
	}
}

func TestRouterGroupStaticAppliesGroupMiddleware(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "app.css"), []byte("body{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	engine := web.New()
	called := false
	group, err := engine.Group("/web", func(c *web.Context) {
		called = true
		c.Next()
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := group.Static("/assets", root); err != nil {
		t.Fatal(err)
	}
	recorder := httptest.NewRecorder()
	engine.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/web/assets/app.css", nil))
	if recorder.Code != http.StatusOK || recorder.Body.String() != "body{}" || !called {
		t.Fatalf("group static response = %d %q middleware=%v", recorder.Code, recorder.Body.String(), called)
	}
}

func TestMultipartUploadIsBoundSavedAndCleaned(t *testing.T) {
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	if err := writer.WriteField("title", "invoice"); err != nil {
		t.Fatal(err)
	}
	fileWriter, err := writer.CreateFormFile("attachment", "invoice.txt")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fileWriter.Write([]byte("file contents")); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}

	root := t.TempDir()
	destination := filepath.Join(root, "saved.txt")
	engine := web.New()
	if err := engine.POST("/upload", func(c *web.Context) {
		file, err := c.FormFile("attachment")
		if err != nil {
			t.Fatal(err)
		}
		if file.Filename != "invoice.txt" {
			t.Fatalf("filename = %q", file.Filename)
		}
		if err := c.SaveUploadedFile(file, destination); err != nil {
			t.Fatal(err)
		}
		_ = c.String(http.StatusCreated, "uploaded")
	}); err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/upload", bytes.NewReader(body.Bytes()))
	request.Header.Set("Content-Type", writer.FormDataContentType())
	recorder := httptest.NewRecorder()
	engine.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusCreated {
		t.Fatalf("upload response = %d %q", recorder.Code, recorder.Body.String())
	}
	saved, err := os.ReadFile(destination)
	if err != nil || string(saved) != "file contents" {
		t.Fatalf("saved file = %q, err=%v", saved, err)
	}
}

func TestMultipartUploadRejectsUnsafeFilenameAndBodyLimit(t *testing.T) {
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	fileWriter, err := writer.CreateFormFile("attachment", "../secret.txt")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = fileWriter.Write([]byte("secret"))
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	engine := web.New()
	if err := engine.POST("/upload", func(c *web.Context) {
		if _, err := c.FormFile("attachment"); err != nil {
			t.Fatal(err)
		}
		_ = c.NoContent(http.StatusUnprocessableEntity)
	}); err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/upload", bytes.NewReader(body.Bytes()))
	request.Header.Set("Content-Type", writer.FormDataContentType())
	recorder := httptest.NewRecorder()
	engine.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusUnprocessableEntity {
		t.Fatalf("unsafe upload response = %d", recorder.Code)
	}
	if !errors.Is(web.ValidateUploadFilename("../secret.txt"), web.ErrUnsafeUploadFilename) {
		t.Fatal("unsafe filename was accepted")
	}

	limited := web.New()
	if err := limited.SetBindingConfig(binding.Config{MaxBodyBytes: 32}); err != nil {
		t.Fatal(err)
	}
	if err := limited.POST("/upload", func(c *web.Context) {
		_, err := c.FormFile("attachment")
		if !errors.Is(err, binding.ErrBodyTooLarge) {
			t.Fatalf("body limit error = %v", err)
		}
		_ = c.NoContent(http.StatusRequestEntityTooLarge)
	}); err != nil {
		t.Fatal(err)
	}
	limitedRecorder := httptest.NewRecorder()
	limitedRequest := httptest.NewRequest(http.MethodPost, "/upload", bytes.NewReader(body.Bytes()))
	limitedRequest.Header.Set("Content-Type", writer.FormDataContentType())
	limited.ServeHTTP(limitedRecorder, limitedRequest)
	if limitedRecorder.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("limited upload response = %d", limitedRecorder.Code)
	}
}

type countingReadCloser struct {
	reader *bytes.Reader
	reads  int
}

func (r *countingReadCloser) Read(p []byte) (int, error) {
	r.reads++
	return r.reader.Read(p)
}

func (r *countingReadCloser) Close() error { return nil }

func TestMultipartFormRejectsKnownOversizeBeforeReadingBody(t *testing.T) {
	engine := web.New()
	if err := engine.SetBindingConfig(binding.Config{MaxBodyBytes: 32}); err != nil {
		t.Fatal(err)
	}
	if err := engine.POST("/upload", func(c *web.Context) {
		_, err := c.MultipartForm()
		if !errors.Is(err, binding.ErrBodyTooLarge) {
			t.Fatalf("body limit error = %v", err)
		}
		_ = c.NoContent(http.StatusRequestEntityTooLarge)
	}); err != nil {
		t.Fatal(err)
	}

	request := httptest.NewRequest(http.MethodPost, "/upload", nil)
	body := &countingReadCloser{reader: bytes.NewReader([]byte("multipart body"))}
	request.Body = body
	request.ContentLength = 64
	request.Header.Set("Content-Type", "multipart/form-data; boundary=unused")
	recorder := httptest.NewRecorder()
	engine.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversize response = %d", recorder.Code)
	}
	if body.reads != 0 {
		t.Fatalf("oversize request body was read %d times", body.reads)
	}
}

func TestMultipartFormMapsNonMultipartError(t *testing.T) {
	engine := web.New()
	if err := engine.POST("/upload", func(c *web.Context) {
		_, err := c.MultipartForm()
		if !errors.Is(err, web.ErrNotMultipart) {
			t.Fatalf("non-multipart error = %v", err)
		}
		_ = c.NoContent(http.StatusUnsupportedMediaType)
	}); err != nil {
		t.Fatal(err)
	}
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/upload", strings.NewReader("name=invoice"))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	engine.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("non-multipart response = %d", recorder.Code)
	}
}

func TestMultipartFormPreservesFormForBinding(t *testing.T) {
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	if err := writer.WriteField("title", "invoice"); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	engine := web.New()
	if err := engine.POST("/form", func(c *web.Context) {
		if _, err := c.MultipartForm(); err != nil {
			t.Fatal(err)
		}
		var request struct {
			Title string `form:"title"`
		}
		if err := c.Bind(&request); err != nil || request.Title != "invoice" {
			t.Fatalf("bound form = %#v, err=%v", request, err)
		}
		if _, err := io.ReadAll(c.Request.Body); err != nil {
			t.Fatal(err)
		}
		_ = c.NoContent(http.StatusNoContent)
	}); err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/form", bytes.NewReader(body.Bytes()))
	request.Header.Set("Content-Type", writer.FormDataContentType())
	recorder := httptest.NewRecorder()
	engine.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusNoContent {
		t.Fatalf("multipart form response = %d", recorder.Code)
	}
}

func TestContextHijackUsesStandardResponseController(t *testing.T) {
	engine := web.New()
	if err := engine.GET("/ws", func(c *web.Context) {
		if _, _, err := c.Hijack(); err == nil {
			t.Fatalf("hijack error = %v", err)
		}
		_ = c.NoContent(http.StatusNotImplemented)
	}); err != nil {
		t.Fatal(err)
	}
	recorder := httptest.NewRecorder()
	engine.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/ws", nil))
	if recorder.Code != http.StatusNotImplemented {
		t.Fatalf("hijack fallback response = %d", recorder.Code)
	}
}

func TestContextPoolClearsRequestStateBetweenRequests(t *testing.T) {
	engine := web.New()
	if err := engine.GET("/pool", func(c *web.Context) {
		if _, ok := c.Get("previous"); ok {
			t.Fatal("request value leaked from a previous request")
		}
		if _, ok := c.Get("request_id"); ok {
			t.Fatal("special request value leaked from a previous request")
		}
		c.Set("previous", "request-local")
		c.Set("request_id", "special-request-local")
		_ = c.NoContent(http.StatusNoContent)
	}); err != nil {
		t.Fatal(err)
	}
	for attempt := 0; attempt < 3; attempt++ {
		recorder := httptest.NewRecorder()
		engine.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/pool", nil))
		if recorder.Code != http.StatusNoContent {
			t.Fatalf("request %d status = %d", attempt, recorder.Code)
		}
	}
}

func TestPreparedRouteChainIncludesLateGlobalMiddleware(t *testing.T) {
	engine := web.New()
	called := 0
	if err := engine.GET("/prepared", func(c *web.Context) {
		called++
		if called == 1 {
			if value, ok := c.Get("middleware"); !ok || value != true {
				t.Fatal("first global middleware was not included")
			}
		}
		if called == 2 {
			if value, ok := c.Get("second"); !ok || value != true {
				t.Fatal("refreshed global middleware was not included")
			}
		}
		_ = c.NoContent(http.StatusNoContent)
	}); err != nil {
		t.Fatal(err)
	}
	engine.Use(func(c *web.Context) { c.Set("middleware", true); c.Next() })
	first := httptest.NewRecorder()
	engine.ServeHTTP(first, httptest.NewRequest(http.MethodGet, "/prepared", nil))
	if first.Code != http.StatusNoContent || called != 1 {
		t.Fatalf("first prepared response = %d, called=%d", first.Code, called)
	}
	engine.Use(func(c *web.Context) { c.Set("second", true); c.Next() })
	second := httptest.NewRecorder()
	engine.ServeHTTP(second, httptest.NewRequest(http.MethodGet, "/prepared", nil))
	if second.Code != http.StatusNoContent || called != 2 {
		t.Fatalf("second prepared response = %d, called=%d", second.Code, called)
	}
}
