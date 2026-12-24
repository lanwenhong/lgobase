package builder

import (
	"fmt"
	"slices"

	"github.com/lanwenhong/lgobase/orm/internal/ormerr"
)

// CaseBuilder builds an immutable CASE expression. Call End before using it.
type CaseBuilder struct {
	expr          caseExpr
	pending       *Expr // WHEN awaiting THEN
	aggregate     bool
	window        bool
	windowCapable bool
	err           error
}

type caseExpr struct {
	subject  *Expr // nil for searched CASE
	branches []caseBranch
	fallback *Expr // nil means no ELSE, distinct from ELSE with a bound nil
}

type caseBranch struct {
	when, then Expr
}

// Case starts a searched CASE, or a simple CASE if a subject is provided.
func Case(subject ...Expr) CaseBuilder {
	var c CaseBuilder
	switch len(subject) {
	case 0:
	case 1:
		e := operand(subject[0])
		c.expr.subject = &e
		c.aggregate, c.window, c.windowCapable, c.err = e.aggregate, e.window, e.windowCapable, e.err
	default:
		c.err = fmt.Errorf("%w: CASE accepts at most one subject", ormerr.ErrInvalidCondition)
	}
	return c
}

// A predicate is only an expression inside a searched CASE's WHEN clause.
type casePredicate struct{ node conditionNode }

func (p casePredicate) buildExpr(b *compiler) { p.node.build(b) }

// When takes a Condition for a searched CASE, or a value, expression or
// scalar query to compare with the subject of a simple CASE.
func (c CaseBuilder) When(test any) CaseBuilder {
	if c.err != nil {
		return c
	}
	if c.pending != nil || c.expr.fallback != nil {
		c.err = fmt.Errorf("%w: unexpected WHEN", ormerr.ErrInvalidCondition)
		return c
	}
	var e Expr
	if c.expr.subject != nil {
		e = operand(test)
	} else {
		cond, ok := test.(Condition)
		if cond.err != nil {
			c.err = cond.err
			return c
		}
		if !ok || cond.node == nil {
			c.err = fmt.Errorf("%w: searched CASE requires a WHEN condition", ormerr.ErrInvalidCondition)
			return c
		}
		e = Expr{node: casePredicate{cond.node}, aggregate: cond.aggregate, window: cond.window, windowCapable: cond.windowCapable}
	}
	c.pending = &e
	c.aggregate = c.aggregate || e.aggregate
	c.window = c.window || e.window
	c.windowCapable = c.windowCapable || e.windowCapable
	c.err = e.err
	return c
}

// Then supplies the result for the preceding When.
func (c CaseBuilder) Then(value any) CaseBuilder {
	if c.err != nil {
		return c
	}
	if c.pending == nil {
		c.err = fmt.Errorf("%w: THEN requires a preceding WHEN", ormerr.ErrInvalidCondition)
		return c
	}
	result := operand(value)
	if result.err != nil {
		c.err = result.err
		return c
	}
	// A sibling chain may still reference the previous branches.
	c.expr.branches = append(slices.Clip(c.expr.branches), caseBranch{*c.pending, result})
	c.pending = nil
	c.aggregate = c.aggregate || result.aggregate
	c.window = c.window || result.window
	c.windowCapable = c.windowCapable || result.windowCapable
	return c
}

// Else supplies the optional result when no branch matches.
func (c CaseBuilder) Else(value any) CaseBuilder {
	if c.err != nil {
		return c
	}
	if len(c.expr.branches) == 0 || c.pending != nil || c.expr.fallback != nil {
		c.err = fmt.Errorf("%w: unexpected ELSE", ormerr.ErrInvalidCondition)
		return c
	}
	e := operand(value)
	c.expr.fallback = &e
	c.aggregate = c.aggregate || e.aggregate
	c.window = c.window || e.window
	c.windowCapable = c.windowCapable || e.windowCapable
	c.err = e.err
	return c
}

// End returns the completed CASE. An unmatched CASE without ELSE yields NULL.
func (c CaseBuilder) End() Expr {
	if c.err != nil {
		return Expr{err: c.err}
	}
	if c.pending != nil || len(c.expr.branches) == 0 {
		return Expr{err: fmt.Errorf("%w: CASE requires complete WHEN/THEN pairs", ormerr.ErrInvalidCondition)}
	}
	return Expr{node: &c.expr, aggregate: c.aggregate, window: c.window, windowCapable: c.windowCapable}
}

func (e *caseExpr) buildExpr(b *compiler) {
	b.sql.WriteString("CASE")
	if e.subject != nil {
		b.sql.WriteByte(' ')
		b.expression(*e.subject)
	}
	for _, branch := range e.branches {
		b.sql.WriteString(" WHEN ")
		b.expression(branch.when)
		b.sql.WriteString(" THEN ")
		b.expression(branch.then)
	}
	if e.fallback != nil {
		b.sql.WriteString(" ELSE ")
		b.expression(*e.fallback)
	}
	b.sql.WriteString(" END")
}
