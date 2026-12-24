// Package identifier validates and quotes SQL names shared across clauses.
package identifier

import (
	"fmt"
	"strings"

	"github.com/lanwenhong/lgobase/orm/dialect"
	"github.com/lanwenhong/lgobase/orm/internal/ormerr"
)

// ValidComponent checks an unqualified name such as an alias.
func ValidComponent(name string) bool {
	if name == "" {
		return false
	}
	for i := range len(name) {
		c := name[i]
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '_' || i > 0 && c >= '0' && c <= '9' {
			continue
		}
		return false
	}
	return true
}

// Validate checks every component, optionally allowing a final wildcard.
func Validate(name string, wildcard bool) error {
	_, err := splitAndValidate(name, wildcard)
	return err
}

func splitAndValidate(name string, wildcard bool) ([]string, error) {
	parts := strings.Split(name, ".")
	for i, part := range parts {
		if wildcard && part == "*" && i == len(parts)-1 {
			continue
		}
		if !ValidComponent(part) {
			return nil, fmt.Errorf("%w: %q", ormerr.ErrInvalidIdentifier, name)
		}
	}
	return parts, nil
}

// Quote validates the whole name before quoting each component separately.
func Quote(d dialect.Dialect, name string, wildcard bool) (string, error) {
	parts, err := splitAndValidate(name, wildcard)
	if err != nil {
		return "", err
	}
	for i, part := range parts {
		if wildcard && part == "*" && i == len(parts)-1 {
			continue
		}
		if v, ok := d.(dialect.IdentifierValidator); ok {
			if err := v.ValidateIdentifier(part); err != nil {
				return "", err
			}
		}
		parts[i] = d.QuoteIdentifier(part)
	}
	return strings.Join(parts, "."), nil
}
