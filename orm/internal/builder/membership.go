package builder

import (
	"fmt"
	"reflect"
	"slices"

	"github.com/lanwenhong/lgobase/orm/dialect"
	"github.com/lanwenhong/lgobase/orm/internal/identifier"
	"github.com/lanwenhong/lgobase/orm/internal/ormerr"
)

// ColumnTuple is an immutable list of column names for row comparisons.
type ColumnTuple struct{ columns []string }

// Tuple takes a snapshot so later changes to the caller's slice are harmless.
func Tuple(columns ...string) ColumnTuple {
	return ColumnTuple{columns: slices.Clone(columns)}
}

// In matches complete rows from a slice, array or SELECT of the same width.
func (t ColumnTuple) In(rows any) Condition { return t.membership(rows, false) }

// NotIn excludes matching rows. An empty list is rejected.
func (t ColumnTuple) NotIn(rows any) Condition { return t.membership(rows, true) }

func (t ColumnTuple) membership(rows any, not bool) Condition {
	if len(t.columns) < 2 {
		return Condition{err: fmt.Errorf("%w: tuple requires at least two columns", ormerr.ErrInvalidCondition)}
	}
	for _, column := range t.columns {
		if err := identifier.Validate(column, false); err != nil {
			return Condition{err: err}
		}
	}
	return inCondition{columns: t.columns, not: not}.condition(rows)
}

type inCondition struct {
	expr    Expr     // single-column form
	columns []string // tuple form
	values  []any    // row-major order
	sub     *Query
	not     bool
}

// In tests membership in a list or SELECT.
func (e Expr) In(values any) Condition { return inCondition{expr: e}.condition(values) }

// NotIn tests exclusion from a nonempty list or SELECT.
func (e Expr) NotIn(values any) Condition { return inCondition{expr: e, not: true}.condition(values) }

func (n inCondition) condition(values any) Condition {
	if len(n.columns) == 0 {
		if err := n.expr.validate(false); err != nil {
			return Condition{err: err}
		}
	}
	width := max(1, len(n.columns))
	if q, ok := values.(*Query); ok {
		sub, err := snapshot(q, width)
		if err != nil {
			return Condition{err: err}
		}
		if v, ok := sub.dialect.(dialect.InPaginationValidator); ok {
			if err := sub.stmt.validateInPagination(v); err != nil {
				return Condition{err: err}
			}
		}
		n.sub = sub
	} else if values != nil {
		list, err := inValues(values, width)
		if err != nil {
			return Condition{err: err}
		}
		n.values = list
	}
	empty := n.sub == nil && len(n.values) == 0
	if n.not && empty {
		return Condition{err: fmt.Errorf("%w: empty NOT IN", ormerr.ErrInvalidCondition)}
	}
	return Condition{node: n, aggregate: n.expr.aggregate, window: n.expr.window, windowCapable: n.expr.windowCapable, alwaysFalse: empty}
}

// Copy both levels of the list while preserving the original Go values.
// A nil cell is a bound SQL NULL. A nil row cannot describe a complete key.
func inValues(values any, width int) ([]any, error) {
	v := reflect.ValueOf(values)
	if v.Kind() != reflect.Slice && v.Kind() != reflect.Array {
		return nil, fmt.Errorf("%w: IN requires a slice, array or query", ormerr.ErrInvalidCondition)
	}
	if width == 1 {
		list := make([]any, v.Len())
		for i := range list {
			list[i] = v.Index(i).Interface()
		}
		return list, nil
	}
	list := make([]any, 0, v.Len())
	for i := range v.Len() {
		row := v.Index(i)
		if row.Kind() == reflect.Interface {
			row = row.Elem()
		}
		if row.Kind() != reflect.Slice && row.Kind() != reflect.Array {
			return nil, fmt.Errorf("%w: IN row %d requires a slice or array", ormerr.ErrInvalidCondition, i+1)
		}
		if row.Len() != width {
			return nil, fmt.Errorf("%w: IN row %d has %d values, want %d", ormerr.ErrInvalidCondition, i+1, row.Len(), width)
		}
		for j := range width {
			list = append(list, row.Index(j).Interface())
		}
	}
	return list, nil
}

func (n inCondition) operand(b *compiler) {
	if len(n.columns) == 0 {
		b.expression(n.expr)
	} else {
		if b.readColumn != nil {
			for _, name := range n.columns {
				b.readColumn(name)
			}
		}
		b.columnList(n.columns)
	}
}

// The empty-list rewrite must preserve validation of nested expressions
// without leaking their SQL or consuming any of the outer placeholders.
func (n inCondition) build(b *compiler) {
	if n.sub == nil && len(n.values) == 0 {
		check := compiler{dialect: b.dialect}
		n.operand(&check)
		if check.err != nil {
			b.fail(check.err)
			return
		}
		b.sql.WriteString("1 = 0")
		return
	}
	n.operand(b)
	if n.not {
		b.sql.WriteString(" NOT")
	}
	b.sql.WriteString(" IN ")
	if n.sub != nil {
		b.subquery(n.sub)
		return
	}
	if len(n.columns) == 0 {
		b.boundList(n.values)
		return
	}
	b.sql.WriteByte('(')
	width := len(n.columns)
	for i := 0; i < len(n.values); i += width {
		if i > 0 {
			b.sql.WriteString(", ")
		}
		b.boundList(n.values[i : i+width])
	}
	b.sql.WriteByte(')')
}

// boundList writes one scalar IN list or one row of a tuple IN list.
func (b *compiler) boundList(values []any) {
	b.sql.WriteByte('(')
	for i, value := range values {
		if i > 0 {
			b.sql.WriteString(", ")
		}
		b.sql.WriteString(b.bind(value))
	}
	b.sql.WriteByte(')')
}

type existence struct {
	sub *Query
	not bool
}

// Exists tests for at least one row, including correlated SELECTs.
func Exists(q *Query) Condition { return exists(q, false) }

// NotExists tests for no matching rows.
func NotExists(q *Query) Condition { return exists(q, true) }

func exists(q *Query, not bool) Condition {
	sub, err := snapshot(q, 0)
	if err != nil {
		return Condition{err: err}
	}
	return Condition{node: existence{sub, not}}
}

func (n existence) build(b *compiler) {
	if n.not {
		b.sql.WriteString("NOT ")
	}
	b.sql.WriteString("EXISTS ")
	b.subquery(n.sub)
}
