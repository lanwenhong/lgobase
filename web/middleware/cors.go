package middleware

import (
	"errors"
	"net/http"
	"net/textproto"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/lanwenhong/lgobase/web"
)

var (
	ErrInvalidCORSOrigin = errors.New("middleware: invalid CORS origin")
	ErrInvalidCORSConfig = errors.New("middleware: invalid CORS configuration")
)

// CORSConfig defines an explicit cross-origin policy. Origins must be exact
// origins such as https://example.com. Use "*" only when credentials are not
// enabled.
type CORSConfig struct {
	AllowedOrigins   []string
	AllowedMethods   []string
	AllowedHeaders   []string
	ExposedHeaders   []string
	AllowCredentials bool
	MaxAge           time.Duration
}

// NewCORS validates a CORS policy and returns a middleware handler.
func NewCORS(config CORSConfig) (web.HandlerFunc, error) {
	policy, err := newCORSPolicy(config)
	if err != nil {
		return nil, err
	}
	return func(c *web.Context) {
		if c == nil || c.Request == nil {
			return
		}
		origin := c.Request.Header.Get("Origin")
		if origin == "" {
			c.Next()
			return
		}
		allowOrigin, ok := policy.allowedOrigin(origin)
		if !ok {
			if isPreflight(c.Request) {
				_ = c.Error(http.StatusForbidden, "cors_origin_denied", "origin is not allowed")
				c.Abort()
				return
			}
			c.Next()
			return
		}
		setCORSHeaders(c.Header(), allowOrigin, policy)
		if isPreflight(c.Request) {
			addVary(c.Header(), "Access-Control-Request-Method")
			addVary(c.Header(), "Access-Control-Request-Headers")
			if err := policy.validatePreflight(c.Request); err != nil {
				_ = c.Error(http.StatusForbidden, "cors_preflight_denied", err.Error())
				c.Abort()
				return
			}
			c.Header().Set("Access-Control-Allow-Methods", strings.Join(policy.methods, ", "))
			requestedHeaders := requestedHeaderNames(c.Request.Header.Get("Access-Control-Request-Headers"))
			if len(requestedHeaders) > 0 {
				if policy.allowAnyHeader {
					c.Header().Set("Access-Control-Allow-Headers", strings.Join(requestedHeaders, ", "))
				} else {
					c.Header().Set("Access-Control-Allow-Headers", strings.Join(policy.headers, ", "))
				}
			}
			if policy.maxAge > 0 {
				c.Header().Set("Access-Control-Max-Age", strconv.FormatInt(int64(policy.maxAge/time.Second), 10))
			}
			_ = c.NoContent(http.StatusNoContent)
			c.Abort()
			return
		}
		c.Next()
	}, nil
}

// CORS is the convenient setup form. Invalid policies panic during setup so
// a misconfigured cross-origin policy cannot silently reach production.
func CORS(config CORSConfig) web.HandlerFunc {
	handler, err := NewCORS(config)
	if err != nil {
		panic(err)
	}
	return handler
}

type corsPolicy struct {
	origins        map[string]struct{}
	allowAll       bool
	methods        []string
	methodSet      map[string]struct{}
	headers        []string
	headerSet      map[string]struct{}
	allowAnyHeader bool
	exposed        string
	credentials    bool
	maxAge         time.Duration
}

func newCORSPolicy(config CORSConfig) (corsPolicy, error) {
	if config.AllowCredentials && containsString(config.AllowedOrigins, "*") {
		return corsPolicy{}, ErrInvalidCORSConfig
	}
	if config.MaxAge < 0 {
		return corsPolicy{}, ErrInvalidCORSConfig
	}
	for _, method := range config.AllowedMethods {
		if method != "" && !validCORSToken(strings.TrimSpace(method)) {
			return corsPolicy{}, ErrInvalidCORSConfig
		}
	}
	for _, header := range append(append([]string(nil), config.AllowedHeaders...), config.ExposedHeaders...) {
		header = strings.TrimSpace(header)
		if header != "*" && header != "" && !validCORSToken(header) {
			return corsPolicy{}, ErrInvalidCORSConfig
		}
	}
	policy := corsPolicy{
		origins:     make(map[string]struct{}, len(config.AllowedOrigins)),
		methods:     normalizeMethods(config.AllowedMethods),
		methodSet:   make(map[string]struct{}),
		headers:     normalizeHeaderNames(config.AllowedHeaders),
		headerSet:   make(map[string]struct{}),
		credentials: config.AllowCredentials,
		maxAge:      config.MaxAge,
	}
	for _, origin := range config.AllowedOrigins {
		if origin == "*" {
			policy.allowAll = true
			continue
		}
		if err := validateCORSOrigin(origin); err != nil {
			return corsPolicy{}, err
		}
		policy.origins[origin] = struct{}{}
	}
	if len(policy.methods) == 0 {
		policy.methods = []string{http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete, http.MethodOptions}
	}
	for _, method := range policy.methods {
		policy.methodSet[method] = struct{}{}
	}
	for _, header := range policy.headers {
		if header == "*" {
			policy.allowAnyHeader = true
			continue
		}
		policy.headerSet[header] = struct{}{}
	}
	if len(config.ExposedHeaders) > 0 {
		policy.exposed = strings.Join(normalizeHeaderNames(config.ExposedHeaders), ", ")
	}
	return policy, nil
}

