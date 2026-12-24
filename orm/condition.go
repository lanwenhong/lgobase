package orm

import "github.com/lanwenhong/lgobase/orm/internal/builder"

// Eq compares equality. Strings are bound values. Col references a column,
// a *Query becomes a scalar subquery, and untyped nil produces IS NULL.
func Eq(column string, value any) Condition { return Col(column).Eq(value) }

// Ne compares inequality.
func Ne(column string, value any) Condition { return Col(column).Ne(value) }

// Gt compares greater than.
func Gt(column string, value any) Condition { return Col(column).Gt(value) }

// Gte compares greater than or equal.
func Gte(column string, value any) Condition { return Col(column).Gte(value) }

// Lt compares less than.
func Lt(column string, value any) Condition { return Col(column).Lt(value) }

// Lte compares less than or equal.
func Lte(column string, value any) Condition { return Col(column).Lte(value) }

// Like binds a LIKE pattern.
func Like(column, value string) Condition { return Col(column).Like(value) }

// NotLike binds a NOT LIKE pattern. The caller controls % and _ wildcards.
func NotLike(column, pattern string) Condition { return Col(column).NotLike(pattern) }

// ILike performs case-insensitive pattern matching.
func ILike(column, pattern string) Condition { return Col(column).ILike(pattern) }

// NotILike negates case-insensitive pattern matching.
func NotILike(column, pattern string) Condition { return Col(column).NotILike(pattern) }

// Regexp matches a regular expression.
func Regexp(column, pattern string) Condition { return Col(column).Regexp(pattern) }

// NotRegexp negates regular expression matching.
func NotRegexp(column, pattern string) Condition { return Col(column).NotRegexp(pattern) }

// Between tests an inclusive range. Bounds are never reordered.
func Between(column string, lower, upper any) Condition { return Col(column).Between(lower, upper) }

// NotBetween tests whether the column lies outside the inclusive range.
func NotBetween(column string, lower, upper any) Condition {
	return Col(column).NotBetween(lower, upper)
}

// IsNull tests SQL NULL without creating a bound parameter.
func IsNull(column string) Condition { return Col(column).IsNull() }

// IsNotNull tests the absence of SQL NULL.
func IsNotNull(column string) Condition { return Col(column).IsNotNull() }

// In accepts a slice, array or single-column SELECT. Empty lists match no rows.
func In(column string, values any) Condition { return Col(column).In(values) }

// NotIn accepts a nonempty list or a single-column SELECT. Empty lists are
// rejected to prevent a filter from turning into a global UPDATE or DELETE.
func NotIn(column string, values any) Condition { return Col(column).NotIn(values) }

// Tuple groups at least two column names in the order used by each row.
// Use Tuple("merchant_id", "order_id").In(rows) to match complete keys.
func Tuple(columns ...string) ColumnTuple { return builder.Tuple(columns...) }

// Exists tests for at least one row, including correlated SELECTs.
func Exists(q *Query) Condition { return builder.Exists(q) }

// NotExists tests for no matching rows.
func NotExists(q *Query) Condition { return builder.NotExists(q) }

// And combines one or more valid conditions with AND.
func And(conditions ...Condition) Condition { return builder.And(conditions...) }

// Or combines one or more valid conditions with OR and preserves grouping.
func Or(conditions ...Condition) Condition { return builder.Or(conditions...) }

// Not negates one predicate or an AND group. Use Not(Or(...)) to negate
// alternatives. Reject empty IN groups that would become unconditional.
func Not(conditions ...Condition) Condition { return builder.Not(conditions...) }
