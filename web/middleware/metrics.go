package middleware

import (
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/lanwenhong/lgobase/logger"
	"github.com/lanwenhong/lgobase/web"
)

// MetricsCollector stores process-local HTTP counters. It does not attach
// request paths or user-controlled labels, which keeps cardinality bounded.
type MetricsCollector struct {
	requests  atomic.Uint64
	completed atomic.Uint64
	inFlight  atomic.Int64
	errors    atomic.Uint64
	duration  atomic.Int64

	statusMu sync.Mutex
	status   map[int]uint64
}

// MetricsSnapshot is a point-in-time copy of collector counters.
type MetricsSnapshot struct {
	Requests      uint64
	Completed     uint64
	InFlight      int64
	Errors        uint64
	TotalDuration time.Duration
	ByStatus      map[int]uint64
}

// NewMetrics creates an empty HTTP metrics collector.
func NewMetrics() *MetricsCollector {
	return &MetricsCollector{status: make(map[int]uint64)}
}

// Handler returns middleware that records one completed sample per request.
func (m *MetricsCollector) Handler() web.HandlerFunc {
	if m == nil {
		return func(c *web.Context) { c.Next() }
	}
	return func(c *web.Context) {
		started := time.Now()
		m.requests.Add(1)
		m.inFlight.Add(1)
		defer func() {
			m.inFlight.Add(-1)
			status := c.StatusCode()
			if status == 0 {
				status = http.StatusOK
			}
			if status >= http.StatusBadRequest {
				m.errors.Add(1)
			}
			m.completed.Add(1)
			m.duration.Add(time.Since(started).Nanoseconds())
			m.statusMu.Lock()
			m.status[status]++
			m.statusMu.Unlock()
		}()
		c.Next()
	}
}

// Snapshot returns counters without exposing mutable collector state.
func (m *MetricsCollector) Snapshot() MetricsSnapshot {
	if m == nil {
		return MetricsSnapshot{ByStatus: make(map[int]uint64)}
	}
	snapshot := MetricsSnapshot{
		Requests:      m.requests.Load(),
		Completed:     m.completed.Load(),
		InFlight:      m.inFlight.Load(),
		Errors:        m.errors.Load(),
		TotalDuration: time.Duration(m.duration.Load()),
		ByStatus:      make(map[int]uint64),
	}
	m.statusMu.Lock()
	for status, count := range m.status {
		snapshot.ByStatus[status] = count
	}
	m.statusMu.Unlock()
	return snapshot
}

// SlowRequests logs requests whose complete handler chain exceeds threshold.
// It excludes query strings, cookies, authorization, and request bodies.
func SlowRequests(threshold time.Duration) web.HandlerFunc {
	return func(c *web.Context) {
		started := time.Now()
		c.Next()
		if threshold <= 0 || time.Since(started) < threshold {
			return
		}
		status := c.StatusCode()
		if status == 0 {
			status = http.StatusOK
		}
		path := "-"
		method := "-"
		if c.Request != nil {
			method = c.Request.Method
			if c.Request.URL != nil {
				path = c.Request.URL.Path
			}
		}
		logger.Warn(c.RequestContext(), "slow http request",
			"method", method,
			"path", path,
			"status", status,
			"cost", time.Since(started).String(),
			"request_id", GetRequestID(c.RequestContext()),
		)
	}
}
