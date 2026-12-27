package middleware

import (
	"bytes"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/lanwenhong/lgobase/web"
)

var (
	ErrInvalidCSRFConfig = errors.New("middleware: invalid CSRF configuration")
	ErrCSRFDenied        = errors.New("middleware: CSRF token validation failed")
)

// CSRFConfig configures the signed double-submit CSRF token.
// Secret must contain at least 32 bytes and should be shared by all instances
// behind the same load balancer.
type CSRFConfig struct {
	Secret     []byte
	CookieName string
	HeaderName string
	FormField  string
	Secure     bool
	SameSite   http.SameSite
	MaxAge     time.Duration
}

type csrfPolicy struct {
	secret     []byte
	cookieName string
	headerName string
	formField  string
	secure     bool
	sameSite   http.SameSite
	maxAge     time.Duration
}

// NewCSRF validates a policy and returns a CSRF middleware handler.
func NewCSRF(config CSRFConfig) (web.HandlerFunc, error) {
	policy, err := newCSRFPolicy(config)
	if err != nil {
		return nil, err
	}
	return func(c *web.Context) {
		if c == nil || c.Request == nil {
			return
		}
		cookieToken := ""
		if cookie, err := c.Request.Cookie(policy.cookieName); err == nil {
			cookieToken = cookie.Value
		}
		if !verifyCSRFToken(policy.secret, cookieToken) {
			cookieToken, err = newCSRFToken(policy.secret)
			if err != nil {
				_ = c.Error(http.StatusInternalServerError, "csrf_unavailable", "CSRF protection unavailable")
				c.Abort()
				return
			}
			setCSRFCookie(c, policy, cookieToken)
		}
		if csrfSafeMethod(c.Request.Method) {
			c.Next()
			return
		}
		candidate := c.Request.Header.Get(policy.headerName)
		if candidate == "" && policy.formField != "" {
			candidate = csrfFormToken(c.Request, policy.formField)
		}
		if !verifyCSRFToken(policy.secret, candidate) || subtle.ConstantTimeCompare([]byte(candidate), []byte(cookieToken)) != 1 {
			_ = c.Error(http.StatusForbidden, "csrf_denied", "CSRF token is invalid")
			c.Abort()
			return
		}
		c.Next()
	}, nil
}

// CSRF is the convenient setup form. Invalid policies panic during setup.
func CSRF(config CSRFConfig) web.HandlerFunc {
	handler, err := NewCSRF(config)
	if err != nil {
		panic(err)
	}
	return handler
}

func newCSRFPolicy(config CSRFConfig) (csrfPolicy, error) {
	if len(config.Secret) < 32 || config.MaxAge < 0 {
		return csrfPolicy{}, ErrInvalidCSRFConfig
	}
	if config.CookieName == "" {
		config.CookieName = "_csrf"
	}
	if config.HeaderName == "" {
		config.HeaderName = "X-CSRF-Token"
	}
	if config.FormField == "" {
		config.FormField = "csrf_token"
	}
	if !validCSRFName(config.CookieName) || !validCSRFName(config.HeaderName) || !validCSRFName(config.FormField) {
		return csrfPolicy{}, ErrInvalidCSRFConfig
	}
	if config.SameSite == http.SameSiteDefaultMode {
		config.SameSite = http.SameSiteLaxMode
	}
	if config.SameSite == http.SameSiteNoneMode && !config.Secure {
		return csrfPolicy{}, ErrInvalidCSRFConfig
	}
	return csrfPolicy{
		secret:     append([]byte(nil), config.Secret...),
		cookieName: config.CookieName,
		headerName: config.HeaderName,
		formField:  config.FormField,
		secure:     config.Secure,
		sameSite:   config.SameSite,
		maxAge:     config.MaxAge,
	}, nil
}

func newCSRFToken(secret []byte) (string, error) {
	nonce := make([]byte, 32)
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", err
	}
	nonceText := base64.RawURLEncoding.EncodeToString(nonce)
	mac := hmac.New(sha256.New, secret)
	_, _ = mac.Write([]byte(nonceText))
	return nonceText + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil)), nil
}

func verifyCSRFToken(secret []byte, token string) bool {
	parts := strings.Split(token, ".")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" || len(token) > 256 {
		return false
	}
	if _, err := base64.RawURLEncoding.DecodeString(parts[0]); err != nil {
		return false
	}
	signature, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil || len(signature) != sha256.Size {
		return false
	}
	mac := hmac.New(sha256.New, secret)
	_, _ = mac.Write([]byte(parts[0]))
	expected := mac.Sum(nil)
	return subtle.ConstantTimeCompare(signature, expected) == 1
}

func setCSRFCookie(c *web.Context, policy csrfPolicy, token string) {
	cookie := &http.Cookie{
		Name:     policy.cookieName,
		Value:    token,
		Path:     "/",
		Secure:   policy.secure,
		HttpOnly: false,
		SameSite: policy.sameSite,
	}
	if policy.maxAge > 0 {
		cookie.MaxAge = int(policy.maxAge / time.Second)
		if cookie.MaxAge == 0 {
			cookie.MaxAge = 1
		}
	}
	http.SetCookie(c.Writer, cookie)
}

func csrfSafeMethod(method string) bool {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodOptions, http.MethodTrace:
		return true
	default:
		return false
	}
}

func csrfFormToken(request *http.Request, field string) string {
	contentType, _, err := mime.ParseMediaType(request.Header.Get("Content-Type"))
	if err != nil || contentType != "application/x-www-form-urlencoded" || request.Body == nil {
		return ""
	}
	const maxFormBytes = 1 << 20
	body, err := io.ReadAll(io.LimitReader(request.Body, maxFormBytes+1))
	request.Body = io.NopCloser(bytes.NewReader(body))
	if err != nil || len(body) > maxFormBytes {
		return ""
	}
	values, err := url.ParseQuery(string(body))
	if err != nil {
		return ""
	}
	return values.Get(field)
}

func validCSRFName(value string) bool {
	if value == "" || len(value) > 128 {
		return false
	}
	for _, character := range value {
		if character <= 0x20 || character >= 0x7f || strings.ContainsRune("()<>@,;:\\[\\]{}\"/=?", character) {
			return false
		}
	}
	return true
}
