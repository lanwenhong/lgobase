package middleware

import (
	"net/http"
	"time"

	"github.com/lanwenhong/lgobase/logger"
	"github.com/lanwenhong/lgobase/web"
)

// Logger records method, path, status, response size, request ID, and elapsed
// time. Query strings, cookies, authorization headers, and request bodies are
// intentionally excluded from the access log.
func Logger() web.HandlerFunc {
	return func(c *web.Context) {
		started := time.Now()
		c.Next()
		status := c.StatusCode()
		if status == 0 {
			status = http.StatusOK
		}
		requestContext := c.RequestContext()
		method, path := "-", "-"
		if c.Request != nil {
			method = c.Request.Method
			if c.Request.URL != nil {
				path = c.Request.URL.Path
			}
		}
		fields := []interface{}{
			"method", method,
			"path", path,
			"status", status,
			"bytes", c.BytesWritten(),
			"request_id", GetRequestID(requestContext),
			"cost", time.Since(started).String(),
		}
		switch {
		case status >= http.StatusInternalServerError:
			logger.Error(requestContext, "http request", fields...)
		case status >= http.StatusBadRequest:
			logger.Warn(requestContext, "http request", fields...)
		default:
			logger.Info(requestContext, "http request", fields...)
		}
	}
}
