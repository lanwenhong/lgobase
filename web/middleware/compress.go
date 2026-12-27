package middleware

import (
	"compress/gzip"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"

	"github.com/lanwenhong/lgobase/web"
)

var gzipWriterPool = sync.Pool{
	New: func() any {
		return gzip.NewWriter(io.Discard)
	},
}

const gzipStringBufferLimit = 32 << 10

var gzipStringBufferPool = sync.Pool{
	New: func() any {
		return make([]byte, 0, 256)
	},
}

// Gzip enables gzip compression for eligible responses when the client
// advertises support. It keeps status and byte accounting in web.Context by
// writing through the original response writer.
func Gzip() web.HandlerFunc {
	return func(c *web.Context) {
		if c == nil || c.Request == nil || c.Writer == nil || c.Request.Method == http.MethodHead || c.Request.Header.Get("Upgrade") != "" || !acceptsGzip(c.Request.Header.Get("Accept-Encoding")) {
			if c != nil {
				c.Next()
			}
			return
		}
		original := c.Writer
		compressed := &gzipResponseWriter{ResponseWriter: original, request: c.Request}
		c.Writer = compressed
		defer func() {
			compressed.finish()
			c.Writer = original
		}()
		c.Next()
	}
}

type gzipResponseWriter struct {
	http.ResponseWriter
	request     *http.Request
	gzipWriter  *gzip.Writer
	status      int
	wroteHeader bool
	compress    bool
}

func (w *gzipResponseWriter) WriteHeader(status int) {
	if w.wroteHeader {
		return
	}
	w.wroteHeader = true
	w.status = status
	w.compress = w.shouldCompress(status)
	if w.compress {
		w.Header().Del("Content-Length")
		w.Header().Set("Content-Encoding", "gzip")
		addVary(w.Header(), "Accept-Encoding")
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w *gzipResponseWriter) Write(body []byte) (int, error) {
	if !w.wroteHeader {
		w.WriteHeader(http.StatusOK)
	}
	if !w.compress {
		return w.ResponseWriter.Write(body)
	}
	return w.ensureGzipWriter().Write(body)
}

// WriteString keeps Context.String on a string-aware path. gzip.Writer only
// accepts []byte, so a small bounded scratch buffer avoids a per-response
// conversion allocation while ensuring no caller-owned string is retained.
func (w *gzipResponseWriter) WriteString(body string) (int, error) {
	if !w.wroteHeader {
		w.WriteHeader(http.StatusOK)
	}
	if !w.compress {
		if writer, ok := w.ResponseWriter.(io.StringWriter); ok {
			return writer.WriteString(body)
		}
	}
	buffer := gzipStringBufferPool.Get().([]byte)
	if cap(buffer) < len(body) {
		buffer = make([]byte, len(body))
	} else {
		buffer = buffer[:len(body)]
	}
	copy(buffer, body)
	n, err := w.Write(buffer)
	if cap(buffer) <= gzipStringBufferLimit {
		gzipStringBufferPool.Put(buffer[:0])
	}
	return n, err
}

func (w *gzipResponseWriter) Flush() {
	if !w.wroteHeader {
		w.WriteHeader(http.StatusOK)
	}
	if w.compress {
		_ = w.ensureGzipWriter().Flush()
	}
	if flusher, ok := w.ResponseWriter.(http.Flusher); ok {
		flusher.Flush()
	}
}

func (w *gzipResponseWriter) finish() {
	if w.gzipWriter == nil {
		return
	}
	writer := w.gzipWriter
	_ = writer.Close()
	writer.Reset(io.Discard)
	gzipWriterPool.Put(writer)
	w.gzipWriter = nil
}

func (w *gzipResponseWriter) ensureGzipWriter() *gzip.Writer {
	if w.gzipWriter == nil {
		w.gzipWriter = gzipWriterPool.Get().(*gzip.Writer)
		w.gzipWriter.Reset(w.ResponseWriter)
	}
	return w.gzipWriter
}

func (w *gzipResponseWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

func (w *gzipResponseWriter) shouldCompress(status int) bool {
	if w.request == nil || status < 200 || status == http.StatusNoContent || status == http.StatusNotModified || w.Header().Get("Content-Encoding") != "" {
		return false
	}
	contentType := strings.TrimSpace(w.Header().Get("Content-Type"))
	if separator := strings.IndexByte(contentType, ';'); separator >= 0 {
		contentType = contentType[:separator]
	}
	contentType = strings.ToLower(contentType)
	switch contentType {
	case "", "text/html", "text/plain", "text/css", "application/json", "application/javascript", "application/xml", "text/xml", "image/svg+xml", "application/x-www-form-urlencoded":
		return true
	default:
		return strings.HasPrefix(contentType, "text/")
	}
}

func acceptsGzip(value string) bool {
	if value == "gzip" || value == "*" {
		return true
	}
	for start := 0; start < len(value); {
		end := strings.IndexByte(value[start:], ',')
		if end < 0 {
			end = len(value)
		} else {
			end += start
		}
		item := value[start:end]
		separator := strings.IndexByte(item, ';')
		coding := item
		parameters := ""
		if separator >= 0 {
			coding = item[:separator]
			parameters = item[separator+1:]
		}
		coding = strings.TrimSpace(coding)
		if !strings.EqualFold(coding, "gzip") && coding != "*" {
			if end == len(value) {
				break
			}
			start = end + 1
			continue
		}
		quality := 1.0
		for len(parameters) > 0 {
			parameterEnd := strings.IndexByte(parameters, ';')
			parameter := parameters
			if parameterEnd >= 0 {
				parameter = parameters[:parameterEnd]
			}
			parameter = strings.TrimSpace(parameter)
			if len(parameter) >= 2 && parameter[0] == 'q' && parameter[1] == '=' {
				parsed, err := strconv.ParseFloat(strings.TrimSpace(parameter[2:]), 64)
				if err != nil || parsed < 0 {
					quality = 0
				} else {
					quality = parsed
				}
			}
			if parameterEnd < 0 {
				break
			}
			parameters = parameters[parameterEnd+1:]
		}
		return quality > 0
	}
	return false
}
