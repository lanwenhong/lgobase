package web

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"strings"
	"sync"

	"github.com/lanwenhong/lgobase/orm"
	"github.com/lanwenhong/lgobase/web/binding"
	"github.com/lanwenhong/lgobase/web/render"

	"github.com/lanwenhong/lgobase/web/router"
)

var (
	ErrNilContext        = errors.New("web: nil context")
	ErrResponseCommitted = errors.New("web: response already committed")

	ErrInvalidMethod          = router.ErrInvalidMethod
	ErrInvalidPath            = router.ErrInvalidPath
	ErrRouteConflict          = router.ErrRouteConflict
	ErrNoHandler              = router.ErrNoHandler
	ErrRoutesFrozen           = router.ErrRoutesFrozen
	ErrTemplatesNotConfigured = errors.New("web: templates are not configured")
)

// Param is a named value captured from a route path.
type Param = router.Param

// Params contains the values captured by the matched route.
type Params = router.Params

// Context carries the standard request, response writer, and handler chain
// for one request. A Context belongs to a single request and must not be kept
// after the handler returns.
type Context struct {
	Request *http.Request
	Writer  http.ResponseWriter
	engine  *Engine

	handlers        []HandlerFunc
	index           int
	values          map[string]any
	specialValues   [4]any
	specialValueSet uint8
	params          Params
	paramsStorage   Params
	renderer        render.Renderer
	rendererLoaded  bool
	binding         binding.Config
	bindingLoaded   bool
	db              *orm.DB
	router          *orm.Router
	requestScope    *requestScopeContext
	response        *responseWriter
	multipartForm   *multipart.Form
	cleanups        []func()
	responseMem     responseWriter
}

func newContext(pool *sync.Pool, writer http.ResponseWriter, request *http.Request, handlers []HandlerFunc, engine *Engine) *Context {
	context, _ := pool.Get().(*Context)
	if context == nil {
		context = new(Context)
	}
	wrapped := &context.responseMem
	wrapped.ResponseWriter = writer

	context.Request = request
	context.Writer = wrapped
	context.engine = engine
	context.handlers = handlers
	context.index = -1
	context.response = wrapped
	return context
}

func (c *Context) addCleanup(cleanup func()) {
	if c == nil || cleanup == nil {
		return
	}
	c.cleanups = append(c.cleanups, cleanup)
}

func (c *Context) cleanup() {
	if c == nil {
		return
	}
	for index := len(c.cleanups) - 1; index >= 0; index-- {
		c.cleanups[index]()
	}
	c.cleanups = nil
}

func (c *Context) release(pool *sync.Pool) {
	if c == nil {
		return
	}
	if len(c.cleanups) > 0 {
		c.cleanup()
	}
	if c.multipartForm != nil {
		_ = c.multipartForm.RemoveAll()
	}
	if c.response != nil {
		c.response.reset()
	}
	c.Request = nil
	c.Writer = nil
	c.engine = nil
	c.handlers = nil
	if c.values != nil {
		if len(c.values) <= 16 {
			clear(c.values)
		} else {
			c.values = nil
		}
	}
	if c.specialValueSet != 0 {
		c.specialValues = [4]any{}
	}
	c.specialValueSet = 0
	c.params = nil
	c.paramsStorage = c.paramsStorage[:0]
	c.renderer = nil
	c.rendererLoaded = false
	c.binding = binding.Config{}
	c.bindingLoaded = false
	c.db = nil
	c.router = nil
	c.requestScope = nil
	c.response = nil
	c.multipartForm = nil
	pool.Put(c)
}

// Next executes the remaining handlers in registration order. A handler can
// call Next to run downstream handlers before its post-processing logic.
func (c *Context) Next() {
	if c == nil || c.IsAborted() {
		return
	}
	if c.index == -1 && len(c.handlers) == 1 {
		c.index = 0
		c.handlers[0](c)
		return
	}
	for c.index++; c.index < len(c.handlers); c.index++ {
		c.handlers[c.index](c)
		if c.IsAborted() {
			return
		}
	}
}

// Abort stops the remaining handlers in the current chain.
func (c *Context) Abort() {
	if c != nil {
		c.index = abortIndex
	}
}

