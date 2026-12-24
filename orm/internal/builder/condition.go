package builder

import (
	"fmt"

	"github.com/lanwenhong/lgobase/orm/internal/ormerr"
)

// Condition is an immutable predicate tree. Its zero value is invalid.
type Condition struct {
	node          conditionNode
	aggregate     bool // aggregate in this scope, excluding nested SELECTs
	window        bool // window function in this scope, excluding nested SELECTs
	windowCapable bool
	alwaysFalse   bool // empty IN, possibly propagated through AND/OR
	err           error
}

type conditionNode interface {
	build(b *compiler)
}

type group struct {
	operator string
	children []conditionNode
}

// WHERE and ON cannot contain aggregates from their own SELECT scope.
func filter(conditions []Condition) Condition {
	c := And(conditions...)
	if c.aggregate {
		return Condition{err: fmt.Errorf("%w: aggregate in WHERE or ON", ormerr.ErrUnsupportedClause)}
	}
	if c.window || c.windowCapable {
		return Condition{err: fmt.Errorf("%w: window function in WHERE or ON", ormerr.ErrUnsupportedClause)}
	}
	return c
}

// And combines one or more valid conditions with AND.
func And(conditions ...Condition) Condition { return combine("AND", conditions) }

// Or combines one or more valid conditions with OR and preserves grouping.
func Or(conditions ...Condition) Condition { return combine("OR", conditions) }

type negation struct{ child conditionNode }

// Not negates one predicate or an AND group. Use Not(Or(...)) to negate
// alternatives. Reject empty IN groups that would become unconditional.
func Not(conditions ...Condition) Condition {
	c := And(conditions...)
	if c.err != nil {
		return c
	}
	if c.alwaysFalse {
		return Condition{err: fmt.Errorf("%w: negating an empty IN group would match all rows", ormerr.ErrInvalidCondition)}
	}
	return Condition{node: negation{c.node}, aggregate: c.aggregate, window: c.window, windowCapable: c.windowCapable}
}

func (n negation) build(b *compiler) {
	b.sql.WriteString("NOT ")
	if _, grouped := n.child.(group); grouped {
		n.child.build(b)
		return
	}
	b.sql.WriteByte('(')
	n.child.build(b)
	b.sql.WriteByte(')')
}

func combine(operator string, conditions []Condition) Condition {
	if len(conditions) == 0 {
		return Condition{err: fmt.Errorf("%w: empty %s group", ormerr.ErrInvalidCondition, operator)}
	}
	nodes := make([]conditionNode, len(conditions))
	var aggregate, window, windowCapable bool
	// An empty IN makes an AND group false. In an OR group every
	// alternative must be false for that conclusion to hold.
	alwaysFalse := operator == "OR"
	for i, c := range conditions {
		if c.err != nil {
			return Condition{err: c.err}
		}
		if c.node == nil {
			return Condition{err: fmt.Errorf("%w: zero condition", ormerr.ErrInvalidCondition)}
		}
		nodes[i] = c.node
		aggregate = aggregate || c.aggregate
		window = window || c.window
		windowCapable = windowCapable || c.windowCapable
		if operator == "AND" {
			alwaysFalse = alwaysFalse || c.alwaysFalse
		} else {
			alwaysFalse = alwaysFalse && c.alwaysFalse
		}
	}
	if len(nodes) == 1 {
		return conditions[0]
	}
	return Condition{node: group{operator, nodes}, aggregate: aggregate, window: window, windowCapable: windowCapable, alwaysFalse: alwaysFalse}
}

func (n group) build(b *compiler) {
	b.sql.WriteByte('(')
	for i, child := range n.children {
		if i > 0 {
			b.sql.WriteString(" " + n.operator + " ")
		}
		child.build(b)
	}
	b.sql.WriteByte(')')
}