func validateCORSOrigin(origin string) error {
	if origin == "" || strings.ContainsAny(origin, "\r\n") {
		return ErrInvalidCORSOrigin
	}
	parsed, err := url.Parse(origin)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" || parsed.User != nil || parsed.Path != "" || parsed.RawQuery != "" || parsed.Fragment != "" {
		return ErrInvalidCORSOrigin
	}
	return nil
}

func (p corsPolicy) allowedOrigin(origin string) (string, bool) {
	if p.allowAll && !p.credentials {
		return "*", true
	}
	if _, ok := p.origins[origin]; ok {
		return origin, true
	}
	return "", false
}

func (p corsPolicy) validatePreflight(request *http.Request) error {
	method := strings.ToUpper(strings.TrimSpace(request.Header.Get("Access-Control-Request-Method")))
	if method == "" {
		return ErrInvalidCORSConfig
	}
	if _, ok := p.methodSet[method]; !ok {
		return ErrInvalidCORSConfig
	}
	for _, header := range requestedHeaderNames(request.Header.Get("Access-Control-Request-Headers")) {
		if strings.ContainsRune(header, '\x00') {
			return ErrInvalidCORSConfig
		}
		if !p.allowAnyHeader {
			if _, ok := p.headerSet[header]; !ok {
				return ErrInvalidCORSConfig
			}
		}
	}
	return nil
}

func setCORSHeaders(header http.Header, origin string, policy corsPolicy) {
	header.Set("Access-Control-Allow-Origin", origin)
	addVary(header, "Origin")
	if policy.credentials {
		header.Set("Access-Control-Allow-Credentials", "true")
	}
	if policy.exposed != "" {
		header.Set("Access-Control-Expose-Headers", policy.exposed)
	}
}

func isPreflight(request *http.Request) bool {
	return request.Method == http.MethodOptions && request.Header.Get("Access-Control-Request-Method") != ""
}

func requestedHeaderNames(value string) []string {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	parts := strings.Split(value, ",")
	result := make([]string, 0, len(parts))
	for _, part := range parts {
		canonical := textproto.CanonicalMIMEHeaderKey(strings.TrimSpace(part))
		if canonical == "" {
			return []string{"\x00"}
		}
		result = append(result, canonical)
	}
	return result
}

func normalizeMethods(methods []string) []string {
	result := make([]string, 0, len(methods))
	seen := make(map[string]struct{}, len(methods))
	for _, method := range methods {
		method = strings.ToUpper(strings.TrimSpace(method))
		if method == "" {
			continue
		}
		if _, ok := seen[method]; ok {
			continue
		}
		seen[method] = struct{}{}
		result = append(result, method)
	}
	return result
}

func normalizeHeaderNames(headers []string) []string {
	result := make([]string, 0, len(headers))
	seen := make(map[string]struct{}, len(headers))
	for _, header := range headers {
		canonical := textproto.CanonicalMIMEHeaderKey(strings.TrimSpace(header))
		if header == "*" {
			canonical = "*"
		}
		if canonical == "" {
			continue
		}
		if _, ok := seen[canonical]; ok {
			continue
		}
		seen[canonical] = struct{}{}
		result = append(result, canonical)
	}
	return result
}

func containsString(values []string, wanted string) bool {
	for _, value := range values {
		if value == wanted {
			return true
		}
	}
	return false
}

func validCORSToken(value string) bool {
	if value == "" {
		return false
	}
	for _, character := range value {
		if character <= 0x20 || character >= 0x7f || strings.ContainsRune("()<>@,;:\\[\\]{}\"/=?", character) {
			return false
		}
	}
	return true
}

func addVary(header http.Header, value string) {
	for _, existing := range header.Values("Vary") {
		for _, part := range strings.Split(existing, ",") {
			if strings.EqualFold(strings.TrimSpace(part), value) {
				return
			}
		}
	}
	header.Add("Vary", value)
}
