package builder

import (
	"fmt"
	"slices"

	"github.com/lanwenhong/lgobase/orm/dialect"
	"github.com/lanwenhong/lgobase/orm/internal/identifier"
	"github.com/lanwenhong/lgobase/orm/internal/ormerr"
)

const crossJoin = "CROSS JOIN"

const fullOuterJoin = "FULL OUTER JOIN"

type join struct {
	kind   string
	source source
	on     Condition
	using  []string
}

// Join adds an INNER JOIN. Pass a table name (alias may be "") or a *Query
// with a required alias. Supply ON conditions here, via On, or both.
// Alternatively, call Using to match columns with the same name.
func (q *Query) Join(table any, alias string, on ...Condition) *Query {
	return q.join("INNER JOIN", table, alias, on)
}

// InnerJoin is the explicit spelling of Join.
func (q *Query) InnerJoin(table any, alias string, on ...Condition) *Query {
	return q.Join(table, alias, on...)
}

// LeftJoin adds a LEFT JOIN using the same source and condition rules as Join.
func (q *Query) LeftJoin(table any, alias string, on ...Condition) *Query {
	return q.join("LEFT JOIN", table, alias, on)
}

// RightJoin adds a RIGHT JOIN using the same source and condition rules as Join.
func (q *Query) RightJoin(table any, alias string, on ...Condition) *Query {
	return q.join("RIGHT JOIN", table, alias, on)
}

// FullOuterJoin adds a PostgreSQL FULL OUTER JOIN. MySQL rejects it during
// Build because it has no equivalent native syntax.
func (q *Query) FullOuterJoin(table any, alias string, on ...Condition) *Query {
	return q.join("FULL OUTER JOIN", table, alias, on)
}

// FullJoin is an alias for FullOuterJoin.
func (q *Query) FullJoin(table any, alias string, on ...Condition) *Query {
	return q.FullOuterJoin(table, alias, on...)
}

// JoinLateral adds an INNER JOIN LATERAL derived query.
func (q *Query) JoinLateral(sub *Query, alias string, on ...Condition) *Query {
	return q.joinLateral("INNER JOIN", sub, alias, on)
}

// LeftJoinLateral adds a LEFT JOIN LATERAL derived query.
func (q *Query) LeftJoinLateral(sub *Query, alias string, on ...Condition) *Query {
	return q.joinLateral("LEFT JOIN", sub, alias, on)
}

// RightJoinLateral adds a RIGHT JOIN LATERAL derived query.
func (q *Query) RightJoinLateral(sub *Query, alias string, on ...Condition) *Query {
	return q.joinLateral("RIGHT JOIN", sub, alias, on)
}

// CrossJoinLateral adds a CROSS JOIN LATERAL derived query without ON.
func (q *Query) CrossJoinLateral(sub *Query, alias string) *Query {
	return q.joinLateral(crossJoin, sub, alias, nil)
}

// CrossJoin adds a Cartesian product without ON or USING.
func (q *Query) CrossJoin(table any, alias string) *Query {
	return q.join(crossJoin, table, alias, nil)
}

// UpdateFrom adds an INNER association source for UPDATE. PostgreSQL renders
// it as UPDATE ... FROM, while MySQL renders a joined UPDATE.
func (q *Query) UpdateFrom(table any, alias string, on ...Condition) *Query {
	return q.associationJoin(false, table, alias, on)
}

// JoinUpdate is an alias for UpdateFrom.
func (q *Query) JoinUpdate(table any, alias string, on ...Condition) *Query {
	return q.UpdateFrom(table, alias, on...)
}

// DeleteUsing adds an INNER association source for DELETE. PostgreSQL renders
// it as DELETE ... USING, while MySQL renders a multi-table delete target.
func (q *Query) DeleteUsing(table any, alias string, on ...Condition) *Query {
	return q.associationJoin(true, table, alias, on)
}

// JoinDelete is an alias for DeleteUsing.
func (q *Query) JoinDelete(table any, alias string, on ...Condition) *Query {
	return q.DeleteUsing(table, alias, on...)
}

// On appends conditions to the most recent JOIN. Inline conditions and
// repeated On calls are combined with AND. On and Using are mutually exclusive.
func (q *Query) On(conditions ...Condition) *Query {
	n := q.clone()
	j := n.editLastJoin("ON")
	if j == nil {
		return n
	}
	if len(j.using) > 0 {
		n.fail(fmt.Errorf("%w: ON after USING", ormerr.ErrUnsupportedClause))
		return n
	}
	n.addCondition(&j.on, filter(conditions))
	return n
}

// Using matches same-named columns on the most recent JOIN. Repeated calls
// append distinct, unqualified column names to one USING clause.
func (q *Query) Using(columns ...string) *Query {
	n := q.clone()
	j := n.editLastJoin("USING")
	if j == nil {
		return n
	}
	if j.on.node != nil {
		n.fail(fmt.Errorf("%w: USING after ON", ormerr.ErrUnsupportedClause))
		return n
	}
	if len(columns) == 0 {
		n.fail(fmt.Errorf("%w: empty USING", ormerr.ErrInvalidCondition))
		return n
	}
	names := slices.Concat(j.using, columns)
	seen := make(map[string]struct{}, len(names))
	for _, column := range names {
		if !identifier.ValidComponent(column) {
			n.fail(fmt.Errorf("%w: USING column %q", ormerr.ErrInvalidIdentifier, column))
			return n
		}
		if _, ok := seen[column]; ok {
			n.fail(fmt.Errorf("%w: duplicate USING column %q", ormerr.ErrInvalidCondition, column))
			return n
		}
		seen[column] = struct{}{}
	}
	j.using = names
	return n
}

