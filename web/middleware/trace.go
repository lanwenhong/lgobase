package middleware

import (
	"context"
	"strings"

	"github.com/google/uuid"
	"github.com/lanwenhong/lgobase/web"
)

const (
	TraceIDHeader       = "X-Trace-ID"
	ClientServiceHeader = "X-Client-Service"
	TraceDepthHeader    = "X-Trace-Depth"
)

type traceIDKey struct{}

// TraceContext propagates trace_id, client_service, and trace_depth values in
// a format understood by the existing logger. Invalid incoming values are
// replaced or ignored instead of being copied into logs and response headers.
func TraceContext() web.HandlerFunc {
	return func(c *web.Context) {
		if c == nil || c.Request == nil {
			return
		}
		traceID := c.Request.Header.Get(TraceIDHeader)
		if !validTraceValue(traceID) {
			traceID = uuid.NewString()
		}
		c.SetRequestContextValue("trace_id", traceID)
		c.Set("trace_id", traceID)
		c.Header().Set(TraceIDHeader, traceID)
		if clientService := c.Request.Header.Get(ClientServiceHeader); validTraceValue(clientService) {
			c.SetRequestContextValue("client_service", clientService)
			c.Set("client_service", clientService)
		}
		if traceDepth := c.Request.Header.Get(TraceDepthHeader); validTraceDepth(traceDepth) {
			c.SetRequestContextValue("trace_depth", traceDepth)
			c.Set("trace_depth", traceDepth)
		}
		c.Next()
	}
}

// GetTraceID retrieves the trace ID installed by TraceContext.
func GetTraceID(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	if traceID, ok := ctx.Value(traceIDKey{}).(string); ok {
		return traceID
	}
	if traceID, ok := ctx.Value("trace_id").(string); ok && validTraceValue(traceID) {
		return traceID
	}
	return ""
}

func validTraceValue(value string) bool {
	if value == "" || len(value) > 128 {
		return false
	}
	for _, character := range value {
		if !(character >= 'a' && character <= 'z') && !(character >= 'A' && character <= 'Z') && !(character >= '0' && character <= '9') && !strings.ContainsRune("-_.:", character) {
			return false
		}
	}
	return true
}

func validTraceDepth(value string) bool {
	if value == "" {
		return false
	}
	index := 0
	negative := false
	switch value[0] {
	case '+':
		index++
	case '-':
		negative = true
		index++
	}
	if index == len(value) {
		return false
	}
	depth := 0
	for ; index < len(value); index++ {
		character := value[index]
		if character < '0' || character > '9' {
			return false
		}
		depth = depth*10 + int(character-'0')
		if depth > 64 {
			return false
		}
	}
	return !negative || depth == 0
}