// IsAborted reports whether the current handler chain has been stopped.
func (c *Context) IsAborted() bool {
	return c == nil || c.index >= abortIndex
}

// RequestContext returns the standard Context attached to the request.
func (c *Context) RequestContext() context.Context {
	if c == nil || c.Request == nil {
		return nil
	}
	return c.Request.Context()
}

// Hijack transfers the underlying connection to a WebSocket or other protocol
// adapter. The HTTP handler must finish its HTTP response before hijacking.
// Protocol framing and handshake validation remain the responsibility of the
// selected adapter.
func (c *Context) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	if c == nil || c.Writer == nil {
		return nil, nil, ErrNilContext
	}
	return http.NewResponseController(c.Writer).Hijack()
}

// Set stores a request-scoped value.
func (c *Context) Set(key string, value any) {
	if c == nil {
		return
	}
	if index, ok := specialContextValueIndex(key); ok {
		c.specialValues[index] = value
		c.specialValueSet |= 1 << index
		return
	}
	if c.values == nil {
		c.values = make(map[string]any)
	}
	c.values[key] = value
}

// Get reads a request-scoped value.
func (c *Context) Get(key string) (any, bool) {
	if c == nil {
		return nil, false
	}
	if index, ok := specialContextValueIndex(key); ok {
		if c.specialValueSet&(1<<index) == 0 {
			return nil, false
		}
		return c.specialValues[index], true
	}
	if c.values == nil {
		return nil, false
	}
	value, ok := c.values[key]
	return value, ok
}

func specialContextValueIndex(key string) (int, bool) {
	switch key {
	case "request_id":
		return 0, true
	case "trace_id":
		return 1, true
	case "client_service":
		return 2, true
	case "trace_depth":
		return 3, true
	default:
		return 0, false
	}
}

// Param returns the named path parameter captured by the matched route.
func (c *Context) Param(name string) string {
	if c == nil {
		return ""
	}
	for _, param := range c.params {
		if param.Key == name {
			return param.Value
		}
	}
	return ""
}

// Params returns a copy of the matched route parameters.
func (c *Context) Params() Params {
	if c == nil || len(c.params) == 0 {
		return nil
	}
	params := make(Params, len(c.params))
	copy(params, c.params)
	return params
}

func (c *Context) setParams(params Params) {
	if c == nil || len(params) == 0 {
		return
	}
	c.params = params
}

func (c *Context) setTemplates(templates *render.TemplateSet) {
	if c != nil {
		c.renderer = templates
		c.rendererLoaded = true
	}
}

func (c *Context) setRenderer(renderer render.Renderer) {
	if c != nil {
		c.renderer = renderer
		c.rendererLoaded = true
	}
}

func (c *Context) setBindingConfig(config binding.Config) {
	if c != nil {
		c.binding = config
		c.bindingLoaded = true
	}
}

func (c *Context) ensureRenderer() render.Renderer {
	if c == nil {
		return nil
	}
	if !c.rendererLoaded {
		if c.engine != nil {
			c.renderer = c.engine.templateSnapshot()
		}
		c.rendererLoaded = true
	}
	return c.renderer
}

func (c *Context) ensureBindingConfig() binding.Config {
	if c == nil {
		return binding.Config{}
	}
	if !c.bindingLoaded {
		if c.engine != nil {
			c.binding = c.engine.bindingConfig()
		}
		c.bindingLoaded = true
	}
	return c.binding
}

// Bind decodes the request according to its Content-Type and validates the
// destination using its struct tags.
func (c *Context) Bind(destination any) error {
	if c == nil || c.Request == nil {
		return ErrNilContext
	}
	var pathValues map[string]string
	if len(c.params) > 0 {
		pathValues = make(map[string]string, len(c.params))
		for _, param := range c.params {
			pathValues[param.Key] = param.Value
		}
	}
	return binding.Bind(c.Request, pathValues, destination, c.ensureBindingConfig())
}

// ShouldBind is an alias for Bind, following common HTTP framework usage.
func (c *Context) ShouldBind(destination any) error {
	return c.Bind(destination)
}

// ShouldBindJSON decodes and validates a JSON request body.
func (c *Context) ShouldBindJSON(destination any) error {
	if c == nil || c.Request == nil {
		return ErrNilContext
	}
	return binding.BindJSON(c.Request, destination, c.ensureBindingConfig())
}

