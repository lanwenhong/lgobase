package builder

import (
	"fmt"

	"github.com/lanwenhong/lgobase/orm/dialect"
	"github.com/lanwenhong/lgobase/orm/internal/ormerr"
)

// DateUnit is a fixed date arithmetic unit. It is never copied into SQL from
// an arbitrary caller string.
type DateUnit string

const (
	DateYear   DateUnit = "YEAR"
	DateMonth  DateUnit = "MONTH"
	DateDay    DateUnit = "DAY"
	DateHour   DateUnit = "HOUR"
	DateMinute DateUnit = "MINUTE"
	DateSecond DateUnit = "SECOND"
)

type currentDateExpr struct{ keyword string }

func (e currentDateExpr) buildExpr(b *compiler) { b.sql.WriteString(e.keyword) }

// CurrentDate returns the database current date.
func CurrentDate() Expr { return Expr{node: currentDateExpr{keyword: "CURRENT_DATE"}} }

// CurrentTime returns the database current time.
func CurrentTime() Expr { return Expr{node: currentDateExpr{keyword: "CURRENT_TIME"}} }

// CurrentTimestamp returns the database current timestamp.
func CurrentTimestamp() Expr { return Expr{node: currentDateExpr{keyword: "CURRENT_TIMESTAMP"}} }

type dateArithmeticExpr struct {
	value, amount Expr
	unit          DateUnit
	subtract      bool
}

// DateAdd adds a fixed unit and a bound or structured amount to a date/time.
func DateAdd(value, amount any, unit DateUnit) Expr {
	return dateArithmetic(value, amount, unit, false)
}

// DateSub subtracts a fixed unit and a bound or structured amount from a date/time.
func DateSub(value, amount any, unit DateUnit) Expr {
	return dateArithmetic(value, amount, unit, true)
}

func dateArithmetic(value, amount any, unit DateUnit, subtract bool) Expr {
	if !validDateUnit(unit) {
		return invalidFunction("invalid date arithmetic unit")
	}
	v := operand(value)
	if v.err != nil {
		return v
	}
	a := operand(amount)
	if a.err != nil {
		return a
	}
	return Expr{node: dateArithmeticExpr{value: v, amount: a, unit: unit, subtract: subtract}, aggregate: v.aggregate || a.aggregate, window: v.window || a.window, windowCapable: v.windowCapable || a.windowCapable}
}

func validDateUnit(unit DateUnit) bool {
	switch unit {
	case DateYear, DateMonth, DateDay, DateHour, DateMinute, DateSecond:
		return true
	default:
		return false
	}
}

func (e dateArithmeticExpr) buildExpr(b *compiler) {
	d, ok := b.dialect.(dialect.DateDialect)
	if !ok {
		b.fail(fmt.Errorf("%w: date arithmetic is not supported by %s", ormerr.ErrUnsupportedClause, b.dialect.Name()))
		return
	}
	switch d.DateAddSyntax() {
	case dialect.DateAddMySQL:
		if e.subtract {
			b.sql.WriteString("DATE_SUB(")
		} else {
			b.sql.WriteString("DATE_ADD(")
		}
		b.expression(e.value)
		b.sql.WriteString(", INTERVAL ")
		b.expression(e.amount)
		b.sql.WriteByte(' ')
		b.sql.WriteString(string(e.unit))
		b.sql.WriteByte(')')
	case dialect.DateAddPostgres:
		b.sql.WriteByte('(')
		b.expression(e.value)
		if e.subtract {
			b.sql.WriteString(" - (")
		} else {
			b.sql.WriteString(" + (")
		}
		b.expression(e.amount)
		b.sql.WriteString(" * INTERVAL '1 ")
		b.sql.WriteString(string(e.unit))
		b.sql.WriteString("'))")
	default:
		b.fail(fmt.Errorf("%w: invalid date arithmetic syntax", ormerr.ErrUnsupportedClause))
	}
}

func (e Expr) DateAdd(amount any, unit DateUnit) Expr { return DateAdd(e, amount, unit) }
func (e Expr) DateSub(amount any, unit DateUnit) Expr { return DateSub(e, amount, unit) }
