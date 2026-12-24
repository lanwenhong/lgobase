package builder

import (
	"fmt"
	"strconv"

	"github.com/lanwenhong/lgobase/orm/dialect"
	"github.com/lanwenhong/lgobase/orm/internal/ormerr"
)

// BuildSelect compiles SELECT SQL and its ordered arguments without executing it.
func (q *Query) BuildSelect() (string, []any, error) {
	if q != nil && (len(q.stmt.updateJoins) > 0 || len(q.stmt.deleteJoins) > 0) {
		return "", nil, fmt.Errorf("%w: joined write cannot be built as SELECT", ormerr.ErrUnsupportedClause)
	}
	if q != nil && (len(q.stmt.writeOrders) > 0 || q.stmt.writePage.HasLimit || q.stmt.writePage.HasOffset || q.stmt.writePage.HasFetch) {
		return "", nil, fmt.Errorf("%w: write ORDER BY/LIMIT cannot be built as SELECT", ormerr.ErrUnsupportedClause)
	}
	b, err := q.compiler()
	if err != nil {
		return "", nil, err
	}
	b.withClause(&q.stmt)
	b.selectStatement(&q.stmt)
	return b.result()
}

func (b *compiler) selectStatement(s *statement) {
	if s.page.FetchWithTies && (!s.page.HasFetch || len(s.orders) == 0) {
		b.fail(fmt.Errorf("%w: WITH TIES requires FETCH and ORDER BY", ormerr.ErrInvalidPagination))
		return
	}
	if s.page.HasFetch && s.page.HasLimit {
		b.fail(fmt.Errorf("%w: FETCH cannot be combined with LIMIT", ormerr.ErrInvalidPagination))
		return
	}
	if s.set != nil {
		b.setStatement(s.set)
	} else {
		b.simpleSelect(s)
	}
	for i, order := range s.orders {
		if i == 0 {
			b.sql.WriteString(" ORDER BY ")
		} else {
			b.sql.WriteString(", ")
		}
		b.orderBy(s, order)
	}
	page, err := b.dialect.BuildPagination(s.page, b.bind)
	if err != nil {
		b.fail(err)
	}
	b.sql.WriteString(page)
	b.locking(s.lock)
}

func (b *compiler) simpleSelect(s *statement) {
	b.sql.WriteString("SELECT ")
	if s.maxExecutionTime != nil {
		d, ok := b.dialect.(dialect.OptimizerHintDialect)
		if !ok {
			b.fail(fmt.Errorf("%w: optimizer hints are not supported by %s", ormerr.ErrUnsupportedClause, b.dialect.Name()))
			return
		}
		hint, err := d.BuildMaxExecutionTimeHint(*s.maxExecutionTime)
		if err != nil {
			b.fail(err)
			return
		}
		b.sql.WriteString(hint)
		b.sql.WriteByte(' ')
	}
	if len(s.distinctOn) > 0 {
		d, ok := b.dialect.(dialect.DistinctOnDialect)
		if !ok || !d.DistinctOnSupported() {
			b.fail(fmt.Errorf("%w: DISTINCT ON is not supported by %s", ormerr.ErrUnsupportedClause, b.dialect.Name()))
			return
		}
		b.sql.WriteString("DISTINCT ON (")
		for i, expr := range s.distinctOn {
			if i > 0 {
				b.sql.WriteString(", ")
			}
			b.expression(expr)
		}
		b.sql.WriteString(") ")
	} else if s.distinct {
		b.sql.WriteString("DISTINCT ")
	}
	if len(s.columns) == 0 {
		b.sql.WriteByte('*')
	}
	for i, expr := range s.columns {
		if i > 0 {
			b.sql.WriteString(", ")
		}
		b.expression(expr)
	}
	b.sql.WriteString(" FROM ")
	b.source(s.source)
	for _, j := range s.joins {
		b.sql.WriteString(" " + j.kind + " ")
		b.source(j.source)
		if len(j.using) > 0 {
			b.sql.WriteString(" USING ")
			b.columnList(j.using)
		} else {
			b.predicate(" ON ", j.on)
		}
	}
	b.predicate(" WHERE ", s.effectiveWhere())
	b.groupBy(s)
	b.predicate(" HAVING ", s.having)
}

