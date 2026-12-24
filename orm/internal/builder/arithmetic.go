package builder

// Only the four methods below choose an operator. Values go through operand.
type arithmetic struct {
	left  Expr
	op    byte
	right Expr
}

// Add adds a value, expression or scalar query to e.
func (e Expr) Add(v any) Expr { return e.binary('+', v) }

// Sub subtracts a value, expression or scalar query from e.
func (e Expr) Sub(v any) Expr { return e.binary('-', v) }

// Mul multiplies e by a value, expression or scalar query.
func (e Expr) Mul(v any) Expr { return e.binary('*', v) }

// Div uses SQL division. Numeric types and division by zero follow the database.
func (e Expr) Div(v any) Expr { return e.binary('/', v) }

func (e Expr) binary(op byte, value any) Expr {
	if err := e.validate(false); err != nil {
		return Expr{err: err}
	}
	right := operand(value)
	if right.err != nil {
		return right
	}
	return Expr{node: &arithmetic{e, op, right}, aggregate: e.aggregate || right.aggregate, window: e.window || right.window, windowCapable: e.windowCapable || right.windowCapable}
}

func (a *arithmetic) buildExpr(b *compiler) {
	// Preserve the tree even for subtraction and division nested on the right.
	b.sql.WriteByte('(')
	b.expression(a.left)
	b.sql.WriteByte(' ')
	b.sql.WriteByte(a.op)
	b.sql.WriteByte(' ')
	b.expression(a.right)
	b.sql.WriteByte(')')
}
