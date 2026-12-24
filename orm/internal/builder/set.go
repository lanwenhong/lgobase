package builder

import (
	"fmt"
	"slices"
	"strings"

	"github.com/lanwenhong/lgobase/orm/dialect"
	"github.com/lanwenhong/lgobase/orm/internal/identifier"
	"github.com/lanwenhong/lgobase/orm/internal/ormerr"
)

// Only the Query methods below select SQL operators. No caller-supplied
// string is interpreted as part of the SQL grammar.
type setOperator string

const (
	opUnion        setOperator = "UNION"
	opUnionAll     setOperator = "UNION ALL"
	opIntersect    setOperator = "INTERSECT"
	opIntersectAll setOperator = "INTERSECT ALL"
	opExcept       setOperator = "EXCEPT"
	opExceptAll    setOperator = "EXCEPT ALL"
)

func (op setOperator) isIntersection() bool {
	return op == opIntersect || op == opIntersectAll
}

func (op setOperator) validate(d dialect.Dialect) error {
	if op != opUnion && op != opUnionAll {
		if v, ok := d.(dialect.IntersectExceptValidator); ok {
			return v.ValidateIntersectExcept()
		}
	}
	return nil
}

// A set node owns snapshots of both operands. Each operand retains its own
// ORDER BY and pagination, independent of the enclosing statement's clauses.
type setOperation struct {
	left, right statement
	op          setOperator
	width       int  // known width from any explicit branch, or zero if unknown
	wildcard    bool // at least one branch has an implicit or explicit wildcard
}

// Union combines the two SELECTs and removes duplicate rows.
func (q *Query) Union(other *Query) *Query {
	return q.combine(other, opUnion)
}

// UnionAll combines the two SELECTs, preserving duplicates. OrderBy, Limit
// and Offset chained afterwards apply to the combined rows. For an outer
// WHERE, JOIN or projection use FromSub on a fresh builder.
func (q *Query) UnionAll(other *Query) *Query {
	return q.combine(other, opUnionAll)
}

// Intersect returns the distinct rows present in both queries.
func (q *Query) Intersect(other *Query) *Query {
	return q.combine(other, opIntersect)
}

// IntersectAll retains the smaller count of each row in the two queries.
func (q *Query) IntersectAll(other *Query) *Query {
	return q.combine(other, opIntersectAll)
}

// Except returns the distinct rows in q that are absent from other.
func (q *Query) Except(other *Query) *Query {
	return q.combine(other, opExcept)
}

// ExceptAll subtracts the count of each row in other from its count in q,
// discarding rows whose remaining count is zero or negative.
func (q *Query) ExceptAll(other *Query) *Query {
	return q.combine(other, opExceptAll)
}

func (q *Query) combine(other *Query, op setOperator) *Query {
	if err := q.validate(); err != nil {
		return &Query{err: err}
	}
	n := &Query{dialect: q.dialect}
	if other == nil {
		n.err = fmt.Errorf("%w: nil %s operand", ormerr.ErrInvalidSubquery, op)
		return n
	}
	if err := other.validate(); err != nil {
		n.err = err
		return n
	}
	if q.dialect.Name() != other.dialect.Name() {
		n.err = fmt.Errorf("%w: %s operands use %q and %q", ormerr.ErrInvalidDialect, op, q.dialect.Name(), other.dialect.Name())
		return n
	}
	if err := op.validate(q.dialect); err != nil {
		n.err = err
		return n
	}
	left, lw := q.stmt.projectionWidth()
	right, rw := other.stmt.projectionWidth()
	if left != 0 && right != 0 && left != right {
		n.err = fmt.Errorf("%w: %s column counts differ (%d and %d)", ormerr.ErrInvalidSubquery, op, left, right)
		return n
	}
	leftStatement := q.stmt
	rightStatement := other.stmt
	ctes := append(slices.Clone(q.stmt.ctes), other.stmt.ctes...)
	seenCTE := make(map[string]struct{}, len(ctes))
	for _, c := range ctes {
		if _, exists := seenCTE[c.name]; exists {
			n.err = fmt.Errorf("%w: duplicate CTE name %q across set operands", ormerr.ErrInvalidIdentifier, c.name)
			return n
		}
		seenCTE[c.name] = struct{}{}
	}
	leftStatement.ctes = nil
	rightStatement.ctes = nil
	n.stmt.set = &setOperation{
		left: leftStatement, right: rightStatement, op: op,
		width: max(left, right), wildcard: lw || rw,
	}
	n.stmt.ctes = ctes
	return n
}

