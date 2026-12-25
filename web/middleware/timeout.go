package middleware

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/lanwenhong/lgobase/web"
)

// Timeout adds a deadline to Request.Context and propagates it to all
// downstream handlers. Handlers should honor the context cancellation. If a
// handler returns after the deadline without committing a response, a generic
// 504 response is written.
func Timeout(duration time.Duration) web.HandlerFunc {
	return func(c *web.Context) {
		if c == nil || c.Request == nil || duration <= 0 {
			c.Next()
			return
		}
		requestContext, cancel := context.WithTimeout(c.Request.Context(), duration)
		defer cancel()
		c.Request = c.Request.WithContext(requestContext)
		c.Next()
		if errors.Is(requestContext.Err(), context.DeadlineExceeded) && !c.Written() {
			c.Abort()
			_ = c.Error(http.StatusGatewayTimeout, "request_timeout", "request timed out")
		}
	}
}
