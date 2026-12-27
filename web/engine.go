package web

import (
	"errors"
	"net/http"
	"sync"
	"sync/atomic"

	"github.com/lanwenhong/lgobase/web/binding"
	"github.com/lanwenhong/lgobase/web/render"

	"github.com/lanwenhong/lgobase/web/router"
)

// Engine is the HTTP application handler with an immutable route-table
// snapshot for lock-free request matching.
type Engine struct {
	handlers       atomic.Value // stores []HandlerFunc
	routes         atomic.Pointer[router.Table]
	templates      atomic.Value // stores *rendererBox
	errors         atomic.Value // stores *errorHandlerBox
	binding        atomic.Value // stores *binding.Config
	handlerVersion atomic.Uint64
	hasGlobal      atomic.Bool
	contextPool    sync.Pool // stores *Context
	routeMu        sync.Mutex
	started        atomic.Bool
}

// ErrorHandler customizes the JSON error response generated for routing
// failures. It must not write untrusted values directly into headers.
type ErrorHandler func(*Context, int, string, string)

type errorHandlerBox struct {
	handler ErrorHandler
}

type rendererBox struct {
	renderer render.Renderer
}

type routeEntry struct {
	local    []HandlerFunc
	prepared atomic.Pointer[preparedRouteChain]
}

type preparedRouteChain struct {
	version  uint64
	handlers []HandlerFunc
}

var _ http.Handler = (*Engine)(nil)

// New creates an HTTP engine with an empty handler chain.
func New() *Engine {
	e := &Engine{}
	e.handlers.Store([]HandlerFunc(nil))
	e.routes.Store(router.New())
	e.errors.Store(&errorHandlerBox{handler: defaultErrorHandler})
	config := binding.DefaultConfig()
	e.binding.Store(&config)
	e.handlerVersion.Store(1)
	e.contextPool.New = func() any { return new(Context) }
	return e
}

func defaultErrorHandler(c *Context, status int, code, message string) {
	switch {
	case status == http.StatusNotFound && code == "not_found" && message == "route not found":
		_ = c.writeJSONBody(status, defaultNotFoundBody)
		return
	case status == http.StatusMethodNotAllowed && code == "method_not_allowed" && message == "method not allowed":
		_ = c.writeJSONBody(status, defaultMethodNotAllowedBody)
		return
	}
	_ = c.Error(status, code, message)
}

func notFoundRouteHandler(c *Context) {
	if c != nil && c.engine != nil {
		c.engine.writeError(c, http.StatusNotFound, "not_found", "route not found")
	}
}

