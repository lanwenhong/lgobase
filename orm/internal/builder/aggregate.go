package builder

import (
	"fmt"
	"slices"

	"github.com/lanwenhong/lgobase/orm/dialect"
	"github.com/lanwenhong/lgobase/orm/internal/ormerr"
)

// Count counts non-NULL inputs, or all rows for Col("*").
func (e Expr) Count() Expr { return e.aggregateCall("COUNT", false) }

// CountDistinct counts distinct non-NULL inputs.
func (e Expr) CountDistinct() Expr { return e.aggregateCall("COUNT", true) }

// Sum sums the non-NULL values of e.
func (e Expr) Sum() Expr { return e.aggregateCall("SUM", false) }

// Avg averages the non-NULL values of e.
func (e Expr) Avg() Expr { return e.aggregateCall("AVG", false) }

// Min returns the minimum non-NULL value of e.
func (e Expr) Min() Expr { return e.aggregateCall("MIN", false) }

// Max returns the maximum non-NULL value of e.
func (e Expr) Max() Expr { return e.aggregateCall("MAX", false) }

type aggregateExpr struct {
	fn       string
	arg      Expr
	distinct bool
}

type filteredExpr struct {
	expr      Expr
	condition Condition
}

// Filter limits an aggregate to rows matching condition. FILTER is available
// on PostgreSQL and rejected by MySQL during build.
func (e Expr) Filter(condition Condition) Expr {
	if !e.aggregate {
		return Expr{err: fmt.Errorf("%w: FILTER requires an aggregate expression", ormerr.ErrUnsupportedClause)}
	}
	c := filter([]Condition{condition})
	if c.err != nil {
		return Expr{err: c.err}
	}
	return Expr{node: filteredExpr{expr: e, condition: c}, aggregate: true}
}

func (f filteredExpr) buildExpr(b *compiler) {
	if d, ok := b.dialect.(dialect.FilterDialect); !ok || !d.FilterSupported() {
		b.fail(fmt.Errorf("%w: FILTER is not supported by %s", ormerr.ErrUnsupportedClause, b.dialect.Name()))
		return
	}
	b.expression(f.expr)
	b.sql.WriteString(" FILTER (WHERE ")
	f.condition.node.build(b)
	b.sql.WriteByte(')')
}

type stringAggExpr struct {
	value     Expr
	delimiter Expr
	distinct  bool
	orders    []order
}

// StringAgg builds a dialect-specific string aggregation expression. String
// values in the first argument are column names. Use Val for a bound string.
func (e Expr) StringAgg(delimiter any) Expr {
	if err := e.validate(false); err != nil {
		return Expr{err: err}
	}
	if e.aggregate || e.window || e.windowCapable {
		return Expr{err: fmt.Errorf("%w: nested aggregate in STRING_AGG", ormerr.ErrUnsupportedClause)}
	}
	d := operand(delimiter)
	if d.err != nil {
		return d
	}
	return Expr{node: &stringAggExpr{value: e, delimiter: d}, aggregate: true}
}

// Distinct enables DISTINCT inside a StringAgg expression.
func (e Expr) Distinct() Expr {
	a, ok := e.node.(*stringAggExpr)
	if !ok {
		return Expr{err: fmt.Errorf("%w: DISTINCT is only valid for StringAgg", ormerr.ErrUnsupportedClause)}
	}
	copy := *a
	copy.orders = slices.Clone(a.orders)
	copy.distinct = true
	return Expr{node: &copy, aggregate: true}
}

// OrderBy appends ordering inside a StringAgg expression.
func (e Expr) OrderBy(column string, direction Direction) Expr {
	return e.OrderByExpr(Col(column), direction)
}

// OrderByExpr appends a structured ordering inside a StringAgg expression.
func (e Expr) OrderByExpr(expr Expr, direction Direction) Expr {
	a, ok := e.node.(*stringAggExpr)
	if !ok {
		return Expr{err: fmt.Errorf("%w: aggregate ORDER BY is only valid for StringAgg", ormerr.ErrUnsupportedClause)}
	}
	if err := expr.validate(false); err != nil {
		return Expr{err: err}
	}
	if expr.aggregate || expr.window || expr.windowCapable {
		return Expr{err: fmt.Errorf("%w: aggregate or window function in StringAgg ORDER BY", ormerr.ErrUnsupportedClause)}
	}
	if direction != Asc && direction != Desc {
		return Expr{err: fmt.Errorf("%w: %q", ormerr.ErrInvalidDirection, direction)}
	}
	copy := *a
	copy.orders = append(slices.Clone(a.orders), order{expr: expr, direction: direction})
	return Expr{node: &copy, aggregate: true}
}

