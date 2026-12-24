package builder

import (
	"fmt"

	"github.com/lanwenhong/lgobase/orm/internal/identifier"
	"github.com/lanwenhong/lgobase/orm/internal/ormerr"
)

// Expr is an immutable SQL expression. Its zero value is invalid.
// Only SELECT projections may have an alias.
type Expr struct {
	column        string // only plain column references, including SELECT wildcards
	node          expressionNode
	aggregate     bool // aggregate in this SELECT scope, excluding scalar subqueries
	window        bool // window function in this SELECT scope, excluding scalar subqueries
	windowCapable bool // window function awaiting an OVER clause
	alias         string
	err           error
}

// Only builder-defined nodes can write SQL. Plain columns are stored directly
// so projection and set-operation checks can distinguish them from expressions.
type expressionNode interface {
	buildExpr(*compiler)
}

// Col references a column instead of binding its name as a string value.
func Col(column string) Expr {
	return Expr{column: column, err: identifier.Validate(column, true)}
}

// Val always binds its argument. In particular, Val(nil) emits a placeholder.
func Val(value any) Expr {
	if err := validateBoundValue(value); err != nil {
		return Expr{err: err}
	}
	return Expr{node: &boundValue{value}}
}

type boundValue struct{ value any }

func (v *boundValue) buildExpr(b *compiler) {
	b.sql.WriteString(b.bind(v.value))
}

// operand normalizes arithmetic, comparison, range and CASE operands.
// Only explicit expressions and queries can contribute SQL structure.
func operand(value any) Expr {
	switch v := value.(type) {
	case DefaultValue, *DefaultValue:
		return Expr{node: defaultExpression{}}
	case Expr:
		if err := v.validate(false); err != nil {
			return Expr{err: err}
		}
		return v
	case *Query:
		return Scalar(v)
	default:
		return Val(v)
	}
}

// Scalar embeds a single-column SELECT. The caller must ensure at most one row.
func Scalar(q *Query) Expr {
	sub, err := snapshot(q, 1)
	return Expr{node: scalarExpr{sub}, err: err}
}

type scalarExpr struct{ query *Query }

func (s scalarExpr) buildExpr(b *compiler) { b.subquery(s.query) }

// As assigns a single identifier as the SELECT output name.
func (e Expr) As(alias string) Expr {
	if e.err == nil && (!identifier.ValidComponent(alias) || e.wildcard()) {
		e.err = fmt.Errorf("%w: expression alias %q", ormerr.ErrInvalidIdentifier, alias)
	}
	e.alias = alias
	return e
}

func (e Expr) wildcard() bool {
	return len(e.column) > 0 && e.column[len(e.column)-1] == '*'
}

func (e Expr) validate(projection bool) error {
	if e.err != nil {
		return e.err
	}
	if e.column == "" && e.node == nil {
		return ormerr.ErrInvalidIdentifier
	}
	if !projection && (e.alias != "" || e.wildcard()) {
		return fmt.Errorf("%w: alias or wildcard outside SELECT", ormerr.ErrInvalidIdentifier)
	}
	return nil
}

func (b *compiler) expression(e Expr) {
	if e.node != nil {
		e.node.buildExpr(b)
	} else {
		if b.readColumn != nil {
			b.readColumn(e.column)
		}
		b.identifier(e.column, true)
	}
	if e.alias != "" {
		b.sql.WriteString(" AS ")
		b.identifier(e.alias, false)
	}
}