// SetDB injects an ORM database for the current request. It also places the
// same object in Request.Context so lower-level helpers can retrieve it.
func (c *Context) SetDB(db *orm.DB) {
	if c == nil {
		return
	}
	c.db = db
	if c.Request != nil {
		c.ensureRequestScope().db = db
	}
}

// DB returns the explicitly injected ORM database.
func (c *Context) DB() (*orm.DB, bool) {
	if c == nil || c.db == nil {
		return nil, false
	}
	return c.db, true
}

// SetRouter injects an ORM read/write router for the current request.
func (c *Context) SetRouter(router *orm.Router) {
	if c == nil {
		return
	}
	c.router = router
	if c.Request != nil {
		c.ensureRequestScope().router = router
	}
}

// Router returns the explicitly injected ORM read/write router.
func (c *Context) Router() (*orm.Router, bool) {
	if c == nil || c.router == nil {
		return nil, false
	}
	return c.router, true
}

type dbContextKey struct{}
type routerContextKey struct{}

// SetRequestContextValue stores one of the framework metadata values in the
// request context. Middleware uses this method so multiple metadata and ORM
// values share one request wrapper and one Request.WithContext call.
func (c *Context) SetRequestContextValue(key string, value any) {
	if c == nil || c.Request == nil {
		return
	}
	c.ensureRequestScope().setValue(key, value)
}

type requestScopeContext struct {
	context.Context
	db            *orm.DB
	router        *orm.Router
	requestID     string
	traceID       string
	clientService string
	traceDepth    string
	hasRequestID  bool
	hasTraceID    bool
	hasService    bool
	hasDepth      bool
}

func (c *requestScopeContext) Value(key any) any {
	switch key {
	case dbContextKey{}:
		return c.db
	case routerContextKey{}:
		return c.router
	case "request_id":
		if c.hasRequestID {
			return c.requestID
		}
	case "trace_id":
		if c.hasTraceID {
			return c.traceID
		}
	case "client_service":
		if c.hasService {
			return c.clientService
		}
	case "trace_depth":
		if c.hasDepth {
			return c.traceDepth
		}
	}
	return c.Context.Value(key)
}

func (c *requestScopeContext) setValue(key string, value any) {
	switch key {
	case "request_id":
		c.requestID, c.hasRequestID = value.(string), true
	case "trace_id":
		c.traceID, c.hasTraceID = value.(string), true
	case "client_service":
		c.clientService, c.hasService = value.(string), true
	case "trace_depth":
		c.traceDepth, c.hasDepth = value.(string), true
	}
}

func (c *Context) ensureRequestScope() *requestScopeContext {
	if c.requestScope != nil {
		return c.requestScope
	}
	requestContext := c.Request.Context()
	c.requestScope = &requestScopeContext{Context: requestContext}
	c.Request = c.Request.WithContext(c.requestScope)
	return c.requestScope
}

// DBFromContext retrieves an ORM database previously installed by SetDB.
func DBFromContext(ctx context.Context) (*orm.DB, bool) {
	if ctx == nil {
		return nil, false
	}
	db, ok := ctx.Value(dbContextKey{}).(*orm.DB)
	return db, ok && db != nil
}

// RouterFromContext retrieves an ORM router previously installed by SetRouter.
func RouterFromContext(ctx context.Context) (*orm.Router, bool) {
	if ctx == nil {
		return nil, false
	}
	router, ok := ctx.Value(routerContextKey{}).(*orm.Router)
	return router, ok && router != nil
}

// Header returns the response headers.
func (c *Context) Header() http.Header {
	if c == nil || c.Writer == nil {
		return nil
	}
	return c.Writer.Header()
}

// Status writes the response status code if no status has been written yet.
func (c *Context) Status(code int) {
	if c == nil || c.Writer == nil {
		return
	}
	c.Writer.WriteHeader(code)
}

// Written reports whether the response status or body has been written.
func (c *Context) Written() bool {
	return c != nil && c.response != nil && c.response.wroteHeader
}

// StatusCode returns the status code observed by the response wrapper.
func (c *Context) StatusCode() int {
	if c == nil || c.response == nil {
		return 0
	}
	return c.response.status
}

