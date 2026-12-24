package builder

import (
	"fmt"
	"slices"

	"github.com/lanwenhong/lgobase/orm/dialect"
	"github.com/lanwenhong/lgobase/orm/internal/identifier"
	"github.com/lanwenhong/lgobase/orm/internal/ormerr"
)

type indexHint struct {
	kind    dialect.IndexHintKind
	indexes []string
}

type source struct {
	table, alias  string
	sub           *Query
	lateral       bool
	tableExplicit bool
	hints         []indexHint
	systemTime    *dialect.SystemTimeClause
}

// Snapshot the query value so even reassigning the caller's *q cannot change a
// previously embedded statement. Query methods already copy modified slices.
// A positive width requires that many explicit columns in every SELECT.
func snapshot(q *Query, width int) (*Query, error) {
	if q == nil {
		return nil, fmt.Errorf("%w: nil query", ormerr.ErrInvalidSubquery)
	}
	if err := q.validate(); err != nil {
		return nil, err
	}
	if len(q.stmt.updateJoins) > 0 || len(q.stmt.deleteJoins) > 0 {
		return nil, fmt.Errorf("%w: joined write cannot be used as a subquery", ormerr.ErrUnsupportedClause)
	}
	if width > 0 {
		if got, wildcard := q.stmt.projectionWidth(); got != width || wildcard {
			return nil, fmt.Errorf("%w: expected explicit projection of width %d in each SELECT", ormerr.ErrInvalidSubquery, width)
		}
	}
	return q.clone(), nil
}

// FromSub replaces the FROM table with a derived table. An alias is required.
func (q *Query) FromSub(sub *Query, alias string) *Query {
	n := q.As(alias)
	s, err := snapshot(sub, 0)
	if err != nil {
		n.fail(err)
	}
	n.stmt.source = source{sub: s, alias: alias}
	return n
}

// FromLateral replaces the FROM source with a LATERAL derived table.
// Correlated references in the subquery are still validated identifiers.
func (q *Query) FromLateral(sub *Query, alias string) *Query {
	n := q.As(alias)
	s, err := snapshot(sub, 0)
	if err != nil {
		n.fail(err)
	}
	n.stmt.source = source{sub: s, alias: alias, lateral: true}
	return n
}

func (b *compiler) source(s source) {
	if s.sub != nil {
		if s.lateral {
			b.sql.WriteString("LATERAL ")
		}
		b.subquery(s.sub)
	} else {
		b.identifier(s.table, false)
		if s.systemTime != nil {
			d, ok := b.dialect.(dialect.SystemVersionedDialect)
			if !ok {
				b.fail(fmt.Errorf("%w: system-versioned tables are not supported by %s", ormerr.ErrUnsupportedClause, b.dialect.Name()))
				return
			}
			clause, err := d.BuildSystemTime(*s.systemTime, b.bind)
			if err != nil {
				b.fail(err)
				return
			}
			b.sql.WriteString(clause)
		}
	}
	if s.alias != "" {
		b.sql.WriteString(" AS ")
		b.identifier(s.alias, false)
	}
	for _, hint := range s.hints {
		if s.sub != nil {
			b.fail(fmt.Errorf("%w: index hints require a base table source", ormerr.ErrUnsupportedClause))
			return
		}
		d, ok := b.dialect.(dialect.IndexHintDialect)
		if !ok {
			b.fail(fmt.Errorf("%w: index hints are not supported by %s", ormerr.ErrUnsupportedClause, b.dialect.Name()))
			return
		}
		text, err := d.BuildIndexHint(hint.kind, hint.indexes)
		if err != nil {
			b.fail(err)
			return
		}
		b.sql.WriteByte(' ')
		b.sql.WriteString(text)
	}
}

func (q *Query) systemTime(clause dialect.SystemTimeClause) *Query {
	n := q.clone()
	if n.stmt.sub != nil {
		n.fail(fmt.Errorf("%w: system time requires a base table source", ormerr.ErrUnsupportedClause))
		return n
	}
	n.stmt.systemTime = &clause
	return n
}

// ForSystemTimeAsOf selects the row version visible at one bound timestamp.
func (q *Query) ForSystemTimeAsOf(value any) *Query {
	return q.systemTime(dialect.SystemTimeClause{Kind: dialect.SystemTimeAsOf, From: value})
}

// ForSystemTimeBetween selects versions whose validity overlaps the interval.
func (q *Query) ForSystemTimeBetween(from, to any) *Query {
	return q.systemTime(dialect.SystemTimeClause{Kind: dialect.SystemTimeBetween, From: from, To: to})
}

// ForSystemTimeFromTo selects versions in the half-open system-time interval.
func (q *Query) ForSystemTimeFromTo(from, to any) *Query {
	return q.systemTime(dialect.SystemTimeClause{Kind: dialect.SystemTimeFromTo, From: from, To: to})
}

// ForSystemTimeAll includes current and historical versions.
func (q *Query) ForSystemTimeAll() *Query {
	return q.systemTime(dialect.SystemTimeClause{Kind: dialect.SystemTimeAll})
}

func (q *Query) indexHint(kind dialect.IndexHintKind, indexes []string) *Query {
	n := q.clone()
	if len(indexes) == 0 {
		n.fail(fmt.Errorf("%w: empty index hint", ormerr.ErrInvalidIdentifier))
		return n
	}
	if n.stmt.sub != nil {
		n.fail(fmt.Errorf("%w: index hints require a base table source", ormerr.ErrUnsupportedClause))
		return n
	}
	owned := make([]string, len(indexes))
	for i, index := range indexes {
		if !identifier.ValidComponent(index) {
			n.fail(fmt.Errorf("%w: index %q", ormerr.ErrInvalidIdentifier, index))
			return n
		}
		owned[i] = index
	}
	n.stmt.hints = append(slices.Clone(n.stmt.hints), indexHint{kind: kind, indexes: owned})
	return n
}

// UseIndex asks MySQL to prefer the listed indexes for the FROM table.
func (q *Query) UseIndex(indexes ...string) *Query {
	return q.indexHint(dialect.UseIndexHint, indexes)
}

// ForceIndex asks MySQL to require the listed indexes for the FROM table.
func (q *Query) ForceIndex(indexes ...string) *Query {
	return q.indexHint(dialect.ForceIndexHint, indexes)
}

// IgnoreIndex asks MySQL to ignore the listed indexes for the FROM table.
func (q *Query) IgnoreIndex(indexes ...string) *Query {
	return q.indexHint(dialect.IgnoreIndexHint, indexes)
}

// Compile a validated SELECT using the outer dialect, version and bind order.
func (b *compiler) selectSource(q *Query) {
	if q.dialect.Name() != b.dialect.Name() {
		b.fail(fmt.Errorf("%w: subquery dialect %q, expected %q", ormerr.ErrInvalidDialect, q.dialect.Name(), b.dialect.Name()))
		return
	}
	b.withClause(&q.stmt)
	b.selectStatement(&q.stmt)
}

func (b *compiler) subquery(q *Query) {
	b.sql.WriteByte('(')
	b.selectSource(q)
	b.sql.WriteByte(')')
}
