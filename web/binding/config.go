// Package binding converts HTTP request values into typed Go values and
// validates the result. It never builds SQL or interpolates user input.
package binding

import (
	"errors"
	"time"
)

var (
	ErrInvalidDestination = errors.New("binding: destination must be a non-nil pointer")
	ErrBodyTooLarge       = errors.New("binding: request body is too large")
	ErrEmptyBody          = errors.New("binding: request body is empty")
	ErrUnknownField       = errors.New("binding: unknown JSON field")
	ErrInvalidJSON        = errors.New("binding: invalid JSON")
	ErrInvalidValue       = errors.New("binding: invalid field value")
)

// Config controls request binding limits and JSON behavior.
type Config struct {
	// MaxBodyBytes defaults to 1 MiB when zero or negative.
	MaxBodyBytes int64
	// DisallowUnknownFields defaults to true when false and UseDefault is true.
	DisallowUnknownFields bool
	// UseDefault enables secure defaults. It is true for DefaultConfig and when
	// a zero Config is passed to Bind.
	UseDefault bool
	// TimeLayouts are tried after time.RFC3339. The layouts are copied before
	// use and are never read from request input.
	TimeLayouts []string
	// Validator replaces the built-in validate-tag checker when provided.
	Validator Validator
}

// Validator validates a bound destination after decoding.
type Validator interface {
	Validate(any) error
}

// ValidatorFunc adapts a function to Validator.
type ValidatorFunc func(any) error

func (f ValidatorFunc) Validate(value any) error {
	return f(value)
}

const DefaultMaxBodyBytes int64 = 1 << 20

// DefaultConfig returns secure binding defaults.
func DefaultConfig() Config {
	return Config{
		MaxBodyBytes:          DefaultMaxBodyBytes,
		DisallowUnknownFields: true,
		UseDefault:            true,
	}
}

func (c Config) normalize() Config {
	useSecureDefaults := c.UseDefault || (c.MaxBodyBytes == 0 && !c.DisallowUnknownFields && len(c.TimeLayouts) == 0)
	if c.MaxBodyBytes <= 0 {
		c.MaxBodyBytes = DefaultMaxBodyBytes
	}
	if useSecureDefaults {
		c.DisallowUnknownFields = true
	}
	if len(c.TimeLayouts) > 0 {
		c.TimeLayouts = append([]string(nil), c.TimeLayouts...)
	}
	return c
}

func parseTimeLayouts(c Config) []string {
	layouts := []string{time.RFC3339, time.RFC3339Nano}
	return append(layouts, c.TimeLayouts...)
}
