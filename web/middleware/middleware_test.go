package middleware_test

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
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

func TestTimeoutPreservesParentCancellation(t *testing.T) {
	engine := web.New()
	engine.Use(middleware.Timeout(time.Second))
	if err := engine.GET("/cancelled", func(c *web.Context) {
		if c.RequestContext().Err() != context.Canceled {
			t.Fatalf("request context error = %v", c.RequestContext().Err())
		}
		if err := c.NoContent(http.StatusNoContent); err != nil {
			t.Fatal(err)
		}
	}); err != nil {
		t.Fatal(err)
	}
	parent, cancel := context.WithCancel(context.Background())
	cancel()
	request := httptest.NewRequest(http.MethodGet, "/cancelled", nil).WithContext(parent)
	recorder := httptest.NewRecorder()
	engine.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusNoContent {
		t.Fatalf("response = %d", recorder.Code)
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

func TestRequestIDAndTraceContextComposeInEitherOrder(t *testing.T) {
	engine := web.New()
	engine.Use(middleware.TraceContext(), middleware.RequestID())
	if err := engine.GET("/metadata", func(c *web.Context) {
		if middleware.GetRequestID(c.RequestContext()) == "" {
			t.Fatal("request id was not propagated")
		}
		if middleware.GetTraceID(c.RequestContext()) == "" {
			t.Fatal("trace id was not propagated")
		}
		if c.RequestContext().Value("request_id") == nil || c.RequestContext().Value("trace_id") == nil {
			t.Fatal("legacy metadata keys were not propagated")
		}
		if err := c.NoContent(http.StatusNoContent); err != nil {
			t.Fatal(err)
		}
	}); err != nil {
		t.Fatal(err)
	}

	recorder := httptest.NewRecorder()
	engine.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/metadata", nil))
	if recorder.Code != http.StatusNoContent {
		t.Fatalf("status = %d", recorder.Code)
	}
}

func TestRequestContextMetadataIsNotReusedAcrossRequests(t *testing.T) {
	engine := web.New()
	engine.Use(middleware.RequestID())
	var first context.Context
	if err := engine.GET("/metadata", func(c *web.Context) {
		if first == nil {
			first = c.RequestContext()
		}
		if err := c.NoContent(http.StatusNoContent); err != nil {
			t.Fatal(err)
		}
	}); err != nil {
		t.Fatal(err)
	}
	firstRequest := httptest.NewRequest(http.MethodGet, "/metadata", nil)
	firstRequest.Header.Set(middleware.RequestIDHeader, "first-request")
	engine.ServeHTTP(httptest.NewRecorder(), firstRequest)
	secondRequest := httptest.NewRequest(http.MethodGet, "/metadata", nil)
	secondRequest.Header.Set(middleware.RequestIDHeader, "second-request")
	engine.ServeHTTP(httptest.NewRecorder(), secondRequest)
	if got := first.Value("request_id"); got != "first-request" {
		t.Fatalf("retained request context value = %v", got)
	}
}

func TestTraceContextValidatesDepth(t *testing.T) {
	cases := []struct {
		value string
		valid bool
	}{
		{value: "", valid: false},
		{value: "0", valid: true},
		{value: "+2", valid: true},
		{value: "-0", valid: true},
		{value: "64", valid: true},
		{value: "65", valid: false},
		{value: "-1", valid: false},
		{value: "depth", valid: false},
	}
	for _, test := range cases {
		t.Run(test.value, func(t *testing.T) {
			engine := web.New()
			engine.Use(middleware.TraceContext())
			if err := engine.GET("/trace", func(c *web.Context) {
				_, found := c.RequestContext().Value("trace_depth").(string)
				if found != test.valid {
					t.Fatalf("trace depth %q found=%v, want %v", test.value, found, test.valid)
				}
				c.NoContent(http.StatusNoContent)
			}); err != nil {
				t.Fatal(err)
			}
			request := httptest.NewRequest(http.MethodGet, "/trace", nil)
			request.Header.Set(middleware.TraceDepthHeader, test.value)
			engine.ServeHTTP(httptest.NewRecorder(), request)
		})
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

func TestCSRFSignsCookieAndValidatesHeader(t *testing.T) {
	secret := []byte("01234567890123456789012345678901")
	engine := web.New()
	engine.Use(middleware.CSRF(middleware.CSRFConfig{Secret: secret}))
	if err := engine.GET("/form", func(c *web.Context) { _ = c.String(http.StatusOK, "form") }); err != nil {
		t.Fatal(err)
	}
	if err := engine.POST("/form", func(c *web.Context) { _ = c.String(http.StatusCreated, "saved") }); err != nil {
		t.Fatal(err)
	}

	get := httptest.NewRecorder()
	engine.ServeHTTP(get, httptest.NewRequest(http.MethodGet, "/form", nil))
	csrfCookie := get.Result().Cookies()
	if len(csrfCookie) != 1 || csrfCookie[0].Name != "_csrf" || csrfCookie[0].Value == "" {
		t.Fatalf("CSRF cookie = %#v", csrfCookie)
	}

	post := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/form", nil)
	request.AddCookie(csrfCookie[0])
	request.Header.Set("X-CSRF-Token", csrfCookie[0].Value)
	engine.ServeHTTP(post, request)
	if post.Code != http.StatusCreated || post.Body.String() != "saved" {
		t.Fatalf("valid CSRF response = %d %q", post.Code, post.Body.String())
	}

	denied := httptest.NewRecorder()
	request = httptest.NewRequest(http.MethodPost, "/form", nil)
	request.AddCookie(csrfCookie[0])
	request.Header.Set("X-CSRF-Token", "invalid")
	engine.ServeHTTP(denied, request)
	if denied.Code != http.StatusForbidden || strings.Contains(denied.Body.String(), csrfCookie[0].Value) {
		t.Fatalf("invalid CSRF response = %d %q", denied.Code, denied.Body.String())
	}
}

func TestCSRFFormTokenPreservesRequestBody(t *testing.T) {
	secret := []byte("01234567890123456789012345678901")
	engine := web.New()
	engine.Use(middleware.CSRF(middleware.CSRFConfig{Secret: secret}))
	if err := engine.GET("/form", func(c *web.Context) { _ = c.NoContent(http.StatusNoContent) }); err != nil {
		t.Fatal(err)
	}
	if err := engine.POST("/form", func(c *web.Context) {
		body, err := io.ReadAll(c.Request.Body)
		if err != nil || string(body) != "csrf_token="+url.QueryEscape(tokenFromRequest(c.Request))+"&name=order" {
			t.Fatalf("restored body = %q, err=%v", body, err)
		}
		_ = c.NoContent(http.StatusNoContent)
	}); err != nil {
		t.Fatal(err)
	}
	get := httptest.NewRecorder()
	engine.ServeHTTP(get, httptest.NewRequest(http.MethodGet, "/form", nil))
	cookie := get.Result().Cookies()[0]
	request := httptest.NewRequest(http.MethodPost, "/form", strings.NewReader("csrf_token="+url.QueryEscape(cookie.Value)+"&name=order"))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.AddCookie(cookie)
	recorder := httptest.NewRecorder()
	engine.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusNoContent {
		t.Fatalf("form CSRF response = %d %q", recorder.Code, recorder.Body.String())
	}
}

func tokenFromRequest(request *http.Request) string {
	cookie, _ := request.Cookie("_csrf")
	if cookie == nil {
		return ""
	}
	return cookie.Value
}

func TestCSRFRejectsWeakConfiguration(t *testing.T) {
	if _, err := middleware.NewCSRF(middleware.CSRFConfig{Secret: []byte("short")}); !errors.Is(err, middleware.ErrInvalidCSRFConfig) {
		t.Fatalf("weak secret error = %v", err)
	}
}

func TestRateLimitUsesDirectPeerAndReturnsRetryHeaders(t *testing.T) {
	engine := web.New()
	engine.Use(middleware.RateLimit(middleware.RateLimitConfig{Limit: 2, Window: time.Minute}))
	if err := engine.GET("/limited", func(c *web.Context) { _ = c.NoContent(http.StatusNoContent) }); err != nil {
		t.Fatal(err)
	}
	for attempt := 0; attempt < 2; attempt++ {
		request := httptest.NewRequest(http.MethodGet, "/limited", nil)
		request.RemoteAddr = "192.0.2.10:1234"
		recorder := httptest.NewRecorder()
		engine.ServeHTTP(recorder, request)
		if recorder.Code != http.StatusNoContent {
			t.Fatalf("allowed response %d = %d", attempt, recorder.Code)
		}
	}
	denied := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/limited", nil)
	request.RemoteAddr = "192.0.2.10:1234"
	engine.ServeHTTP(denied, request)
	if denied.Code != http.StatusTooManyRequests || denied.Header().Get("Retry-After") == "" || denied.Header().Get("X-RateLimit-Remaining") != "0" {
		t.Fatalf("limited response = %d %#v", denied.Code, denied.Header())
	}

	differentPeer := httptest.NewRecorder()
	request = httptest.NewRequest(http.MethodGet, "/limited", nil)
	request.RemoteAddr = "192.0.2.11:1234"
	engine.ServeHTTP(differentPeer, request)
	if differentPeer.Code != http.StatusNoContent {
		t.Fatalf("different peer response = %d", differentPeer.Code)
	}
}

func TestRateLimitCustomKeyAndCapacity(t *testing.T) {
	engine := web.New()
	engine.Use(middleware.RateLimit(middleware.RateLimitConfig{
		Limit:   1,
		Window:  time.Minute,
		MaxKeys: 1,
		Key: func(request *http.Request) string {
			return request.Header.Get("X-Consumer")
		},
	}))
	if err := engine.GET("/limited", func(c *web.Context) { _ = c.NoContent(http.StatusNoContent) }); err != nil {
		t.Fatal(err)
	}
	first := httptest.NewRequest(http.MethodGet, "/limited", nil)
	first.Header.Set("X-Consumer", "one")
	firstRecorder := httptest.NewRecorder()
	engine.ServeHTTP(firstRecorder, first)
	if firstRecorder.Code != http.StatusNoContent {
		t.Fatalf("first custom key response = %d", firstRecorder.Code)
	}
	second := httptest.NewRequest(http.MethodGet, "/limited", nil)
	second.Header.Set("X-Consumer", "two")
	secondRecorder := httptest.NewRecorder()
	engine.ServeHTTP(secondRecorder, second)
	if secondRecorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("capacity response = %d", secondRecorder.Code)
	}
}

func TestRateLimitRejectsInvalidConfiguration(t *testing.T) {
	if _, err := middleware.NewRateLimit(middleware.RateLimitConfig{Limit: 0, Window: time.Minute}); !errors.Is(err, middleware.ErrInvalidRateLimitConfig) {
		t.Fatalf("invalid rate limit error = %v", err)
	}
}

func TestIPAccessAllowDenyAndPrecedence(t *testing.T) {
	engine := web.New()
	engine.Use(middleware.IPAccess(middleware.IPAccessConfig{
		Allow: []string{"192.0.2.0/24"},
		Deny:  []string{"192.0.2.10"},
	}))
	if err := engine.GET("/private", func(c *web.Context) { _ = c.NoContent(http.StatusNoContent) }); err != nil {
		t.Fatal(err)
	}
	for remote, want := range map[string]int{
		"192.0.2.9:1234":    http.StatusNoContent,
		"192.0.2.10:1234":   http.StatusForbidden,
		"198.51.100.4:1234": http.StatusForbidden,
	} {
		request := httptest.NewRequest(http.MethodGet, "/private", nil)
		request.RemoteAddr = remote
		recorder := httptest.NewRecorder()
		engine.ServeHTTP(recorder, request)
		if recorder.Code != want {
			t.Fatalf("remote %q status = %d, want %d", remote, recorder.Code, want)
		}
	}
}

func TestIPAccessUsesExplicitIPResolver(t *testing.T) {
	engine := web.New()
	engine.Use(middleware.IPAccess(middleware.IPAccessConfig{
		Allow: []string{"203.0.113.0/24"},
		IP: func(request *http.Request) net.IP {
			return net.ParseIP(request.Header.Get("X-Test-Client-IP"))
		},
	}))
	if err := engine.GET("/private", func(c *web.Context) { _ = c.NoContent(http.StatusNoContent) }); err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodGet, "/private", nil)
	request.RemoteAddr = "198.51.100.5:1234"
	request.Header.Set("X-Test-Client-IP", "203.0.113.8")
	recorder := httptest.NewRecorder()
	engine.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusNoContent {
		t.Fatalf("custom resolver status = %d", recorder.Code)
	}
}

func TestIPAccessRejectsInvalidNetwork(t *testing.T) {
	if _, err := middleware.NewIPAccess(middleware.IPAccessConfig{Allow: []string{"not-an-ip"}}); !errors.Is(err, middleware.ErrInvalidIPAccessConfig) {
		t.Fatalf("invalid IP access error = %v", err)
	}
}

func TestGzipCompressesEligibleResponses(t *testing.T) {
	engine := web.New()
	engine.Use(middleware.Gzip())
	if err := engine.GET("/data", func(c *web.Context) {
		_ = c.String(http.StatusOK, strings.Repeat("compressible response ", 40))
	}); err != nil {
		t.Fatal(err)
	}
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/data", nil)
	request.Header.Set("Accept-Encoding", "br, gzip;q=0.8")
	engine.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK || recorder.Header().Get("Content-Encoding") != "gzip" || recorder.Header().Get("Vary") != "Accept-Encoding" {
		t.Fatalf("gzip headers = %d %#v", recorder.Code, recorder.Header())
	}
	reader, err := gzip.NewReader(bytes.NewReader(recorder.Body.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := io.ReadAll(reader)
	if err != nil {
		t.Fatal(err)
	}
	_ = reader.Close()
	if string(decoded) != strings.Repeat("compressible response ", 40) {
		t.Fatalf("decoded body = %q", decoded)
	}
}

func TestGzipSkipsUnsupportedEncodingAndContent(t *testing.T) {
	engine := web.New()
	engine.Use(middleware.Gzip())
	if err := engine.GET("/plain", func(c *web.Context) { _ = c.String(http.StatusOK, "plain") }); err != nil {
		t.Fatal(err)
	}
	if err := engine.GET("/image", func(c *web.Context) {
		c.Header().Set("Content-Type", "image/png")
		_, _ = c.Write([]byte("binary"))
	}); err != nil {
		t.Fatal(err)
	}
	if err := engine.GET("/empty", func(c *web.Context) { _ = c.NoContent(http.StatusNoContent) }); err != nil {
		t.Fatal(err)
	}
	for path, accept := range map[string]string{"/plain": "gzip;q=0", "/image": "gzip", "/empty": "gzip"} {
		recorder := httptest.NewRecorder()
		request := httptest.NewRequest(http.MethodGet, path, nil)
		request.Header.Set("Accept-Encoding", accept)
		engine.ServeHTTP(recorder, request)
		if recorder.Header().Get("Content-Encoding") != "" {
			t.Fatalf("path %q unexpectedly compressed", path)
		}
	}
}

func TestGzipAcceptEncodingVariants(t *testing.T) {
	engine := web.New()
	engine.Use(middleware.Gzip())
	if err := engine.GET("/plain", func(c *web.Context) {
		_ = c.String(http.StatusOK, "compressible")
	}); err != nil {
		t.Fatal(err)
	}
	tests := map[string]bool{
		"gzip":            true,
		"GZip":            true,
		"br, gzip;q=0.8":  true,
		"gzip; q=0.5":     true,
		"gzip;q=0":        false,
		"gzip; q=invalid": false,
		"br":              false,
		"br, gzip;q=0, *": false,
		"*;q=0.8":         true,
		"gzip;level=fast": true,
		"br, deflate":     false,
		"gzip;q=-0.1":     false,
		"gzip;q=NaN":      false,
		"gzip;q=Infinity": true,
	}
	for accept, compressed := range tests {
		recorder := httptest.NewRecorder()
		request := httptest.NewRequest(http.MethodGet, "/plain", nil)
		request.Header.Set("Accept-Encoding", accept)
		engine.ServeHTTP(recorder, request)
		got := recorder.Header().Get("Content-Encoding") == "gzip"
		if got != compressed {
			t.Fatalf("Accept-Encoding %q compressed=%v, want %v", accept, got, compressed)
		}
	}
}

func TestMetricsCollectorTracksConcurrentRequests(t *testing.T) {
	metrics := middleware.NewMetrics()
	engine := web.New()
	engine.Use(metrics.Handler())
	if err := engine.GET("/ok", func(c *web.Context) { _ = c.NoContent(http.StatusNoContent) }); err != nil {
		t.Fatal(err)
	}
	const requestCount = 20
	var wait sync.WaitGroup
	wait.Add(requestCount)
	for index := 0; index < requestCount; index++ {
		go func() {
			defer wait.Done()
			engine.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/ok", nil))
		}()
	}
	wait.Wait()
	engine.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/missing", nil))
	snapshot := metrics.Snapshot()
	if snapshot.Requests != requestCount+1 || snapshot.Completed != requestCount+1 || snapshot.InFlight != 0 || snapshot.Errors != 1 || snapshot.ByStatus[http.StatusNoContent] != requestCount || snapshot.ByStatus[http.StatusNotFound] != 1 {
		t.Fatalf("metrics snapshot = %#v", snapshot)
	}
}
