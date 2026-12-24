package builder

import (
	"fmt"
	"slices"
	"strconv"

	"github.com/lanwenhong/lgobase/orm/internal/ormerr"
)

type frameBoundKind uint8

const (
	frameUnboundedPreceding frameBoundKind = iota + 1
	framePreceding
	frameCurrentRow
	frameFollowing
	frameUnboundedFollowing
)

// FrameBound is a validated window-frame boundary.
type FrameBound struct {
	kind   frameBoundKind
	offset int
	err    error
}

func UnboundedPreceding() FrameBound { return FrameBound{kind: frameUnboundedPreceding} }
func Preceding(offset int) FrameBound {
	if offset < 0 {
		return FrameBound{err: fmt.Errorf("%w: negative PRECEDING offset", ormerr.ErrInvalidExpression)}
	}
	return FrameBound{kind: framePreceding, offset: offset}
}
func CurrentRow() FrameBound { return FrameBound{kind: frameCurrentRow} }
func Following(offset int) FrameBound {
	if offset < 0 {
		return FrameBound{err: fmt.Errorf("%w: negative FOLLOWING offset", ormerr.ErrInvalidExpression)}
	}
	return FrameBound{kind: frameFollowing, offset: offset}
}
func UnboundedFollowing() FrameBound { return FrameBound{kind: frameUnboundedFollowing} }

type windowFrame struct {
	unit       string
	start, end FrameBound
}

// Window describes PARTITION BY, window ordering and an optional ROWS/RANGE
// frame. It is immutable and can be reused across expressions.
type Window struct {
	partition []Expr
	orders    []order
	frame     *windowFrame
	err       error
}

// PartitionBy starts a window definition using validated column names.
func PartitionBy(columns ...string) Window { return Window{}.PartitionBy(columns...) }

// PartitionBy appends columns to the window partition.
func (w Window) PartitionBy(columns ...string) Window {
	exprs := make([]Expr, len(columns))
	for i, column := range columns {
		exprs[i] = Col(column)
	}
	return w.PartitionByExpr(exprs...)
}

// PartitionByExpr appends structured expressions to the window partition.
func (w Window) PartitionByExpr(exprs ...Expr) Window {
	n := w.clone()
	if len(exprs) == 0 {
		n.fail(fmt.Errorf("%w: empty PARTITION BY", ormerr.ErrInvalidExpression))
		return n
	}
	for _, expr := range exprs {
		if err := expr.validate(false); err != nil {
			n.fail(err)
			return n
		}
		if expr.aggregate || expr.window || expr.windowCapable {
			n.fail(fmt.Errorf("%w: aggregate or window function in PARTITION BY", ormerr.ErrUnsupportedClause))
			return n
		}
	}
	n.partition = append(slices.Clone(n.partition), exprs...)
	return n
}

// OrderBy appends a column and direction to the window ordering.
func (w Window) OrderBy(column string, direction Direction) Window {
	return w.OrderByExpr(Col(column), direction)
}

// OrderByExpr appends a structured expression to the window ordering.
func (w Window) OrderByExpr(expr Expr, direction Direction) Window {
	n := w.clone()
	if err := expr.validate(false); err != nil {
		n.fail(err)
	}
	if expr.window || expr.windowCapable {
		n.fail(fmt.Errorf("%w: window function cannot be nested in window ORDER BY", ormerr.ErrUnsupportedClause))
	}
	if direction != Asc && direction != Desc {
		n.fail(fmt.Errorf("%w: %q", ormerr.ErrInvalidDirection, direction))
	}
	n.orders = append(slices.Clone(n.orders), order{expr: expr, direction: direction})
	return n
}

// RowsBetween sets a ROWS frame.
func (w Window) RowsBetween(start, end FrameBound) Window { return w.between("ROWS", start, end) }

// RangeBetween sets a RANGE frame.
func (w Window) RangeBetween(start, end FrameBound) Window { return w.between("RANGE", start, end) }

func (w Window) between(unit string, start, end FrameBound) Window {
	n := w.clone()
	if err := validateFrame(start, end); err != nil {
		n.fail(err)
		return n
	}
	n.frame = &windowFrame{unit: unit, start: start, end: end}
	return n
}

func (w Window) clone() Window {
	n := w
	n.partition = slices.Clone(w.partition)
	n.orders = slices.Clone(w.orders)
	if w.frame != nil {
		frame := *w.frame
		n.frame = &frame
	}
	return n
}

func (w *Window) fail(err error) {
	if w.err == nil {
		w.err = err
	}
}

func validateFrame(start, end FrameBound) error {
	if start.err != nil {
		return start.err
	}
	if end.err != nil {
		return end.err
	}
	if start.kind == 0 || end.kind == 0 {
		return fmt.Errorf("%w: invalid window frame boundary", ormerr.ErrInvalidExpression)
	}
	if start.kind == frameUnboundedFollowing || end.kind == frameUnboundedPreceding {
		return fmt.Errorf("%w: invalid window frame boundary order", ormerr.ErrInvalidExpression)
	}
	if frameRank(start) > frameRank(end) {
		return fmt.Errorf("%w: window frame start follows end", ormerr.ErrInvalidExpression)
	}
	return nil
}

func frameRank(bound FrameBound) int {
	switch bound.kind {
	case frameUnboundedPreceding:
		return -1 << 60
	case framePreceding:
		return -bound.offset
	case frameCurrentRow:
		return 0
	case frameFollowing:
		return bound.offset
	case frameUnboundedFollowing:
		return 1 << 60
	default:
		return 0
	}
}

