package middleware

import (
	"errors"
	"math"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/lanwenhong/lgobase/web"
)

var ErrInvalidRateLimitConfig = errors.New("middleware: invalid rate limit configuration")

// RateLimitConfig controls a fixed-window request limiter. The default key is
// the direct peer IP. Forwarded headers are never consulted implicitly.
type RateLimitConfig struct {
	Limit   int
	Window  time.Duration
	MaxKeys int
	Key     func(*http.Request) string
}

type rateLimiter struct {
	mu      sync.Mutex
	limit   int
	window  time.Duration
	maxKeys int
	key     func(*http.Request) string
	records map[string]rateRecord
}

type rateRecord struct {
	start time.Time
	count int
}

// NewRateLimit validates a policy and returns a rate limiting middleware.
func NewRateLimit(config RateLimitConfig) (web.HandlerFunc, error) {
	limiter, err := newRateLimiter(config)
	if err != nil {
		return nil, err
	}
	return func(c *web.Context) {
		if c == nil || c.Request == nil {
			return
		}
		allowed, remaining, reset, capacity := limiter.allow(c.Request)
		c.Header().Set("X-RateLimit-Limit", strconv.Itoa(limiter.limit))
		c.Header().Set("X-RateLimit-Remaining", strconv.Itoa(remaining))
		c.Header().Set("X-RateLimit-Reset", strconv.FormatInt(reset.Unix(), 10))
		if !capacity {
			c.Header().Set("Retry-After", strconv.Itoa(secondsUntil(reset, time.Now())))
			_ = c.Error(http.StatusServiceUnavailable, "rate_limiter_capacity", "rate limiter capacity reached")
			c.Abort()
			return
		}
		if !allowed {
			c.Header().Set("Retry-After", strconv.Itoa(secondsUntil(reset, time.Now())))
			_ = c.Error(http.StatusTooManyRequests, "rate_limited", "rate limit exceeded")
			c.Abort()
			return
		}
		c.Next()
	}, nil
}

// RateLimit is the convenient setup form. Invalid policies panic during
// application setup instead of silently disabling protection.
func RateLimit(config RateLimitConfig) web.HandlerFunc {
	handler, err := NewRateLimit(config)
	if err != nil {
		panic(err)
	}
	return handler
}

func newRateLimiter(config RateLimitConfig) (*rateLimiter, error) {
	if config.Limit <= 0 || config.Window <= 0 {
		return nil, ErrInvalidRateLimitConfig
	}
	if config.MaxKeys <= 0 {
		config.MaxKeys = 10000
	}
	if config.Key == nil {
		config.Key = defaultRateLimitKey
	}
	return &rateLimiter{
		limit:   config.Limit,
		window:  config.Window,
		maxKeys: config.MaxKeys,
		key:     config.Key,
		records: make(map[string]rateRecord),
	}, nil
}

func (l *rateLimiter) allow(request *http.Request) (allowed bool, remaining int, reset time.Time, capacity bool) {
	now := time.Now()
	key := l.key(request)
	l.mu.Lock()
	defer l.mu.Unlock()
	record, ok := l.records[key]
	if !ok {
		if len(l.records) >= l.maxKeys {
			for existingKey, existing := range l.records {
				if now.Sub(existing.start) >= l.window {
					delete(l.records, existingKey)
				}
			}
			if len(l.records) >= l.maxKeys {
				reset = now.Add(l.window)
				return false, 0, reset, false
			}
		}
		record = rateRecord{start: now}
	}
	if now.Sub(record.start) >= l.window {
		record = rateRecord{start: now}
	}
	record.count++
	l.records[key] = record
	reset = record.start.Add(l.window)
	remaining = l.limit - record.count
	if remaining < 0 {
		remaining = 0
	}
	return record.count <= l.limit, remaining, reset, true
}

func defaultRateLimitKey(request *http.Request) string {
	if request == nil {
		return ""
	}
	remote := strings.TrimSpace(request.RemoteAddr)
	if host, _, err := net.SplitHostPort(remote); err == nil {
		return host
	}
	if net.ParseIP(remote) != nil {
		return remote
	}
	return remote
}

func secondsUntil(deadline, now time.Time) int {
	seconds := int(math.Ceil(deadline.Sub(now).Seconds()))
	if seconds < 1 {
		return 1
	}
	return seconds
}