func methodNotAllowedRouteHandler(c *Context) {
	if c != nil && c.engine != nil {
		c.engine.writeError(c, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed")
	}
}

var (
	defaultNotFoundBody         = []byte(`{"code":"not_found","message":"route not found"}`)
	defaultMethodNotAllowedBody = []byte(`{"code":"method_not_allowed","message":"method not allowed"}`)
)

// Use appends handlers to the application-wide chain. A nil handler is a
// programming error and causes a panic during application setup.
func (e *Engine) Use(handlers ...HandlerFunc) {
	if e == nil {
		panic("web: nil engine")
	}
	current := e.handlerSnapshot()
	next := make([]HandlerFunc, 0, len(current)+len(handlers))
	next = append(next, current...)
	for _, handler := range handlers {
		if handler == nil {
			panic("web: nil handler")
		}
		next = append(next, handler)
	}
	e.handlers.Store(next)
	e.handlerVersion.Add(1)
	if len(next) > 0 {
		e.hasGlobal.Store(true)
	}
}

func (e *Engine) handlerSnapshot() []HandlerFunc {
	if e == nil {
		return nil
	}
	value := e.handlers.Load()
	if value == nil {
		return nil
	}
	return value.([]HandlerFunc)
}

// Handle registers a route for one HTTP method. Registration is intended to
// happen during application setup and is rejected after the first request.
func (e *Engine) Handle(method, path string, handlers ...HandlerFunc) error {
	if e == nil {
		return errors.New("web: nil engine")
	}
	if len(handlers) == 0 {
		return ErrNoHandler
	}
	for _, handler := range handlers {
		if handler == nil {
			return ErrNoHandler
		}
	}
	return e.handleMethods([]string{method}, path, handlers)
}

// handleMethods registers the same handler chain for several methods in one
// immutable snapshot update. This keeps convenience registrations such as
// static GET and HEAD routes atomic when one of the methods conflicts.
func (e *Engine) handleMethods(methods []string, path string, handlers []HandlerFunc) error {
	if e == nil {
		return errors.New("web: nil engine")
	}
	if len(methods) == 0 || len(handlers) == 0 {
		return ErrNoHandler
	}
	if e.started.Load() {
		return ErrRoutesFrozen
	}
	e.routeMu.Lock()
	defer e.routeMu.Unlock()
	if e.started.Load() {
		return ErrRoutesFrozen
	}
	current := e.routeSnapshot()
	next := current
	entry := &routeEntry{local: append([]HandlerFunc(nil), handlers...)}
	for _, method := range methods {
		var err error
		next, err = next.Add(method, path, entry)
		if err != nil {
			return err
		}
	}
	e.routes.Store(next)
	return nil
}

// GET registers a GET route.
func (e *Engine) GET(path string, handlers ...HandlerFunc) error {
	return e.Handle(http.MethodGet, path, handlers...)
}

// POST registers a POST route.
func (e *Engine) POST(path string, handlers ...HandlerFunc) error {
	return e.Handle(http.MethodPost, path, handlers...)
}

// PUT registers a PUT route.
func (e *Engine) PUT(path string, handlers ...HandlerFunc) error {
	return e.Handle(http.MethodPut, path, handlers...)
}

// PATCH registers a PATCH route.
func (e *Engine) PATCH(path string, handlers ...HandlerFunc) error {
	return e.Handle(http.MethodPatch, path, handlers...)
}

// DELETE registers a DELETE route.
func (e *Engine) DELETE(path string, handlers ...HandlerFunc) error {
	return e.Handle(http.MethodDelete, path, handlers...)
}

// HEAD registers a HEAD route.
func (e *Engine) HEAD(path string, handlers ...HandlerFunc) error {
	return e.Handle(http.MethodHead, path, handlers...)
}

// OPTIONS registers an OPTIONS route.
func (e *Engine) OPTIONS(path string, handlers ...HandlerFunc) error {
	return e.Handle(http.MethodOptions, path, handlers...)
}

// LoadTemplates parses and installs an application template set. Templates
// are parsed during setup and reused concurrently by request handlers.
func (e *Engine) LoadTemplates(pattern string) error {
	if e == nil {
		return errors.New("web: nil engine")
	}
	templates, err := render.ParseGlob(pattern)
	if err != nil {
		return err
	}
	return e.SetTemplates(templates)
}

// SetTemplates installs an already parsed template set.
func (e *Engine) SetTemplates(templates *render.TemplateSet) error {
	if e == nil {
		return errors.New("web: nil engine")
	}
	if templates == nil {
		return ErrTemplatesNotConfigured
	}
	e.templates.Store(&rendererBox{renderer: templates})
	return nil
}

// SetRenderer installs a custom renderer that returns fully rendered response
// bytes. The renderer must be safe for concurrent request execution.
func (e *Engine) SetRenderer(renderer render.Renderer) error {
	if e == nil {
		return errors.New("web: nil engine")
	}
	if renderer == nil {
		return ErrTemplatesNotConfigured
	}
	e.templates.Store(&rendererBox{renderer: renderer})
	return nil
}

// SetErrorHandler configures the handler used for framework-generated 404 and
// 405 responses. Passing nil restores the default JSON error response.
func (e *Engine) SetErrorHandler(handler ErrorHandler) error {
	if e == nil {
		return errors.New("web: nil engine")
	}
	if handler == nil {
		handler = defaultErrorHandler
	}
	e.errors.Store(&errorHandlerBox{handler: handler})
	return nil
}

// SetBindingConfig changes request binding limits and decoding behavior for
// future requests. A zero Config uses secure defaults.
func (e *Engine) SetBindingConfig(config binding.Config) error {
	if e == nil {
		return errors.New("web: nil engine")
	}
	e.binding.Store(&config)
	return nil
}

func (e *Engine) templateSnapshot() render.Renderer {
	if e == nil {
		return nil
	}
	value := e.templates.Load()
	if value == nil {
		return nil
	}
	return value.(*rendererBox).renderer
}

func (e *Engine) errorHandler() ErrorHandler {
	if e == nil {
		return defaultErrorHandler
	}
	value := e.errors.Load()
	if value == nil {
		return defaultErrorHandler
	}
	return value.(*errorHandlerBox).handler
}

func (e *Engine) writeError(c *Context, status int, code, message string) {
	e.errorHandler()(c, status, code, message)
}

func (e *Engine) bindingConfig() binding.Config {
	if e == nil {
		return binding.DefaultConfig()
	}
	value := e.binding.Load()
	if value == nil {
		return binding.DefaultConfig()
	}
	return *value.(*binding.Config)
}

func (e *Engine) routeSnapshot() *router.Table {
	if e == nil {
		return nil
	}
	value := e.routes.Load()
	if value == nil {
		return router.New()
	}
	return value
}

// Routes returns a copy of all routes registered before request serving began.
func (e *Engine) Routes() []router.Route {
	if e == nil {
		return nil
	}
	return e.routeSnapshot().Routes()
}

// ServeHTTP implements http.Handler.
func (e *Engine) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	if e == nil {
		http.Error(writer, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
		return
	}
	if writer == nil || request == nil {
		return
	}
	e.started.Store(true)
	table := e.routeSnapshot()
	if table.HasStaticRoutes() {
		if value, matched := table.MatchStatic(request.Method, request.URL.Path); matched {
			entry, ok := value.(*routeEntry)
			if !ok || entry == nil {
				writer.WriteHeader(http.StatusInternalServerError)
				return
			}
			context := newContext(&e.contextPool, writer, request, e.preparedChain(entry), e)
			context.Next()
			context.release(&e.contextPool)
			return
		}
	}
	context := newContext(&e.contextPool, writer, request, nil, e)
	paramsStorage := context.paramsStorage[:0]
	var value any
	var params router.Params
	var allowed []string
	var matched bool
	if !table.HasStaticRoutes() {
		value, params, matched = table.MatchFast(request.Method, request.URL.Path, paramsStorage)
	}
	if !matched {
		value, params, allowed, matched = table.MatchWithParams(request.Method, request.URL.Path, paramsStorage)
	}
	if cap(params) > cap(paramsStorage) {
		paramsStorage = params
	}
	context.paramsStorage = paramsStorage[:0]
	if !matched {
		handlers := e.handlerSnapshot()
		chain := make([]HandlerFunc, 0, len(handlers)+1)
		chain = append(chain, handlers...)
		if len(allowed) > 0 {
			writer.Header().Set("Allow", joinMethods(allowed))
			chain = append(chain, methodNotAllowedRouteHandler)
			context.handlers = chain
			context.Next()
			if !context.Written() {
				e.writeError(context, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed")
			}
			context.release(&e.contextPool)
			return
		}
		chain = append(chain, notFoundRouteHandler)
		context.handlers = chain
		context.Next()
		if !context.Written() {
			e.writeError(context, http.StatusNotFound, "not_found", "route not found")
		}
		context.release(&e.contextPool)
		return
	}
	entry, ok := value.(*routeEntry)
	if !ok || entry == nil {
		writer.WriteHeader(http.StatusInternalServerError)
		context.release(&e.contextPool)
		return
	}
	chain := e.preparedChain(entry)
	context.handlers = chain
	context.params = params
	context.Next()
	context.release(&e.contextPool)
}

func (e *Engine) preparedChain(entry *routeEntry) []HandlerFunc {
	if !e.hasGlobal.Load() {
		return entry.local
	}
	version := e.handlerVersion.Load()
	if cached := entry.prepared.Load(); cached != nil {
		if cached.version == version {
			return cached.handlers
		}
	}
	global := e.handlerSnapshot()
	handlers := make([]HandlerFunc, 0, len(global)+len(entry.local))
	handlers = append(handlers, global...)
	handlers = append(handlers, entry.local...)
	entry.prepared.Store(&preparedRouteChain{version: version, handlers: handlers})
	return handlers
}

// Handler returns the engine as a standard HTTP handler.
func (e *Engine) Handler() http.Handler {
	return e
}

func joinMethods(methods []string) string {
	if len(methods) == 0 {
		return ""
	}
	result := methods[0]
	for _, method := range methods[1:] {
		result += ", " + method
	}
	return result
}
