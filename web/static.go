package web

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

var (
	ErrInvalidStaticRoot = errors.New("web: static root must be an existing directory")
	ErrStaticPath        = errors.New("web: invalid static file path")
)

// StaticOptions controls the response headers used by StaticWithOptions.
// Directory indexes are always disabled.
type StaticOptions struct {
	// CacheControl is sent for successful files. An empty value uses
	// "public, max-age=3600".
	CacheControl string
}

// Static mounts a directory below prefix. It registers GET and HEAD routes,
// rejects traversal outside root, and never renders a directory listing.
func (e *Engine) Static(prefix, root string) error {
	return e.StaticWithOptions(prefix, root, StaticOptions{})
}

// StaticWithOptions mounts a directory with explicit cache headers. Symlinks
// are followed only when their resolved target remains inside root.
func (e *Engine) StaticWithOptions(prefix, root string, options StaticOptions) error {
	if e == nil {
		return errors.New("web: nil engine")
	}
	return mountStatic(e, prefix, root, options, nil)
}

func mountStatic(e *Engine, prefix, root string, options StaticOptions, parentHandlers []HandlerFunc) error {
	if e == nil {
		return errors.New("web: nil engine")
	}
	normalized, err := normalizeGroupPrefix(prefix)
	if err != nil {
		return err
	}
	absolute, err := filepath.Abs(root)
	if err != nil {
		return ErrInvalidStaticRoot
	}
	info, err := os.Stat(absolute)
	if err != nil || !info.IsDir() {
		return ErrInvalidStaticRoot
	}
	resolvedRoot, err := filepath.EvalSymlinks(absolute)
	if err != nil {
		return ErrInvalidStaticRoot
	}
	if options.CacheControl == "" {
		options.CacheControl = "public, max-age=3600"
	}

	routePath := joinRoutePaths(normalized, "/*filepath")
	handler := e.staticHandler(resolvedRoot, options)
	chain := make([]HandlerFunc, 0, len(parentHandlers)+1)
	chain = append(chain, parentHandlers...)
	chain = append(chain, handler)
	return e.handleMethods([]string{http.MethodGet, http.MethodHead}, routePath, chain)
}

func (e *Engine) staticHandler(root string, options StaticOptions) HandlerFunc {
	return func(c *Context) {
		filePath, err := resolveStaticPath(root, c.Param("filepath"))
		if err != nil {
			e.writeError(c, http.StatusNotFound, "not_found", "file not found")
			return
		}
		file, err := os.Open(filePath)
		if err != nil {
			e.writeError(c, http.StatusNotFound, "not_found", "file not found")
			return
		}
		defer file.Close()
		info, err := file.Stat()
		if err != nil || info.IsDir() || !info.Mode().IsRegular() {
			e.writeError(c, http.StatusNotFound, "not_found", "file not found")
			return
		}
		c.Header().Set("Cache-Control", options.CacheControl)
		c.Header().Set("X-Content-Type-Options", "nosniff")
		http.ServeContent(c.Writer, c.Request, filepath.Base(filePath), info.ModTime(), file)
	}
}

func resolveStaticPath(root, relative string) (string, error) {
	if relative == "" || strings.ContainsRune(relative, '\x00') || strings.ContainsRune(relative, '\\') {
		return "", ErrStaticPath
	}
	parts := strings.Split(relative, "/")
	for _, part := range parts {
		if part == "" || part == "." || part == ".." {
			return "", ErrStaticPath
		}
	}
	target := filepath.Join(append([]string{root}, parts...)...)
	if !insideStaticRoot(root, target) {
		return "", ErrStaticPath
	}
	resolved, err := filepath.EvalSymlinks(target)
	if err != nil || !insideStaticRoot(root, resolved) {
		return "", ErrStaticPath
	}
	return resolved, nil
}

func insideStaticRoot(root, target string) bool {
	relative, err := filepath.Rel(root, target)
	if err != nil || filepath.IsAbs(relative) {
		return false
	}
	return relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator))
}
