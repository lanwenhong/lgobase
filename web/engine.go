package web

import (
	"encoding/json"
	"net/http"
	"sync/atomic"
)

// Engine is the HTTP application handler. Route registration is added in the
// next development phase. The initial engine provides the request context,
// middleware chain, and safe default response behavior.
type Engine struct {
	handlers atomic.Value // stores []HandlerFunc
}

var _ http.Handler = (*Engine)(nil)

// New creates an HTTP engine with an empty handler chain.
func New() *Engine {
	e := &Engine{}
	e.handlers.Store([]HandlerFunc(nil))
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

// ServeHTTP implements http.Handler.
func (e *Engine) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	if e == nil {
		http.Error(writer, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
		return
	}
	if writer == nil || request == nil {
		return
	}
	handlers := e.handlerSnapshot()
	context := newContext(writer, request, handlers)
	context.Next()
	if context.Written() {
		return
	}
	_ = context.JSON(http.StatusNotFound, map[string]string{
		"code":    "not_found",
		"message": "route not found",
	})
}

// Handler returns the engine as a standard HTTP handler.
func (e *Engine) Handler() http.Handler {
	return e
}

// MarshalJSON makes accidental engine serialization explicit and avoids
// exposing internal handler state in diagnostics.
func (e *Engine) MarshalJSON() ([]byte, error) {
	return json.Marshal(map[string]string{"type": "web.Engine"})
}