// Even when one branch contains *, retain the arity constraint imposed by
// the other branches so a later explicit mismatch is still caught.
func (s *statement) projectionWidth() (width int, wildcard bool) {
	if s.set != nil {
		return s.set.width, s.set.wildcard
	}
	for _, e := range s.columns {
		if e.wildcard() {
			return 0, true
		}
	}
	return len(s.columns), len(s.columns) == 0
}

func (s *statement) validateSet() error {
	if s.lock.enabled() || (s.set != nil && s.set.hasLocking()) {
		return fmt.Errorf("%w: row locking cannot be combined with set operations", ormerr.ErrUnsupportedClause)
	}
	if s.table != "" || s.sub != nil || s.alias != "" || len(s.columns) > 0 || s.distinct || len(s.distinctOn) > 0 ||
		len(s.joins) > 0 || s.effectiveWhere().node != nil || len(s.groups) > 0 || len(s.groupingSets) > 0 || len(s.cube) > 0 || s.having.node != nil || s.globalWrite {
		return fmt.Errorf("%w: apply SELECT clauses to a set result via FromSub", ormerr.ErrUnsupportedClause)
	}
	for _, order := range s.orders {
		e := order.expr
		if !identifier.ValidComponent(e.column) {
			return fmt.Errorf("%w: set ORDER BY requires an unqualified output name", ormerr.ErrUnsupportedClause)
		}
		if !s.set.hasOutput(e.column) {
			return fmt.Errorf("%w: %q is not a set output column", ormerr.ErrInvalidIdentifier, e.column)
		}
	}
	return nil
}

func (set *setOperation) hasLocking() bool {
	if set == nil {
		return false
	}
	return set.left.hasLocking() || set.right.hasLocking()
}

// The leftmost SELECT determines output names. Wildcards require schema
// information, so only enforce the identifier syntax in that case.
func (set *setOperation) hasOutput(name string) bool {
	first := &set.left
	for first.set != nil {
		first = &first.set.left
	}
	for _, e := range first.columns {
		if e.wildcard() || e.alias == name {
			return true
		}
		if e.alias == "" && e.column != "" {
			column := e.column[strings.LastIndexByte(e.column, '.')+1:]
			if column == name {
				return true
			}
		}
	}
	return len(first.columns) == 0
}

// MySQL checks the entire IN operand, including paginated set branches.
// Stop at simple SELECTs: derived tables introduce their own query scope.
func (s *statement) validateInPagination(v dialect.InPaginationValidator) error {
	if err := v.ValidateInPagination(s.page); err != nil {
		return err
	}
	if s.set == nil {
		return nil
	}
	if err := s.set.left.validateInPagination(v); err != nil {
		return err
	}
	return s.set.right.validateInPagination(v)
}

func (b *compiler) setStatement(set *setOperation) {
	// An outer query may target an older server than an embedded query
	// even though both dialects have the same name.
	if err := set.op.validate(b.dialect); err != nil {
		b.fail(err)
		return
	}

	// INTERSECT binds more tightly than UNION and EXCEPT. Preserve the
	// caller's left subtree when the database would otherwise regroup it.
	left := set.left.set
	groupLeft := left != nil && set.op.isIntersection() && !left.op.isIntersection()
	b.setBranch(&set.left, groupLeft)
	b.sql.WriteByte(' ')
	b.sql.WriteString(string(set.op))
	b.sql.WriteByte(' ')
	// Right-nested operands must stay grouped, especially for subtraction.
	b.setBranch(&set.right, set.right.set != nil)
}

func (b *compiler) setBranch(s *statement, grouped bool) {
	wrap := grouped || len(s.orders) > 0 || s.page.HasLimit || s.page.HasOffset || s.page.HasFetch
	if wrap {
		b.sql.WriteByte('(')
	}
	b.selectStatement(s)
	if wrap {
		b.sql.WriteByte(')')
	}
}
