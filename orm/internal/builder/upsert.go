package builder

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/lanwenhong/lgobase/orm/dialect"
	"github.com/lanwenhong/lgobase/orm/internal/identifier"
	"github.com/lanwenhong/lgobase/orm/internal/ormerr"
)

// IncomingValue references one explicitly supplied insert column on conflict.
type IncomingValue struct{ column string }

// Incoming identifies the proposed value for a DoUpdate assignment.
func Incoming(column string) IncomingValue { return IncomingValue{column} }

// ConflictTarget selects a specific unique key or explicitly opts into all keys.
type ConflictTarget struct {
	q       *Query
	columns []string
	anyKey  bool
}

// OnConflict targets a nonempty list of unique index columns on PostgreSQL.
// MySQL cannot restrict which key triggers the update.
func (q *Query) OnConflict(columns ...string) ConflictTarget {
	return ConflictTarget{q: q.clone(), columns: slices.Clone(columns)}
}

// OnAnyConflict opts into any conflicting unique key. PostgreSQL permits
// this only for DO NOTHING. MySQL may update a row matching any unique key.
func (q *Query) OnAnyConflict() ConflictTarget {
	return ConflictTarget{q: q.clone(), anyKey: true}
}

type conflictAction uint8

const (
	updateConflict conflictAction = iota + 1
	skipConflict
	keepConflict
)

// Upsert is an immutable INSERT with a conflict policy.
type Upsert struct {
	target    ConflictTarget
	action    conflictAction
	updates   map[string]any
	keep      string
	returning []Expr
}

// DoUpdate sets explicit columns to bound values or Incoming references.
func (t ConflictTarget) DoUpdate(values map[string]any) Upsert {
	return Upsert{target: t, action: updateConflict, updates: maps.Clone(values)}
}

// DoNothing skips conflicting rows on PostgreSQL. MySQL has no equivalent.
func (t ConflictTarget) DoNothing() Upsert {
	return Upsert{target: t, action: skipConflict}
}

// KeepExisting uses a MySQL self-assignment and can fire UPDATE triggers.
// Choose an ordinary writable column such as the primary key.
func (t ConflictTarget) KeepExisting(column string) Upsert {
	return Upsert{target: t, action: keepConflict, keep: column}
}

// Returning adds a PostgreSQL RETURNING projection to the upsert.
func (u Upsert) Returning(columns ...string) Upsert {
	n := u
	if len(columns) == 0 {
		n.target.q = u.target.q.clone()
		n.target.q.fail(fmt.Errorf("%w: empty RETURNING", ormerr.ErrInvalidIdentifier))
		return n
	}
	n.returning = make([]Expr, len(columns))
	for i, column := range columns {
		n.returning[i] = Col(column)
		if err := n.returning[i].validate(true); err != nil {
			n.target.q = u.target.q.clone()
			n.target.q.fail(err)
			break
		}
	}
	return n
}

func (u Upsert) ReturningExpr(exprs ...Expr) Upsert {
	n := u
	n.returning = slices.Clone(exprs)
	if len(exprs) == 0 {
		n.target.q = u.target.q.clone()
		n.target.q.fail(fmt.Errorf("%w: empty RETURNING", ormerr.ErrInvalidExpression))
		return n
	}
	for _, expr := range n.returning {
		if err := expr.validate(true); err != nil {
			n.target.q = u.target.q.clone()
			n.target.q.fail(err)
			break
		}
	}
	return n
}

// BuildInsert compiles a single or multi-row upsert.
func (u Upsert) BuildInsert(rows ...map[string]any) (string, []any, error) {
	return u.target.q.buildInsert(rows, &u)
}

// BuildInsertSelect applies the conflict policy to an entire SELECT result.
func (u Upsert) BuildInsertSelect(columns []string, source *Query) (string, []any, error) {
	return u.target.q.buildInsertSelect(columns, source, &u)
}

type conflictPlan struct {
	syntax       dialect.UpsertSyntax
	table, alias string
	assignments  []string
}