func (b *compiler) groupBy(s *statement) {
	if len(s.groupingSets) > 0 {
		d, ok := b.dialect.(dialect.AdvancedGroupingDialect)
		if !ok || !d.AdvancedGroupingSupported() {
			b.fail(fmt.Errorf("%w: GROUPING SETS is not supported by %s", ormerr.ErrUnsupportedClause, b.dialect.Name()))
			return
		}
		b.sql.WriteString(" GROUP BY GROUPING SETS (")
		for i, set := range s.groupingSets {
			if i > 0 {
				b.sql.WriteString(", ")
			}
			b.sql.WriteByte('(')
			for j, expr := range set {
				if j > 0 {
					b.sql.WriteString(", ")
				}
				b.groupKey(s, expr)
			}
			b.sql.WriteByte(')')
		}
		b.sql.WriteByte(')')
		return
	}
	if len(s.cube) > 0 {
		d, ok := b.dialect.(dialect.AdvancedGroupingDialect)
		if !ok || !d.AdvancedGroupingSupported() {
			b.fail(fmt.Errorf("%w: CUBE is not supported by %s", ormerr.ErrUnsupportedClause, b.dialect.Name()))
			return
		}
		b.sql.WriteString(" GROUP BY CUBE (")
		for i, expr := range s.cube {
			if i > 0 {
				b.sql.WriteString(", ")
			}
			b.groupKey(s, expr)
		}
		b.sql.WriteByte(')')
		return
	}
	if len(s.groups) == 0 {
		return
	}
	b.sql.WriteString(" GROUP BY ")
	if !s.rollup {
		for i, group := range s.groups {
			if i > 0 {
				b.sql.WriteString(", ")
			}
			b.groupKey(s, group)
		}
		return
	}
	d, ok := b.dialect.(dialect.RollupDialect)
	if !ok {
		b.fail(fmt.Errorf("%w: ROLLUP is not supported by %s", ormerr.ErrUnsupportedClause, b.dialect.Name()))
		return
	}
	switch d.RollupSyntax() {
	case dialect.RollupFunction:
		b.sql.WriteString("ROLLUP (")
		for i, group := range s.groups {
			if i > 0 {
				b.sql.WriteString(", ")
			}
			b.groupKey(s, group)
		}
		b.sql.WriteByte(')')
	case dialect.RollupWithRollup:
		for i, group := range s.groups {
			if i > 0 {
				b.sql.WriteString(", ")
			}
			b.groupKey(s, group)
		}
		b.sql.WriteString(" WITH ROLLUP")
	default:
		b.fail(fmt.Errorf("%w: invalid ROLLUP syntax", ormerr.ErrUnsupportedClause))
	}
}

func (b *compiler) orderBy(s *statement, item order) {
	if item.nulls == NullsDefault {
		b.orderExpression(s, item.expr)
		b.sql.WriteString(" " + string(item.direction))
		return
	}
	d, ok := b.dialect.(dialect.NullOrderDialect)
	if !ok {
		b.fail(fmt.Errorf("%w: explicit NULL ordering is not supported by %s", ormerr.ErrUnsupportedClause, b.dialect.Name()))
		return
	}
	switch d.NullOrderSyntax() {
	case dialect.NullOrderNative:
		b.orderExpression(s, item.expr)
		b.sql.WriteString(" " + string(item.direction))
		if item.nulls == NullsFirst {
			b.sql.WriteString(" NULLS FIRST")
		} else {
			b.sql.WriteString(" NULLS LAST")
		}
	case dialect.NullOrderEmulated:
		b.sql.WriteByte('(')
		b.expression(item.expr)
		b.sql.WriteString(" IS NULL) ")
		if item.nulls == NullsFirst {
			b.sql.WriteString("DESC")
		} else {
			b.sql.WriteString("ASC")
		}
		b.sql.WriteString(", ")
		b.orderExpression(s, item.expr)
		b.sql.WriteString(" " + string(item.direction))
	default:
		b.fail(fmt.Errorf("%w: invalid NULL ordering syntax", ormerr.ErrUnsupportedClause))
	}
}

func (b *compiler) orderExpression(s *statement, e Expr) {
	if s.isGroupKey(e) {
		b.groupKey(s, e)
	} else {
		b.expression(e)
	}
}

// Expressions are immutable. Match a shared node, not SQL strings or
// parameter values (which may not even be comparable).
func (s *statement) isGroupKey(e Expr) bool {
	if e.node != nil {
		for _, group := range s.groups {
			if group.node == e.node {
				return true
			}
		}
	}
	return false
}

// Rebinding a projected expression in GROUP BY creates different parameter
// identities. PostgreSQL and MySQL ONLY_FULL_GROUP_BY both reject that form.
// The ordinal is derived solely from the projection, never from caller data.
func (b *compiler) groupKey(s *statement, e Expr) {
	if e.node != nil {
		wildcard := false
		for i, col := range s.columns {
			if col.wildcard() {
				wildcard = true
			}
			if col.node == e.node {
				if wildcard {
					b.fail(fmt.Errorf("%w: GROUP BY projection position unknown after wildcard", ormerr.ErrUnsupportedClause))
					return
				}
				b.sql.WriteString(strconv.Itoa(i + 1))
				return
			}
		}
	}
	b.expression(e)
}
