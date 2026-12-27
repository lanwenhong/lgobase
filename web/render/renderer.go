package render

// Renderer renders a named view into response bytes. Implementations should
// be initialized during application setup and safe for concurrent requests.
type Renderer interface {
	Execute(name string, data any) ([]byte, error)
}

// RendererFunc adapts a function to Renderer.
type RendererFunc func(name string, data any) ([]byte, error)

func (f RendererFunc) Execute(name string, data any) ([]byte, error) {
	return f(name, data)
}
