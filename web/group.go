package web

import "strings"

// RouterGroup registers routes under a shared path prefix and middleware
// chain. A group is configuration state only and is safe to use before the
// engine starts serving requests.
type RouterGroup struct {
	engine   *Engine
	prefix   string
	handlers []HandlerFunc
}

// Group creates a route group with a normalized path prefix and optional
// middleware. Groups may be nested.
func (e *Engine) Group(prefix string, handlers ...HandlerFunc) (*RouterGroup, error) {
	if e == nil {
		return nil, ErrInvalidPath
	}
	if e.started.Load() {
		return nil, ErrRoutesFrozen
	}
	normalized, err := normalizeGroupPrefix(prefix)
	if err != nil {
		return nil, err
	}
	if err := validateHandlers(handlers); err != nil {
		return nil, err
	}
	return &RouterGroup{engine: e, prefix: normalized, handlers: append([]HandlerFunc(nil), handlers...)}, nil
}

// Group creates a nested group. Parent middleware runs before child
// middleware and route handlers.
func (g *RouterGroup) Group(prefix string, handlers ...HandlerFunc) (*RouterGroup, error) {
	if g == nil || g.engine == nil {
		return nil, ErrInvalidPath
	}
	if g.engine.started.Load() {
		return nil, ErrRoutesFrozen
	}
	normalized, err := normalizeGroupPrefix(prefix)
	if err != nil {
		return nil, err
	}
	if err := validateHandlers(handlers); err != nil {
		return nil, err
	}
	combined := make([]HandlerFunc, 0, len(g.handlers)+len(handlers))
	combined = append(combined, g.handlers...)
	combined = append(combined, handlers...)
	return &RouterGroup{
		engine:   g.engine,
		prefix:   joinRoutePaths(g.prefix, normalized),
		handlers: combined,
	}, nil
}

// Handle registers a route relative to the group prefix.
func (g *RouterGroup) Handle(method, path string, handlers ...HandlerFunc) error {
	if g == nil || g.engine == nil {
		return ErrInvalidPath
	}
	combined := make([]HandlerFunc, 0, len(g.handlers)+len(handlers))
	combined = append(combined, g.handlers...)
	combined = append(combined, handlers...)
	return g.engine.Handle(method, joinRoutePaths(g.prefix, path), combined...)
}

func (g *RouterGroup) GET(path string, handlers ...HandlerFunc) error {
	return g.Handle("GET", path, handlers...)
}

func (g *RouterGroup) POST(path string, handlers ...HandlerFunc) error {
	return g.Handle("POST", path, handlers...)
}

func (g *RouterGroup) PUT(path string, handlers ...HandlerFunc) error {
	return g.Handle("PUT", path, handlers...)
}

func (g *RouterGroup) PATCH(path string, handlers ...HandlerFunc) error {
	return g.Handle("PATCH", path, handlers...)
}

func (g *RouterGroup) DELETE(path string, handlers ...HandlerFunc) error {
	return g.Handle("DELETE", path, handlers...)
}

func (g *RouterGroup) HEAD(path string, handlers ...HandlerFunc) error {
	return g.Handle("HEAD", path, handlers...)
}

func (g *RouterGroup) OPTIONS(path string, handlers ...HandlerFunc) error {
	return g.Handle("OPTIONS", path, handlers...)
}

// Static mounts a directory below the group's prefix and applies the group
// middleware before serving each file.
func (g *RouterGroup) Static(prefix, root string) error {
	return g.StaticWithOptions(prefix, root, StaticOptions{})
}

// StaticWithOptions is the group-scoped form of Engine.StaticWithOptions.
func (g *RouterGroup) StaticWithOptions(prefix, root string, options StaticOptions) error {
	if g == nil || g.engine == nil {
		return ErrInvalidPath
	}
	normalized, err := normalizeGroupPrefix(prefix)
	if err != nil {
		return err
	}
	return mountStatic(g.engine, joinRoutePaths(g.prefix, normalized), root, options, g.handlers)
}

func validateHandlers(handlers []HandlerFunc) error {
	for _, handler := range handlers {
		if handler == nil {
			return ErrNoHandler
		}
	}
	return nil
}

func normalizeGroupPrefix(prefix string) (string, error) {
	if prefix == "" {
		return "/", nil
	}
	if !strings.HasPrefix(prefix, "/") || strings.ContainsAny(prefix, "?#") || strings.Contains(prefix, "//") {
		return "", ErrInvalidPath
	}
	if strings.Contains(prefix, "*") {
		return "", ErrInvalidPath
	}
	if len(prefix) > 1 {
		prefix = strings.TrimRight(prefix, "/")
	}
	return prefix, nil
}

func joinRoutePaths(prefix, path string) string {
	if prefix == "" || prefix == "/" {
		if path == "" {
			return "/"
		}
		return path
	}
	if path == "" || path == "/" {
		return prefix
	}
	return strings.TrimRight(prefix, "/") + "/" + strings.TrimLeft(path, "/")
}
