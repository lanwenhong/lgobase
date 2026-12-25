package web

import (
	"errors"
	"net/http"
	"sync"
	"sync/atomic"

	"github.com/lanwenhong/lgobase/web/router"
)

// Engine is the HTTP application handler with an immutable route-table
// snapshot for lock-free request matching.
type Engine struct {
	handlers atomic.Value // stores []HandlerFunc
	routes   atomic.Value // stores *router.Table
	routeMu  sync.Mutex
	started  atomic.Bool
}

var _ http.Handler = (*Engine)(nil)

// New creates an HTTP engine with an empty handler chain.
func New() *Engine {
	e := &Engine{}
	e.handlers.Store([]HandlerFunc(nil))
	e.routes.Store(router.New())
	return e
}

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
	if e.started.Load() {
		return ErrRoutesFrozen
	}
	e.routeMu.Lock()
	defer e.routeMu.Unlock()
	if e.started.Load() {
		return ErrRoutesFrozen
	}
	current := e.routeSnapshot()
	next, err := current.Add(method, path, append([]HandlerFunc(nil), handlers...))
	if err != nil {
		return err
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

func (e *Engine) routeSnapshot() *router.Table {
	if e == nil {
		return nil
	}
	value := e.routes.Load()
	if value == nil {
		return router.New()
	}
	return value.(*router.Table)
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
	value, params, allowed, matched := table.Match(request.Method, request.URL.Path)
	if !matched {
		handlers := e.handlerSnapshot()
		chain := make([]HandlerFunc, 0, len(handlers)+1)
		chain = append(chain, handlers...)
		if len(allowed) > 0 {
			writer.Header().Set("Allow", joinMethods(allowed))
			chain = append(chain, func(context *Context) {
				_ = context.Error(http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed")
			})
			context := newContext(writer, request, chain)
			context.Next()
			if !context.Written() {
				_ = context.Error(http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed")
			}
			return
		}
		chain = append(chain, func(context *Context) {
			_ = context.Error(http.StatusNotFound, "not_found", "route not found")
		})
		context := newContext(writer, request, chain)
		context.Next()
		if !context.Written() {
			_ = context.Error(http.StatusNotFound, "not_found", "route not found")
		}
		return
	}
	routeHandlers, ok := value.([]HandlerFunc)
	if !ok {
		writer.WriteHeader(http.StatusInternalServerError)
		return
	}
	handlers := e.handlerSnapshot()
	chain := make([]HandlerFunc, 0, len(handlers)+len(routeHandlers))
	chain = append(chain, handlers...)
	chain = append(chain, routeHandlers...)
	context := newContext(writer, request, chain)
	context.setParams(params)
	context.Next()
	if context.Written() {
		return
	}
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
