package orm

import "github.com/lanwenhong/lgobase/orm/internal/builder"

// Col references a column instead of binding its name as a string value.
func Col(column string) Expr { return builder.Col(column) }

// Val creates a bound parameter, including for strings and nil. Use Col for
// a column reference. Chain Add, Sub, Mul or Div to build arithmetic.
func Val(value any) Expr { return builder.Val(value) }

// Case starts a CASE expression. Case().When(condition) tests predicates.
// Case(Col("status")).When("paid") compares values. Finish with End().
func Case(subject ...Expr) CaseBuilder { return builder.Case(subject...) }

// Aggregate arguments retain the column-name shorthand. Explicit Val
// expressions distinguish data from column names at these entry points.
func aggregateArg[T string | Expr](value T) Expr {
	if column, ok := any(value).(string); ok {
		return Col(column)
	}
	return any(value).(Expr)
}

// Count counts non-NULL inputs, or rows for Count("*").
func Count[T string | Expr](value T) Expr { return aggregateArg(value).Count() }

// CountDistinct counts distinct non-NULL inputs.
func CountDistinct[T string | Expr](value T) Expr { return aggregateArg(value).CountDistinct() }

// Sum sums a column or expression.
func Sum[T string | Expr](value T) Expr { return aggregateArg(value).Sum() }

// Avg averages a column or expression.
func Avg[T string | Expr](value T) Expr { return aggregateArg(value).Avg() }

// Min returns the minimum of a column or expression.
func Min[T string | Expr](value T) Expr { return aggregateArg(value).Min() }

// Max returns the maximum of a column or expression.
func Max[T string | Expr](value T) Expr { return aggregateArg(value).Max() }

// StringAgg concatenates non-NULL values with a bound delimiter. The first
// argument string is a column name. Use orm.Val for a bound string value.
func StringAgg[T string | Expr](value T, delimiter any) Expr {
	return aggregateArg(value).StringAgg(delimiter)
}

// Scalar embeds a single-column SELECT. The caller must ensure at most one row.
func Scalar(q *Query) Expr { return builder.Scalar(q) }
