package middleware

import (
	"fmt"
	"net/http"
	"runtime/debug"

	"github.com/lanwenhong/lgobase/logger"
	"github.com/lanwenhong/lgobase/web"
)

// Recovery converts handler panics into a generic 500 response. The panic
// value is represented only by its type in logs to avoid echoing sensitive
// values into application output.
func Recovery() web.HandlerFunc {
	return func(c *web.Context) {
		defer func() {
			if recovered := recover(); recovered != nil {
				requestContext := c.RequestContext()
				logger.Error(requestContext, "http panic recovered",
					"panic_type", fmt.Sprintf("%T", recovered),
					"stack", string(debug.Stack()),
				)
				c.Abort()
				if !c.Written() {
					_ = c.Error(http.StatusInternalServerError, "internal_error", "internal server error")
				}
			}
		}()
		c.Next()
	}
}