func (b FrameBound) buildSQL() string {
	switch b.kind {
	case frameUnboundedPreceding:
		return "UNBOUNDED PRECEDING"
	case framePreceding:
		return strconv.Itoa(b.offset) + " PRECEDING"
	case frameCurrentRow:
		return "CURRENT ROW"
	case frameFollowing:
		return strconv.Itoa(b.offset) + " FOLLOWING"
	case frameUnboundedFollowing:
		return "UNBOUNDED FOLLOWING"
	default:
		return ""
	}
}

func (w Window) validate() error {
	if w.err != nil {
		return w.err
	}
	for _, expr := range w.partition {
		if err := expr.validate(false); err != nil {
			return err
		}
	}
	for _, item := range w.orders {
		if err := item.expr.validate(false); err != nil {
			return err
		}
		if item.direction != Asc && item.direction != Desc {
			return fmt.Errorf("%w: %q", ormerr.ErrInvalidDirection, item.direction)
		}
	}
	if w.frame != nil {
		return validateFrame(w.frame.start, w.frame.end)
	}
	return nil
}

func (b *compiler) window(w Window) {
	if err := w.validate(); err != nil {
		b.fail(err)
		return
	}
	b.sql.WriteString(" OVER (")
	first := true
	if len(w.partition) > 0 {
		b.sql.WriteString("PARTITION BY ")
		for i, expr := range w.partition {
			if i > 0 {
				b.sql.WriteString(", ")
			}
			b.expression(expr)
		}
		first = false
	}
	for i, item := range w.orders {
		if first {
			b.sql.WriteString("ORDER BY ")
			first = false
		} else if i == 0 {
			b.sql.WriteString(" ORDER BY ")
		} else {
			b.sql.WriteString(", ")
		}
		b.expression(item.expr)
		b.sql.WriteByte(' ')
		b.sql.WriteString(string(item.direction))
	}
	if w.frame != nil {
		b.sql.WriteByte(' ')
		b.sql.WriteString(w.frame.unit + " BETWEEN " + w.frame.start.buildSQL() + " AND " + w.frame.end.buildSQL())
	}
	b.sql.WriteByte(')')
}

type windowFunction struct {
	name string
	args []Expr
}

func (f *windowFunction) buildExpr(b *compiler) {
	b.sql.WriteString(f.name + "(")
	for i, arg := range f.args {
		if i > 0 {
			b.sql.WriteString(", ")
		}
		b.expression(arg)
	}
	b.sql.WriteByte(')')
}

type windowExpr struct {
	expr   Expr
	window Window
}

func (e *windowExpr) buildExpr(b *compiler) {
	b.expression(e.expr)
	b.window(e.window)
}

// Over applies a window definition to a window-capable expression. With no
// argument it emits the valid empty window specification OVER ().
func (e Expr) Over(windows ...Window) Expr {
	if err := e.validate(false); err != nil {
		return Expr{err: err}
	}
	if len(windows) > 1 {
		return Expr{err: fmt.Errorf("%w: OVER accepts at most one window", ormerr.ErrInvalidExpression)}
	}
	if e.window {
		return Expr{err: fmt.Errorf("%w: nested window expression", ormerr.ErrUnsupportedClause)}
	}
	if e.windowCapable {
		if _, ok := e.node.(*windowFunction); !ok {
			return Expr{err: fmt.Errorf("%w: window function must be applied directly with OVER", ormerr.ErrUnsupportedClause)}
		}
	}
	window := Window{}
	if len(windows) == 1 {
		window = windows[0]
	}
	if err := window.validate(); err != nil {
		return Expr{err: err}
	}
	return Expr{node: &windowExpr{expr: e, window: window}, aggregate: e.aggregate, window: true}
}

func RowNumber() Expr { return Expr{node: &windowFunction{name: "ROW_NUMBER"}, windowCapable: true} }
func Rank() Expr      { return Expr{node: &windowFunction{name: "RANK"}, windowCapable: true} }
func DenseRank() Expr { return Expr{node: &windowFunction{name: "DENSE_RANK"}, windowCapable: true} }

func Lag(value any, offset ...int) Expr  { return makeOffsetWindow("LAG", value, offset) }
func Lead(value any, offset ...int) Expr { return makeOffsetWindow("LEAD", value, offset) }

func makeOffsetWindow(name string, value any, offsets []int) Expr {
	if len(offsets) > 1 {
		return Expr{err: fmt.Errorf("%w: %s accepts at most one offset", ormerr.ErrInvalidExpression, name)}
	}
	var arg Expr
	if column, ok := value.(string); ok {
		arg = Col(column)
	} else {
		arg = operand(value)
	}
	if arg.err != nil {
		return arg
	}
	if arg.window {
		return Expr{err: fmt.Errorf("%w: %s cannot contain a window expression", ormerr.ErrUnsupportedClause, name)}
	}
	args := []Expr{arg}
	if len(offsets) == 1 {
		if offsets[0] < 0 {
			return Expr{err: fmt.Errorf("%w: negative %s offset", ormerr.ErrInvalidExpression, name)}
		}
		args = append(args, Val(offsets[0]))
	}
	return Expr{node: &windowFunction{name: name, args: args}, aggregate: arg.aggregate, windowCapable: true}
}
