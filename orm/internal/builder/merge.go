package builder

import (
	"fmt"
	"reflect"
	"slices"

	"github.com/lanwenhong/lgobase/orm/dialect"
	"github.com/lanwenhong/lgobase/orm/internal/identifier"
	"github.com/lanwenhong/lgobase/orm/internal/ormerr"
)

type mergeSource struct {
	table string
	query *Query
	alias string
}

type mergeActionKind uint8

const (
	mergeMatchedUpdate mergeActionKind = iota + 1
	mergeMatchedDelete
	mergeNotMatchedInsert
)

type mergeAction struct {
	kind          mergeActionKind
	assignments   map[string]any
	insertColumns []string
	insertValues  []any
}

// Merge is an immutable PostgreSQL MERGE statement description. Values are
// bound unless represented by explicit Expr values.
type Merge struct {
	dialect     dialect.Dialect
	target      string
	targetAlias string
	source      mergeSource
	on          Condition
	actions     []mergeAction
	err         error
}

// NewMerge creates a MERGE builder without opening a database connection.
func NewMerge(d dialect.Dialect) *Merge {
	m := &Merge{dialect: d}
	if d == nil {
		m.err = ormerr.ErrInvalidDialect
	} else {
		v := reflect.ValueOf(d)
		switch v.Kind() {
		case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
			if v.IsNil() {
				m.err = ormerr.ErrInvalidDialect
			}
		}
	}
	return m
}

func (m *Merge) clone() *Merge {
	if m == nil {
		return &Merge{err: ormerr.ErrInvalidDialect}
	}
	n := *m
	n.actions = slices.Clone(m.actions)
	for i := range n.actions {
		n.actions[i].insertColumns = slices.Clone(m.actions[i].insertColumns)
		n.actions[i].insertValues = slices.Clone(m.actions[i].insertValues)
		if m.actions[i].assignments != nil {
			n.actions[i].assignments = make(map[string]any, len(m.actions[i].assignments))
			for key, value := range m.actions[i].assignments {
				n.actions[i].assignments[key] = value
			}
		}
	}
	return &n
}

func (m *Merge) fail(err error) {
	if m.err == nil {
		m.err = err
	}
}

// Into sets and validates the target table.
func (m *Merge) Into(table string) *Merge {
	n := m.clone()
	n.target = table
	if err := identifier.Validate(table, false); err != nil {
		n.fail(err)
	}
	return n
}

// As sets the target alias.
func (m *Merge) As(alias string) *Merge {
	n := m.clone()
	n.targetAlias = alias
	if !identifier.ValidComponent(alias) {
		n.fail(fmt.Errorf("%w: merge target alias %q", ormerr.ErrInvalidIdentifier, alias))
	}
	return n
}

// Using accepts a validated table name or a structured SELECT query as the
// MERGE source. Other values are rejected so arbitrary SQL cannot be injected.
func (m *Merge) Using(source any, alias string) *Merge {
	n := m.clone()
	if !identifier.ValidComponent(alias) {
		n.fail(fmt.Errorf("%w: merge source alias %q", ormerr.ErrInvalidIdentifier, alias))
		return n
	}
	n.source = mergeSource{alias: alias}
	switch value := source.(type) {
	case string:
		if err := identifier.Validate(value, false); err != nil {
			n.fail(err)
			return n
		}
		n.source.table = value
	case *Query:
		query, err := snapshot(value, 0)
		if err != nil {
			n.fail(err)
			return n
		}
		n.source.query = query
	default:
		n.fail(fmt.Errorf("%w: MERGE source must be a table or *Query", ormerr.ErrInvalidSubquery))
	}
	return n
}

// UsingTable is an explicit table-source form of Using.
func (m *Merge) UsingTable(table, alias string) *Merge { return m.Using(table, alias) }

// UsingQuery is an explicit query-source form of Using.
func (m *Merge) UsingQuery(query *Query, alias string) *Merge { return m.Using(query, alias) }

// On sets the match predicate.
func (m *Merge) On(condition Condition) *Merge {
	n := m.clone()
	if condition.err != nil {
		n.fail(condition.err)
		return n
	}
	if condition.node == nil {
		n.fail(ormerr.ErrInvalidCondition)
		return n
	}
	if condition.aggregate || condition.window || condition.windowCapable {
		n.fail(fmt.Errorf("%w: aggregate or window function in MERGE ON", ormerr.ErrUnsupportedClause))
		return n
	}
	n.on = condition
	return n
}

