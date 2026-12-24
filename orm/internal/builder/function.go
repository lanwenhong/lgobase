package builder

import (
	"fmt"
	"strconv"

	"github.com/lanwenhong/lgobase/orm/dialect"
	"github.com/lanwenhong/lgobase/orm/internal/ormerr"
)

// CastType is a portable target, never a caller-provided SQL fragment.
type CastType string

const (
	CastText     CastType = "text"
	CastInt64    CastType = "int64"
	CastDate     CastType = "date"
	CastDateTime CastType = "datetime"
	CastDecimal  CastType = "decimal"
)

type castExpr struct {
	value            Expr
	target           CastType
	precision, scale int
}

// Cast converts a value, expression or scalar subquery. Only CastDecimal
// takes size arguments, both of which are mandatory.
func Cast(value any, target CastType, size ...int) Expr {
	c := castExpr{value: operand(value), target: target}
	if c.value.err != nil {
		return c.value
	}
	switch target {
	case CastText, CastInt64, CastDate, CastDateTime:
		if len(size) != 0 {
			return invalidFunction("CAST size is only valid for decimal")
		}
	case CastDecimal:
		// MySQL's DECIMAL limits are also supported by PostgreSQL NUMERIC.
		if len(size) != 2 || size[0] < 1 || size[0] > 65 || size[1] < 0 || size[1] > 30 || size[1] > size[0] {
			return invalidFunction("CAST decimal requires precision 1..65 and scale 0..min(precision,30)")
		}
		c.precision, c.scale = size[0], size[1]
	default:
		return invalidFunction("unknown CAST target")
	}
	return Expr{node: &c, aggregate: c.value.aggregate, window: c.value.window, windowCapable: c.value.windowCapable}
}

func (c *castExpr) buildExpr(b *compiler) {
	syntax, ok := b.functionSyntax()
	if !ok {
		return
	}
	var name string
	switch c.target {
	case CastText:
		name = syntax.TextType
	case CastInt64:
		name = syntax.Int64Type
	case CastDate:
		name = "DATE"
	case CastDateTime:
		name = syntax.DateTimeType
	case CastDecimal:
		// Type modifiers are grammar, not bind positions. Both integers were range-checked.
		name = "DECIMAL(" + strconv.Itoa(c.precision) + ", " + strconv.Itoa(c.scale) + ")"
	}
	b.cast(c.value, name)
}

func (b *compiler) cast(e Expr, name string) {
	if name == "" {
		b.fail(fmt.Errorf("%w: missing CAST type", ormerr.ErrUnsupportedClause))
		return
	}
	b.sql.WriteString("CAST(")
	b.expression(e)
	b.sql.WriteString(" AS " + name + ")")
}

func (b *compiler) functionSyntax() (dialect.FunctionSyntax, bool) {
	d, ok := b.dialect.(dialect.FunctionDialect)
	if !ok {
		b.fail(fmt.Errorf("%w: %s lacks function syntax", ormerr.ErrUnsupportedClause, b.dialect.Name()))
		return dialect.FunctionSyntax{}, false
	}
	return d.FunctionSyntax(), true
}

type functionExpr struct {
	name string
	args []Expr
}

func invalidFunction(reason string) Expr {
	return Expr{err: fmt.Errorf("%w: %s", ormerr.ErrInvalidExpression, reason)}
}

// Only the constructors below select SQL names. Normalize each operand now
// to snapshot subqueries and detach caller-owned variadic slices.
func function(name string, values ...any) Expr {
	if len(values) == 0 {
		return invalidFunction(name + " requires at least one argument")
	}
	f := &functionExpr{name: name, args: make([]Expr, len(values))}
	var aggregate, window bool
	for i, v := range values {
		arg := operand(v)
		if arg.err != nil {
			return arg
		}
		f.args[i] = arg
		aggregate = aggregate || arg.aggregate
		window = window || arg.window
	}
	var windowCapable bool
	for _, arg := range f.args {
		windowCapable = windowCapable || arg.windowCapable
	}
	return Expr{node: f, aggregate: aggregate, window: window, windowCapable: windowCapable}
}

// Coalesce returns the first non-NULL argument.
func Coalesce(values ...any) Expr { return function("COALESCE", values...) }

// NullIf returns NULL if its operands compare equal.
func NullIf(value, other any) Expr { return function("NULLIF", value, other) }

// Concat returns NULL if any argument is NULL on either built-in dialect.
func Concat(values ...any) Expr { return function("CONCAT", values...) }

// Abs returns the absolute value.
func Abs(value any) Expr { return function("ABS", value) }

// Round optionally binds a signed number of decimal places.
func Round(value any, places ...int) Expr {
	switch len(places) {
	case 0:
		return function("ROUND", value)
	case 1:
		if places[0] < -1<<31 || places[0] > 1<<31-1 {
			return invalidFunction("ROUND places must fit a signed 32-bit integer")
		}
		return function("ROUND", value, places[0])
	default:
		return invalidFunction("ROUND accepts at most one scale")
	}
}

func (f *functionExpr) buildExpr(b *compiler) {
	var syntax dialect.FunctionSyntax
	if f.name == "CONCAT" || f.name == "ROUND" {
		var ok bool
		syntax, ok = b.functionSyntax()
		if !ok {
			return
		}
	}
	if f.name == "CONCAT" && syntax.ConcatWithPipes {
		// PostgreSQL's native CONCAT skips NULL. Cast each operand once to
		// resolve untyped parameters and force the strict text operator.
		b.sql.WriteByte('(')
		for i, arg := range f.args {
			if i > 0 {
				b.sql.WriteString(" || ")
			}
			b.cast(arg, syntax.TextType)
		}
		b.sql.WriteByte(')')
		return
	}
	b.sql.WriteString(f.name + "(")
	for i, arg := range f.args {
		if i > 0 {
			b.sql.WriteString(", ")
		}
		if i == 0 && f.name == "ROUND" && syntax.RoundAsNumeric {
			b.cast(arg, "NUMERIC")
		} else {
			b.expression(arg)
		}
	}
	b.sql.WriteByte(')')
}

// Cast converts e to the requested target type.
func (e Expr) Cast(target CastType, size ...int) Expr { return Cast(e, target, size...) }

// Coalesce returns e or the first non-NULL fallback.
func (e Expr) Coalesce(fallbacks ...any) Expr { return Coalesce(append([]any{e}, fallbacks...)...) }

// NullIf returns NULL when e equals other.
func (e Expr) NullIf(other any) Expr { return NullIf(e, other) }

// Concat appends the given values to e, propagating NULL.
func (e Expr) Concat(values ...any) Expr { return Concat(append([]any{e}, values...)...) }

// Round rounds e to whole units or to the specified decimal places.
func (e Expr) Round(places ...int) Expr { return Round(e, places...) }

// Abs returns the absolute value of e.
func (e Expr) Abs() Expr { return Abs(e) }