// Called on a clone. Detach the join slice before editing the last entry.
// Nested column lists and condition trees are replaced, never mutated.
func (q *Query) editLastJoin(clause string) *join {
	last := len(q.stmt.joins) - 1
	if last < 0 || q.stmt.joins[last].kind == crossJoin {
		q.fail(fmt.Errorf("%w: %s requires a join that accepts ON or USING", ormerr.ErrUnsupportedClause, clause))
		return nil
	}
	q.stmt.joins = slices.Clone(q.stmt.joins)
	return &q.stmt.joins[last]
}

func (q *Query) join(kind string, table any, alias string, on []Condition) *Query {
	n := q.clone()
	s := source{alias: alias}
	switch t := table.(type) {
	case string:
		if err := identifier.Validate(t, false); err != nil {
			n.fail(err)
		}
		s.table = t
	case *Query:
		sub, err := snapshot(t, 0)
		if err != nil {
			n.fail(err)
		}
		s.sub = sub
	default:
		n.fail(fmt.Errorf("%w: expected table name or query", ormerr.ErrInvalidIdentifier))
	}
	if (s.sub != nil || alias != "") && !identifier.ValidComponent(alias) {
		n.fail(fmt.Errorf("%w: join alias %q", ormerr.ErrInvalidIdentifier, alias))
	}
	j := join{kind: kind, source: s}
	if len(on) > 0 {
		n.addCondition(&j.on, filter(on))
	}
	n.stmt.joins = append(slices.Clone(n.stmt.joins), j)
	return n
}

func (q *Query) associationJoin(deleteUsing bool, table any, alias string, on []Condition) *Query {
	n := q.clone()
	if len(on) == 0 {
		n.fail(fmt.Errorf("%w: association join requires ON conditions", ormerr.ErrInvalidCondition))
	}
	s := source{alias: alias}
	switch t := table.(type) {
	case string:
		if err := identifier.Validate(t, false); err != nil {
			n.fail(err)
		}
		s.table = t
	case *Query:
		sub, err := snapshot(t, 0)
		if err != nil {
			n.fail(err)
		}
		s.sub = sub
	default:
		n.fail(fmt.Errorf("%w: expected table name or query", ormerr.ErrInvalidIdentifier))
	}
	if (s.sub != nil || alias != "") && !identifier.ValidComponent(alias) {
		n.fail(fmt.Errorf("%w: association alias %q", ormerr.ErrInvalidIdentifier, alias))
	}
	j := join{kind: "INNER JOIN", source: s}
	if len(on) > 0 {
		n.addCondition(&j.on, filter(on))
	}
	if deleteUsing {
		n.stmt.deleteJoins = append(slices.Clone(n.stmt.deleteJoins), j)
	} else {
		n.stmt.updateJoins = append(slices.Clone(n.stmt.updateJoins), j)
	}
	return n
}

func (q *Query) joinLateral(kind string, sub *Query, alias string, on []Condition) *Query {
	n := q.clone()
	if sub == nil {
		n.fail(fmt.Errorf("%w: nil LATERAL source", ormerr.ErrInvalidSubquery))
	}
	snapshot, err := snapshot(sub, 0)
	if err != nil {
		n.fail(err)
	}
	if !identifier.ValidComponent(alias) {
		n.fail(fmt.Errorf("%w: lateral join alias %q", ormerr.ErrInvalidIdentifier, alias))
	}
	j := join{kind: kind, source: source{sub: snapshot, alias: alias, lateral: true}}
	if len(on) > 0 {
		n.addCondition(&j.on, filter(on))
	}
	n.stmt.joins = append(slices.Clone(n.stmt.joins), j)
	return n
}

func (q *Query) validateJoinFeatures() error {
	if q.stmt.source.lateral {
		if err := validateLateralDialect(q.dialect); err != nil {
			return err
		}
	}
	for _, j := range q.stmt.joins {
		if j.source.lateral {
			if err := validateLateralDialect(q.dialect); err != nil {
				return err
			}
		}
		if j.kind == fullOuterJoin {
			v, ok := q.dialect.(dialect.FullOuterJoinDialect)
			if !ok {
				return fmt.Errorf("%w: FULL OUTER JOIN is not supported by %s", ormerr.ErrUnsupportedClause, q.dialect.Name())
			}
			if err := v.ValidateFullOuterJoin(); err != nil {
				return err
			}
		}
	}
	return nil
}

func validateLateralDialect(d dialect.Dialect) error {
	v, ok := d.(dialect.LateralDialect)
	if !ok {
		return fmt.Errorf("%w: LATERAL is not supported by %s", ormerr.ErrUnsupportedClause, d.Name())
	}
	return v.ValidateLateral()
}
