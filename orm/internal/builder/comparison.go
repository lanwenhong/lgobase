package builder

import (
	"fmt"

	"github.com/lanwenhong/lgobase/orm/dialect"
	"github.com/lanwenhong/lgobase/orm/internal/ormerr"
)

type comparison struct {
	left     Expr
	operator string
	right    Expr
}

func compare(left Expr, operator string, value any) Condition {
	if err := left.validate(false); err != nil {
		return Condition{err: err}
	}
	if value == nil {
		switch operator {
		case "=":
			return left.IsNull()
		case "<>":
			return left.IsNotNull()
		default:
			return Condition{err: fmt.Errorf("%w: %s with nil", ormerr.ErrInvalidCondition, operator)}
		}
	}
	right := operand(value)
	if right.err != nil {
		return Condition{err: right.err}
	}
	return Condition{node: comparison{left, operator, right}, aggregate: left.aggregate || right.aggregate, window: left.window || right.window, windowCapable: left.windowCapable || right.windowCapable}
}

// Eq compares equality.
func (e Expr) Eq(value any) Condition { return compare(e, "=", value) }

// Ne compares inequality.
func (e Expr) Ne(value any) Condition { return compare(e, "<>", value) }

// Gt compares greater than.
func (e Expr) Gt(value any) Condition { return compare(e, ">", value) }

// Gte compares greater than or equal.
func (e Expr) Gte(value any) Condition { return compare(e, ">=", value) }

// Lt compares less than.
func (e Expr) Lt(value any) Condition { return compare(e, "<", value) }

// Lte compares less than or equal.
func (e Expr) Lte(value any) Condition { return compare(e, "<=", value) }

// Like binds a LIKE pattern.
func (e Expr) Like(value string) Condition { return compare(e, "LIKE", value) }

// NotLike binds a NOT LIKE pattern.
func (e Expr) NotLike(pattern string) Condition { return compare(e, "NOT LIKE", pattern) }

type patternKind uint8

const (
	patternILike patternKind = iota + 1
	patternNotILike
	patternRegexp
	patternNotRegexp
)

type patternComparison struct {
	left, right Expr
	kind        patternKind
}

func makePattern(e Expr, kind patternKind, value string) Condition {
	if err := e.validate(false); err != nil {
		return Condition{err: err}
	}
	right := Val(value)
	return Condition{node: patternComparison{left: e, right: right, kind: kind}, aggregate: e.aggregate, window: e.window, windowCapable: e.windowCapable}
}

// ILike performs case-insensitive pattern matching. PostgreSQL uses ILIKE;
// MySQL uses LIKE under its configured collation.
func (e Expr) ILike(pattern string) Condition { return makePattern(e, patternILike, pattern) }

// NotILike negates ILike using the dialect's native operator.
func (e Expr) NotILike(pattern string) Condition { return makePattern(e, patternNotILike, pattern) }

// Regexp matches a regular expression using the dialect's native operator.
func (e Expr) Regexp(pattern string) Condition { return makePattern(e, patternRegexp, pattern) }

// NotRegexp negates a regular expression match.
func (e Expr) NotRegexp(pattern string) Condition { return makePattern(e, patternNotRegexp, pattern) }

func (n patternComparison) build(b *compiler) {
	d, ok := b.dialect.(dialect.PatternDialect)
	if !ok {
		b.fail(fmt.Errorf("%w: pattern matching is not supported by %s", ormerr.ErrUnsupportedClause, b.dialect.Name()))
		return
	}
	operator := ""
	switch d.PatternSyntax() {
	case dialect.PatternPostgres:
		switch n.kind {
		case patternILike:
			operator = "ILIKE"
		case patternNotILike:
			operator = "NOT ILIKE"
		case patternRegexp:
			operator = "~"
		case patternNotRegexp:
			operator = "!~"
		}
	case dialect.PatternMySQL:
		switch n.kind {
		case patternILike:
			operator = "LIKE"
		case patternNotILike:
			operator = "NOT LIKE"
		case patternRegexp:
			operator = "REGEXP"
		case patternNotRegexp:
			operator = "NOT REGEXP"
		}
	default:
		b.fail(fmt.Errorf("%w: invalid pattern syntax", ormerr.ErrUnsupportedClause))
		return
	}
	b.expression(n.left)
	b.sql.WriteByte(' ')
	b.sql.WriteString(operator)
	b.sql.WriteByte(' ')
	b.expression(n.right)
}

func (n comparison) build(b *compiler) {
	b.expression(n.left)
	b.sql.WriteString(" " + n.operator + " ")
	b.expression(n.right)
}

type rangeCondition struct {
	expr         Expr
	lower, upper Expr
	not          bool
}

// Between accepts bound values, expressions and scalar queries as endpoints.
func (e Expr) Between(lower, upper any) Condition { return makeRange(e, lower, upper, false) }

// NotBetween negates the inclusive range, preserving SQL NULL semantics.
func (e Expr) NotBetween(lower, upper any) Condition { return makeRange(e, lower, upper, true) }

func makeRange(e Expr, lower, upper any, not bool) Condition {
	if err := e.validate(false); err != nil {
		return Condition{err: err}
	}
	if lower == nil || upper == nil {
		return Condition{err: fmt.Errorf("%w: BETWEEN requires two non-nil bounds", ormerr.ErrInvalidCondition)}
	}
	lo := operand(lower)
	if lo.err != nil {
		return Condition{err: lo.err}
	}
	hi := operand(upper)
	if hi.err != nil {
		return Condition{err: hi.err}
	}
	return Condition{node: rangeCondition{e, lo, hi, not}, aggregate: e.aggregate || lo.aggregate || hi.aggregate, window: e.window || lo.window || hi.window, windowCapable: e.windowCapable || lo.windowCapable || hi.windowCapable}
}

func (n rangeCondition) build(b *compiler) {
	b.expression(n.expr)
	if n.not {
		b.sql.WriteString(" NOT")
	}
	b.sql.WriteString(" BETWEEN ")
	b.expression(n.lower)
	b.sql.WriteString(" AND ")
	b.expression(n.upper)
}

type nullCondition struct {
	expr Expr
	not  bool
}

// IsNull checks whether the expression is NULL.
func (e Expr) IsNull() Condition { return makeNull(e, false) }

// IsNotNull checks whether the expression is non-NULL.
func (e Expr) IsNotNull() Condition { return makeNull(e, true) }

func makeNull(e Expr, not bool) Condition {
	if err := e.validate(false); err != nil {
		return Condition{err: err}
	}
	return Condition{node: nullCondition{e, not}, aggregate: e.aggregate, window: e.window, windowCapable: e.windowCapable}
}

func (n nullCondition) build(b *compiler) {
	b.expression(n.expr)
	if n.not {
		b.sql.WriteString(" IS NOT NULL")
	} else {
		b.sql.WriteString(" IS NULL")
	}
}