func (b *compiler) planConflict(u *Upsert, table string, fromSelect bool) (conflictPlan, error) {
	var p conflictPlan
	d, ok := b.dialect.(dialect.UpsertDialect)
	if !ok {
		return p, fmt.Errorf("%w: %s upsert", ormerr.ErrUnsupportedClause, b.dialect.Name())
	}
	if !u.target.anyKey {
		if err := b.validateColumnList(u.target.columns); err != nil {
			return p, err
		}
	}
	needsAlias := fromSelect
	if u.action == updateConflict {
		fields, err := b.writeColumns(u.updates)
		if err != nil {
			return p, err
		}
		p.assignments = fields
		for _, field := range fields {
			if _, ok := u.updates[field].(IncomingValue); ok {
				needsAlias = true
				break
			}
		}
	}
	if rowAliasDialect, ok := b.dialect.(dialect.UpsertRowAliasDialect); ok && !rowAliasDialect.UpsertRowAliasSupported() {
		needsAlias = false
	}
	syntax, err := d.UpsertSyntax(needsAlias)
	if err != nil {
		return p, err
	}
	p.syntax = syntax
	p.table = table[strings.LastIndexByte(table, '.')+1:]
	switch syntax {
	case dialect.OnConflict:
		if u.action == updateConflict && u.target.anyKey {
			return p, fmt.Errorf("%w: ON CONFLICT DO UPDATE requires a target", ormerr.ErrUnsupportedClause)
		}
		if u.action == keepConflict {
			return p, fmt.Errorf("%w: use DoNothing on PostgreSQL", ormerr.ErrUnsupportedClause)
		}
	case dialect.OnDuplicateKey:
		if !u.target.anyKey {
			return p, fmt.Errorf("%w: MySQL cannot target specific conflict columns", ormerr.ErrUnsupportedClause)
		}
		if u.action == skipConflict {
			return p, fmt.Errorf("%w: MySQL has no DO NOTHING; KeepExisting can fire UPDATE triggers", ormerr.ErrUnsupportedClause)
		}
		if u.action == keepConflict && !identifier.ValidComponent(u.keep) {
			return p, fmt.Errorf("%w: keep column %q", ormerr.ErrInvalidIdentifier, u.keep)
		}
		if needsAlias {
			p.alias = "_orm_new"
			if strings.EqualFold(p.alias, p.table) {
				p.alias += "_row"
			}
		}
	default:
		return p, ormerr.ErrUnsupportedClause
	}
	return p, nil
}

// Restrict incoming references to supplied columns. In particular, a typo
// must not replace existing data with an omitted column's default value.
func (p conflictPlan) validateIncoming(column string, columns []string) error {
	if !identifier.ValidComponent(column) {
		return fmt.Errorf("%w: incoming column %q", ormerr.ErrInvalidIdentifier, column)
	}
	for _, c := range columns {
		if c == column || p.syntax == dialect.OnDuplicateKey && strings.EqualFold(c, column) {
			return nil
		}
	}
	return fmt.Errorf("%w: incoming column %q missing from INSERT", ormerr.ErrInvalidValues, column)
}

func (b *compiler) conflictClause(u *Upsert, p conflictPlan, columns []string) {
	if p.syntax == dialect.OnConflict {
		b.sql.WriteString(" ON CONFLICT")
		if !u.target.anyKey {
			b.sql.WriteByte(' ')
			b.columnList(u.target.columns)
		}
		if u.action == skipConflict {
			b.sql.WriteString(" DO NOTHING")
			return
		}
		b.sql.WriteString(" DO UPDATE SET ")
	} else {
		b.sql.WriteString(" ON DUPLICATE KEY UPDATE ")
		if u.action == keepConflict {
			b.identifier(u.keep, false)
			b.sql.WriteString(" = ")
			b.identifier(p.table+"."+u.keep, false)
			return
		}
	}
	for i, field := range p.assignments {
		if i > 0 {
			b.sql.WriteString(", ")
		}
		b.identifier(field, false)
		b.sql.WriteString(" = ")
		value := u.updates[field]
		if isDefault(value) {
			b.sql.WriteString("DEFAULT")
		} else if ref, ok := value.(IncomingValue); ok {
			if err := p.validateIncoming(ref.column, columns); err != nil {
				b.fail(err)
				return
			}
			if p.syntax == dialect.OnConflict {
				b.sql.WriteString("EXCLUDED.")
					b.identifier(ref.column, false)
			} else if incomingDialect, ok := b.dialect.(dialect.UpsertIncomingDialect); ok {
				b.sql.WriteString(incomingDialect.UpsertIncoming(ref.column))
			} else {
				b.identifier(p.alias, false)
				b.sql.WriteByte('.')
				b.identifier(ref.column, false)
			}
		} else {
			b.sql.WriteString(b.bind(value))
		}
	}
}