// BytesWritten returns the number of response bytes sent to the client.
func (c *Context) BytesWritten() int {
	if c == nil || c.response == nil {
		return 0
	}
	return c.response.bytes
}

// Write writes response bytes and commits status 200 when needed.
func (c *Context) Write(body []byte) (int, error) {
	if c == nil || c.Writer == nil {
		return 0, ErrNilContext
	}
	return c.Writer.Write(body)
}

// JSON encodes a value and writes it with the supplied status code.
func (c *Context) JSON(status int, value any) error {
	if c == nil || c.Writer == nil {
		return ErrNilContext
	}
	if c.Written() {
		return ErrResponseCommitted
	}
	body, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return c.writeJSONBodyCommitted(status, body)
}

func (c *Context) writeJSONBody(status int, body []byte) error {
	if c == nil || c.Writer == nil {
		return ErrNilContext
	}
	if c.Written() {
		return ErrResponseCommitted
	}
	return c.writeJSONBodyCommitted(status, body)
}

func (c *Context) writeJSONBodyCommitted(status int, body []byte) error {
	if response, ok := c.Writer.(*responseWriter); ok && response == c.response {
		c.Header().Set("Content-Type", "application/json; charset=utf-8")
		response.WriteHeader(status)
		if status == http.StatusNoContent || status == http.StatusNotModified || (c.Request != nil && c.Request.Method == http.MethodHead) {
			return nil
		}
		_, err := response.Write(body)
		return err
	}
	c.Header().Set("Content-Type", "application/json; charset=utf-8")
	c.Status(status)
	if status == http.StatusNoContent || status == http.StatusNotModified || (c.Request != nil && c.Request.Method == http.MethodHead) {
		return nil
	}
	_, err := c.Write(body)
	return err
}

// String writes a plain text response.
func (c *Context) String(status int, value string) error {
	if c == nil || c.Writer == nil {
		return ErrNilContext
	}
	if c.Written() {
		return ErrResponseCommitted
	}
	c.Header().Set("Content-Type", "text/plain; charset=utf-8")
	c.Status(status)
	if status == http.StatusNoContent || status == http.StatusNotModified || (c.Request != nil && c.Request.Method == http.MethodHead) {
		return nil
	}
	if writer, ok := c.Writer.(io.StringWriter); ok {
		_, err := writer.WriteString(value)
		return err
	}
	_, err := c.Write([]byte(value))
	return err
}

// HTML executes a named html/template from the Engine's parsed template set.
// Rendering happens before the response is committed, so template errors do
// not produce a partial successful response.
func (c *Context) HTML(status int, name string, value any) error {
	if c == nil || c.Writer == nil {
		return ErrNilContext
	}
	if c.Written() {
		return ErrResponseCommitted
	}
	renderer := c.ensureRenderer()
	if renderer == nil {
		return ErrTemplatesNotConfigured
	}
	if templates, ok := renderer.(*render.TemplateSet); ok && (c.Request == nil || c.Request.Method != http.MethodHead) {
		return templates.Render(c.Writer, status, name, value)
	}
	body, err := renderer.Execute(name, value)
	if err != nil {
		return err
	}
	c.Header().Set("Content-Type", "text/html; charset=utf-8")
	c.Status(status)
	if status == http.StatusNoContent || status == http.StatusNotModified || (c.Request != nil && c.Request.Method == http.MethodHead) {
		return nil
	}
	_, err = c.Write(body)
	return err
}

// Redirect writes a standard HTTP redirect response. The standard library
// performs URL escaping and header-safe handling for the Location value.
func (c *Context) Redirect(status int, location string) error {
	if c == nil || c.Writer == nil {
		return ErrNilContext
	}
	if c.Written() {
		return ErrResponseCommitted
	}
	if status < http.StatusMultipleChoices || status >= http.StatusBadRequest {
		return errors.New("web: redirect status must be between 300 and 399")
	}
	if strings.ContainsAny(location, "\r\n") {
		return errors.New("web: redirect location contains control characters")
	}
	http.Redirect(c.Writer, c.Request, location, status)
	return nil
}