func (a *stringAggExpr) buildExpr(b *compiler) {
	fd, ok := b.dialect.(dialect.FunctionDialect)
	if !ok {
		b.fail(fmt.Errorf("%w: %s lacks string aggregation syntax", ormerr.ErrUnsupportedClause, b.dialect.Name()))
		return
	}
	syntax := fd.FunctionSyntax().StringAgg
	if syntax.Name == "" {
		b.fail(fmt.Errorf("%w: %s lacks string aggregation syntax", ormerr.ErrUnsupportedClause, b.dialect.Name()))
		return
	}
	b.sql.WriteString(syntax.Name + "(")
	if a.distinct {
		b.sql.WriteString("DISTINCT ")
	}
	b.expression(a.value)
	if syntax.DelimiterFirst {
		b.sql.WriteString(", ")
		b.expression(a.delimiter)
	}
	if syntax.OrderBeforeDelimiter {
		b.aggregateOrder(a.orders)
		b.sql.WriteString(syntax.SeparatorKeyword)
		// MySQL's SEPARATOR grammar accepts a string literal, not a
		// parameter marker. Keep the public input as a bound value and let
		// the trusted dialect quote only this grammar-required literal.
		d, ok := b.dialect.(dialect.StringLiteralDialect)
		if !ok {
			b.fail(fmt.Errorf("%w: string aggregation delimiter cannot be rendered by %s", ormerr.ErrUnsupportedClause, b.dialect.Name()))
			return
		}
		bound, ok := a.delimiter.node.(*boundValue)
		if !ok {
			b.fail(fmt.Errorf("%w: MySQL GROUP_CONCAT separator must be a bound string", ormerr.ErrInvalidValues))
			return
		}
		var delimiter string
		switch value := bound.value.(type) {
		case string:
			delimiter = value
		case []byte:
			delimiter = string(value)
		default:
			b.fail(fmt.Errorf("%w: MySQL GROUP_CONCAT separator must be a string", ormerr.ErrInvalidValues))
			return
		}
		literal, err := d.QuoteStringLiteral(delimiter)
		if err != nil {
			b.fail(err)
			return
		}
		b.sql.WriteString(literal)
	} else {
		b.aggregateOrder(a.orders)
	}
	b.sql.WriteByte(')')
}

func (b *compiler) aggregateOrder(orders []order) {
	if len(orders) == 0 {
		return
	}
	b.sql.WriteString(" ORDER BY ")
	for i, item := range orders {
		if i > 0 {
			b.sql.WriteString(", ")
		}
		b.expression(item.expr)
		b.sql.WriteByte(' ')
		b.sql.WriteString(string(item.direction))
	}
}

func (e Expr) aggregateCall(fn string, distinct bool) Expr {
	star := fn == "COUNT" && !distinct && e.column == "*" && e.alias == ""
	if err := e.validate(star); err != nil {
		return Expr{err: err}
	}
	if e.aggregate {
		return Expr{err: fmt.Errorf("%w: nested aggregate in %s", ormerr.ErrUnsupportedClause, fn)}
	}
	if e.window || e.windowCapable {
		return Expr{err: fmt.Errorf("%w: aggregate cannot contain a window expression", ormerr.ErrUnsupportedClause)}
	}
	return Expr{node: &aggregateExpr{fn, e, distinct}, aggregate: true}
}

func (a *aggregateExpr) buildExpr(b *compiler) {
	b.sql.WriteString(a.fn + "(")
	if a.distinct {
		b.sql.WriteString("DISTINCT ")
	}
	if target := a.inputCast(b.dialect); target != "" {
		b.cast(a.arg, target)
	} else {
		b.expression(a.arg)
	}
	b.sql.WriteByte(')')
}

// Columns and explicit casts retain their SQL types. Parameter-only CASE
// results need special care: PostgreSQL defaults to text, whereas MySQL
// may compare prepared string arguments numerically inside MIN and MAX.
func (a *aggregateExpr) inputCast(d dialect.Dialect) string {
	if a.arg.node == nil {
		return ""
	}
	fd, ok := d.(dialect.FunctionDialect)
	if !ok {
		return ""
	}
	syntax := fd.FunctionSyntax()
	switch a.fn {
	case "SUM", "AVG":
		if syntax.AggregateNumericType != "" && parameterResult(a.arg, nil) {
			return syntax.AggregateNumericType
		}
	case "MIN", "MAX":
		if syntax.AggregateNumericType != "" && parameterResult(a.arg, numericParam) {
			return syntax.AggregateNumericType
		}
		if parameterResult(a.arg, stringParam) {
			return syntax.TextType
		}
	case "COUNT":
		if _, bound := a.arg.node.(*boundValue); bound {
			return syntax.CountParamType
		}
	}
	return ""
}

func numericParam(value any) bool {
	switch value.(type) {
	case int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64, float32, float64:
		return true
	}
	return false
}

func stringParam(value any) bool {
	_, ok := value.(string)
	return ok
}

// A CASE predicate may reference columns without typing its THEN/ELSE
// results. Only inspect result operands, without evaluating driver values.
func parameterResult(e Expr, accept func(any) bool) bool {
	switch n := e.node.(type) {
	case *boundValue:
		return accept == nil || n.value == nil || accept(n.value)
	case *caseExpr:
		for _, branch := range n.branches {
			if !parameterResult(branch.then, accept) {
				return false
			}
		}
		return n.fallback == nil || parameterResult(*n.fallback, accept)
	case *functionExpr:
		if n.name != "COALESCE" && n.name != "NULLIF" {
			return false
		}
		for _, arg := range n.args {
			if !parameterResult(arg, accept) {
				return false
			}
		}
		return true
	}
	return false
}
