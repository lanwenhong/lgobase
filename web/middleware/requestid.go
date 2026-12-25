// Package middleware contains reusable handlers for web.Engine.
package middleware

import (
	"context"

	"github.com/google/uuid"

	"github.com/lanwenhong/lgobase/web"
)

const RequestIDHeader = "X-Request-ID"

type requestIDKey struct{}

// RequestID injects a validated request ID into the request context, the web
// context values, and the response header. Invalid or oversized incoming IDs
// are discarded to prevent header and log injection.
func RequestID() web.HandlerFunc {
	return func(c *web.Context) {
		if c == nil || c.Request == nil {
			return
		}
		requestID := c.Request.Header.Get(RequestIDHeader)
		if !validRequestID(requestID) {
			requestID = uuid.NewString()
		}
		requestContext := context.WithValue(c.Request.Context(), requestIDKey{}, requestID)
		// The string key keeps compatibility with the existing logger and RPC
		// packages, which already read request_id from context values.
		requestContext = context.WithValue(requestContext, "request_id", requestID)
		c.Request = c.Request.WithContext(requestContext)
		c.Set("request_id", requestID)
		c.Header().Set(RequestIDHeader, requestID)
		c.Next()
	}
}

// GetRequestID returns the request ID installed by RequestID.
func GetRequestID(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	if requestID, ok := ctx.Value(requestIDKey{}).(string); ok {
		return requestID
	}
	if requestID, ok := ctx.Value("request_id").(string); ok && validRequestID(requestID) {
		return requestID
	}
	return ""
}

func validRequestID(requestID string) bool {
	if requestID == "" || len(requestID) > 128 {
		return false
	}
	for _, character := range requestID {
		if !(character >= 'a' && character <= 'z') &&
			!(character >= 'A' && character <= 'Z') &&
			!(character >= '0' && character <= '9') &&
			character != '-' && character != '_' && character != '.' {
			return false
		}
	}
	return true
}
