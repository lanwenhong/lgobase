package builder

import (
	"fmt"
	"slices"

	"github.com/lanwenhong/lgobase/orm/internal/ormerr"
)

// Scope transforms a query into a reusable query variant. Scope functions
// should use the ordinary immutable Query methods and return the result.
// Values captured by a scope are bound as values when the returned query is
// built.
type Scope func(*Query) *Query

// Scopes applies each scope in order and returns a new query. The receiver is
// never modified, so one scope can safely be reused for independent queries.
// A nil scope or a scope that returns nil becomes a build-time error.
func (q *Query) Scopes(scopes ...Scope) *Query {
	n := q.clone()
	for i, scope := range scopes {
		if scope == nil {
			n.fail(fmt.Errorf("%w: nil scope at position %d", ormerr.ErrInvalidValues, i+1))
			return n
		}
		priorErr := n.err
		applied := scope(n)
		if applied == nil {
			n.fail(fmt.Errorf("%w: scope at position %d returned nil", ormerr.ErrInvalidValues, i+1))
			return n
		}
		n = applied.clone()
		// Preserve the first error in the chain even if a scope returns a
		// separately constructed query.
		if priorErr != nil {
			n.err = priorErr
		}
	}
	return n
}

// WhereScope creates a scope that appends reusable WHERE conditions. The
// condition slice is copied when the scope is created.
func WhereScope(conditions ...Condition) Scope {
	owned := slices.Clone(conditions)
	return func(q *Query) *Query {
		return q.Where(owned...)
	}
}