// WhenMatchedUpdate adds a structured UPDATE action. Map keys are sorted when
// rendered so the SQL and bound argument order are deterministic.
func (m *Merge) WhenMatchedUpdate(assignments map[string]any) *Merge {
	n := m.clone()
	if len(assignments) == 0 {
		n.fail(fmt.Errorf("%w: empty MERGE UPDATE", ormerr.ErrInvalidValues))
		return n
	}
	copyMap := make(map[string]any, len(assignments))
	for key, value := range assignments {
		if !identifier.ValidComponent(key) {
			n.fail(fmt.Errorf("%w: MERGE UPDATE column %q", ormerr.ErrInvalidIdentifier, key))
			return n
		}
		copyMap[key] = value
	}
	n.actions = append(n.actions, mergeAction{kind: mergeMatchedUpdate, assignments: copyMap})
	return n
}

// WhenMatchedDelete adds a DELETE action.
func (m *Merge) WhenMatchedDelete() *Merge {
	n := m.clone()
	n.actions = append(n.actions, mergeAction{kind: mergeMatchedDelete})
	return n
}

// WhenNotMatchedInsert adds a structured INSERT action. Columns and values
// are kept in the caller's order because they are positional.
func (m *Merge) WhenNotMatchedInsert(columns []string, values []any) *Merge {
	n := m.clone()
	if len(columns) == 0 || len(columns) != len(values) {
		n.fail(fmt.Errorf("%w: MERGE INSERT columns and values must have equal nonzero length", ormerr.ErrInvalidValues))
		return n
	}
	owned := slices.Clone(columns)
	for _, column := range owned {
		if !identifier.ValidComponent(column) {
			n.fail(fmt.Errorf("%w: MERGE INSERT column %q", ormerr.ErrInvalidIdentifier, column))
			return n
		}
	}
	n.actions = append(n.actions, mergeAction{kind: mergeNotMatchedInsert, insertColumns: owned, insertValues: slices.Clone(values)})
	return n
}

func (m *Merge) Build() (string, []any, error) {
	if m == nil || m.err != nil {
		if m == nil {
			return "", nil, ormerr.ErrInvalidDialect
		}
		return "", nil, m.err
	}
	d, ok := m.dialect.(dialect.MergeDialect)
	if !ok || !d.MergeSupported() {
		return "", nil, fmt.Errorf("%w: MERGE is not supported by %s", ormerr.ErrUnsupportedClause, m.dialect.Name())
	}
	if m.target == "" || m.source.alias == "" || m.on.node == nil || len(m.actions) == 0 {
		return "", nil, fmt.Errorf("%w: incomplete MERGE statement", ormerr.ErrInvalidValues)
	}
	b := &compiler{dialect: m.dialect}
	b.sql.WriteString("MERGE INTO ")
	b.identifier(m.target, false)
	if m.targetAlias != "" {
		b.sql.WriteString(" AS ")
		b.identifier(m.targetAlias, false)
	}
	b.sql.WriteString(" USING ")
	if m.source.query != nil {
		b.subquery(m.source.query)
	} else {
		b.identifier(m.source.table, false)
	}
	b.sql.WriteString(" AS ")
	b.identifier(m.source.alias, false)
	b.sql.WriteString(" ON ")
	m.on.node.build(b)
	for _, action := range m.actions {
		switch action.kind {
		case mergeMatchedUpdate:
			b.sql.WriteString(" WHEN MATCHED THEN UPDATE SET ")
			columns := make([]string, 0, len(action.assignments))
			for column := range action.assignments {
				columns = append(columns, column)
			}
			slices.Sort(columns)
			for i, column := range columns {
				if i > 0 {
					b.sql.WriteString(", ")
				}
				b.identifier(column, false)
				b.sql.WriteString(" = ")
				if err := b.mergeValue(action.assignments[column]); err != nil {
					b.fail(err)
				}
			}
		case mergeMatchedDelete:
			b.sql.WriteString(" WHEN MATCHED THEN DELETE")
		case mergeNotMatchedInsert:
			b.sql.WriteString(" WHEN NOT MATCHED THEN INSERT ")
			b.columnList(action.insertColumns)
			b.sql.WriteString(" VALUES (")
			for i, value := range action.insertValues {
				if i > 0 {
					b.sql.WriteString(", ")
				}
				if err := b.mergeValue(value); err != nil {
					b.fail(err)
				}
			}
			b.sql.WriteByte(')')
		}
	}
	return b.result()
}

func (b *compiler) mergeValue(value any) error {
	if isDefault(value) {
		b.sql.WriteString("DEFAULT")
		return nil
	}
	e := operand(value)
	if err := e.validate(false); err != nil {
		return err
	}
	if e.aggregate || e.window || e.windowCapable {
		return fmt.Errorf("%w: aggregate or window function in MERGE action", ormerr.ErrUnsupportedClause)
	}
	b.expression(e)
	return nil
}