// NoContent commits a response without a body.
func (c *Context) NoContent(status int) error {
	if c == nil || c.Writer == nil {
		return ErrNilContext
	}
	if c.Written() {
		return ErrResponseCommitted
	}
	c.Status(status)
	return nil
}

// ErrorResponse is the default JSON error shape.
type ErrorResponse struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// Error writes an error using the default JSON error shape.
func (c *Context) Error(status int, code, message string) error {
	return c.JSON(status, ErrorResponse{Code: code, Message: message})
}

type responseWriter struct {
	http.ResponseWriter
	status             int
	wroteHeader        bool
	bytes              int
	stringWriter       io.StringWriter
	readerFrom         io.ReaderFrom
	flusher            http.Flusher
	hijacker           http.Hijacker
	pusher             http.Pusher
	capabilitiesLoaded bool
}

func (w *responseWriter) reset() {
	w.ResponseWriter = nil
	w.status = 0
	w.wroteHeader = false
	w.bytes = 0
	if w.capabilitiesLoaded {
		w.stringWriter = nil
		w.readerFrom = nil
		w.flusher = nil
		w.hijacker = nil
		w.pusher = nil
		w.capabilitiesLoaded = false
	}
}

func (w *responseWriter) loadCapabilities() {
	if w.capabilitiesLoaded {
		return
	}
	w.stringWriter, _ = w.ResponseWriter.(io.StringWriter)
	w.readerFrom, _ = w.ResponseWriter.(io.ReaderFrom)
	w.flusher, _ = w.ResponseWriter.(http.Flusher)
	w.hijacker, _ = w.ResponseWriter.(http.Hijacker)
	w.pusher, _ = w.ResponseWriter.(http.Pusher)
	w.capabilitiesLoaded = true
}

func (w *responseWriter) WriteHeader(status int) {
	if w.wroteHeader {
		return
	}
	w.status = status
	w.wroteHeader = true
	w.ResponseWriter.WriteHeader(status)
}

func (w *responseWriter) Write(body []byte) (int, error) {
	if !w.wroteHeader {
		w.WriteHeader(http.StatusOK)
	}
	n, err := w.ResponseWriter.Write(body)
	w.bytes += n
	return n, err
}

// WriteString preserves the optimized string-write path exposed by several
// standard-library response writers.
func (w *responseWriter) WriteString(body string) (int, error) {
	if !w.wroteHeader {
		w.WriteHeader(http.StatusOK)
	}
	if w.stringWriter == nil {
		w.loadCapabilities()
	}
	if w.stringWriter != nil {
		n, err := w.stringWriter.WriteString(body)
		w.bytes += n
		return n, err
	}
	return w.Write([]byte(body))
}

// ReadFrom preserves io.Copy's optimized path when the underlying writer
// provides one.
func (w *responseWriter) ReadFrom(reader io.Reader) (int64, error) {
	if !w.wroteHeader {
		w.WriteHeader(http.StatusOK)
	}
	if w.readerFrom == nil {
		w.loadCapabilities()
	}
	if w.readerFrom != nil {
		n, err := w.readerFrom.ReadFrom(reader)
		w.bytes += int(n)
		return n, err
	}
	n, err := io.Copy(w.ResponseWriter, reader)
	w.bytes += int(n)
	return n, err
}

// Flush forwards streaming responses to the underlying writer.
func (w *responseWriter) Flush() {
	if !w.wroteHeader {
		w.WriteHeader(http.StatusOK)
	}
	if w.flusher == nil {
		w.loadCapabilities()
	}
	if w.flusher != nil {
		w.flusher.Flush()
	}
}

// Hijack forwards connection upgrades to writers that support them.
func (w *responseWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	if w.hijacker == nil {
		w.loadCapabilities()
	}
	if w.hijacker == nil {
		return nil, nil, errors.New("web: hijacking is not supported")
	}
	return w.hijacker.Hijack()
}

// Push forwards HTTP/2 server push when the underlying writer supports it.
func (w *responseWriter) Push(target string, options *http.PushOptions) error {
	if w.pusher == nil {
		w.loadCapabilities()
	}
	if w.pusher == nil {
		return http.ErrNotSupported
	}
	return w.pusher.Push(target, options)
}

// Unwrap lets http.ResponseController access optional capabilities of the
// underlying response writer.
func (w *responseWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}
