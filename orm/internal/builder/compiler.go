package builder

import (
	"database/sql"
	"fmt"
	"strings"

	"github.com/lanwenhong/lgobase/orm/dialect"
	"github.com/lanwenhong/lgobase/orm/internal/identifier"
	"github.com/lanwenhong/lgobase/orm/internal/ormerr"
)

type compiler struct {
	dialect dialect.Dialect
	sql     strings.Builder
	args    []any
	err     error
	// Only active while planning dependent SET expressions.
	readColumn func(string)
}

func (q *Query) compiler() (*compiler, error) {
	if err := q.validate(); err != nil {
		return nil, err
	}
	b := &compiler{dialect: q.dialect}
	// Most statements are short, but an initial buffer avoids the small
	// builder reallocations that occur while writing the SQL prefix and the
	// first identifiers. The capacity is only a hint and does not affect the
	// rendered SQL or any validation path.
	b.sql.Grow(128)
	return b, nil
}

func (q *Query) validate() error {
	if q == nil {
		return ormerr.ErrInvalidDialect
	}
	if q.err != nil {
		return q.err
	}
	if q.dialect == nil {
		return ormerr.ErrInvalidDialect
	}
	if err := q.validateJoinFeatures(); err != nil {
		return err
	}
	if err := q.validateCTEs(); err != nil {
		return err
	}
	if q.stmt.set != nil {
		if q.stmt.maxExecutionTime != nil {
			return fmt.Errorf("%w: optimizer hint on a set operation is not supported", ormerr.ErrUnsupportedClause)
		}
		return q.stmt.validateSet()
	}
	if err := q.stmt.validateLocking(); err != nil {
		return err
	}
	if q.stmt.table == "" && q.stmt.sub == nil {
		return ormerr.ErrMissingTable
	}
	// A JOIN may be completed by a later On or Using call. Check every join when
	// compiling or taking a snapshot for a subquery.
	for i, j := range q.stmt.joins {
		if j.kind != crossJoin && j.on.node == nil && len(j.using) == 0 {
			return fmt.Errorf("%w: join %d (%s) requires ON or USING", ormerr.ErrInvalidCondition, i+1, j.kind)
		}
	}
	return nil
}

func (b *compiler) fail(err error) {
	if b.err == nil {
		b.err = err
	}
}

func (b *compiler) result() (string, []any, error) {
	if b.err != nil {
		return "", nil, b.err
	}
	return b.sql.String(), b.args, nil
}

func (b *compiler) returning(exprs []Expr, operation dialect.ReturningOperation, association bool) {
	if len(exprs) == 0 {
		return
	}
	supported := false
	if d, ok := b.dialect.(dialect.ReturningCapabilityDialect); ok {
		supported = d.ReturningSupportedFor(operation)
	} else if d, ok := b.dialect.(dialect.ReturningDialect); ok {
		supported = d.ReturningSupported()
	}
	if !supported {
		b.fail(fmt.Errorf("%w: RETURNING is not supported by %s", ormerr.ErrUnsupportedClause, b.dialect.Name()))
		return
	}
	if association {
		if d, ok := b.dialect.(dialect.ReturningAssociationDialect); ok && !d.ReturningAssociationSupported(operation) {
			b.fail(fmt.Errorf("%w: RETURNING is not supported for an associated %s by %s", ormerr.ErrUnsupportedClause, returningOperationName(operation), b.dialect.Name()))
			return
		}
	}
	if d, ok := b.dialect.(dialect.ReturningExpressionDialect); ok {
		for _, expr := range exprs {
			if expr.aggregate && !d.ReturningAggregatesSupported() {
				b.fail(fmt.Errorf("%w: aggregate expressions are not supported in RETURNING by %s", ormerr.ErrUnsupportedClause, b.dialect.Name()))
				return
			}
			if _, scalar := expr.node.(scalarExpr); scalar && !d.ReturningSubqueriesSupported() {
				b.fail(fmt.Errorf("%w: scalar subqueries are not supported in RETURNING by %s", ormerr.ErrUnsupportedClause, b.dialect.Name()))
				return
			}
		}
	}
	b.sql.WriteString(" RETURNING ")
	for i, expr := range exprs {
		if i > 0 {
			b.sql.WriteString(", ")
		}
		b.expression(expr)
	}
}

func returningOperationName(operation dialect.ReturningOperation) string {
	switch operation {
	case dialect.ReturningInsert:
		return "INSERT"
	case dialect.ReturningUpdate:
		return "UPDATE"
	case dialect.ReturningDelete:
		return "DELETE"
	case dialect.ReturningReplace:
		return "REPLACE"
	default:
		return "write"
	}
}

func validateBoundValue(value any) error {
	switch value.(type) {
	case DefaultValue, *DefaultValue, IncomingValue, *IncomingValue, ConflictTarget, *ConflictTarget, Upsert, *Upsert,
		Expr, *Expr, Query, *Query, Condition, *Condition, ColumnTuple, *ColumnTuple, CaseBuilder, *CaseBuilder,
		NamedArg, *NamedArg, sql.NamedArg, *sql.NamedArg, Identifier, *Identifier:
		return fmt.Errorf("%w: expected a bound value, got %T", ormerr.ErrInvalidValues, value)
	}
	return nil
}

func (b *compiler) bind(value any) string {
	if err := validateBoundValue(value); err != nil {
		b.fail(err)
		return ""
	}
	if b.args == nil {
		b.args = make([]any, 0, 4)
	}
	b.args = append(b.args, value)
	return b.dialect.BindVar(len(b.args))
}

// reserveArgs keeps already-bound values and grows the argument backing array
// only when the caller has a reliable lower bound for upcoming parameters.
// It is intentionally a capacity hint. Binding still goes through bind so
// validation and placeholder ordering remain centralized.
func (b *compiler) reserveArgs(additional int) {
	if additional <= 0 || cap(b.args)-len(b.args) >= additional {
		return
	}
	args := make([]any, len(b.args), len(b.args)+additional)
	copy(args, b.args)
	b.args = args
}

func (b *compiler) reserveRowArgs(rows, columns int) {
	if rows <= 0 || columns <= 0 || rows > int(^uint(0)>>1)/columns {
		return
	}
	b.reserveArgs(rows * columns)
}

func (b *compiler) identifier(name string, wildcard bool) {
	quoted, err := identifier.Quote(b.dialect, name, wildcard)
	if err != nil {
		b.fail(err)
		return
	}
	b.sql.WriteString(quoted)
}

// columnList renders a parenthesized list of individually quoted identifiers.
func (b *compiler) columnList(columns []string) {
	b.sql.WriteByte('(')
	for i, col := range columns {
		if i > 0 {
			b.sql.WriteString(", ")
		}
		b.identifier(col, false)
	}
	b.sql.WriteByte(')')
}

func (b *compiler) predicate(clause string, c Condition) {
	if c.node != nil {
		b.sql.WriteString(clause)
		c.node.build(b)
	}
}
