package middleware

import "context"

// requestMetadataContext keeps the request metadata exposed through both the
// typed and legacy string context keys. RequestID and TraceContext populate the
// same wrapper in sequence, so a request needs only one context wrapper.
type requestMetadataContext struct {
	context.Context
	requestID     string
	traceID       string
	clientService string
	traceDepth    string
	hasRequestID  bool
	hasTraceID    bool
	hasService    bool
	hasDepth      bool
}

func (c *requestMetadataContext) Value(key any) any {
	switch key {
	case requestIDKey{}:
		if c.hasRequestID {
			return c.requestID
		}
	case traceIDKey{}:
		if c.hasTraceID {
			return c.traceID
		}
	case "request_id":
		if c.hasRequestID {
			return c.requestID
		}
	case "trace_id":
		if c.hasTraceID {
			return c.traceID
		}
	case "client_service":
		if c.hasService {
			return c.clientService
		}
	case "trace_depth":
		if c.hasDepth {
			return c.traceDepth
		}
	}
	return c.Context.Value(key)
}

func requestMetadata(requestContext context.Context) (*requestMetadataContext, context.Context, bool) {
	if metadata, ok := requestContext.(*requestMetadataContext); ok {
		return metadata, requestContext, false
	}
	metadata := &requestMetadataContext{Context: requestContext}
	return metadata, metadata, true
}
