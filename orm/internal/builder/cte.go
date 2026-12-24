package builder

import (
	"fmt"
	"slices"

	"github.com/lanwenhong/lgobase/orm/internal/identifier"
	"github.com/lanwenhong/lgobase/orm/internal/ormerr"
)

// With adds a non-recursive common table expression. The CTE name and
// optional output columns are identifiers. The source query is snapshotted.
func (q *Query) With(name string, source *Query, columns ...string) *Query {
	return q.withCTE(name, source, columns, false)
}

// WithRecursive adds a recursive common table expression. The source may be a
// UNION or UNION ALL query that refers to the CTE name through Table(name).
func (q *Query) WithRecursive(name string, source *Query, columns ...string) *Query {
	return q.withCTE(name, source, columns, true)
}

func (q *Query) withCTE(name string, source *Query, columns []string, recursive bool) *Query {
	n := q.clone()
	if !identifier.ValidComponent(name) {
		n.fail(fmt.Errorf("%w: CTE name %q", ormerr.ErrInvalidIdentifier, name))
		return n
	}
	if err := validateCTEColumns(columns); err != nil {
		n.fail(err)
		return n
	}
	if source == nil {
		n.fail(fmt.Errorf("%w: nil CTE source", ormerr.ErrInvalidSubquery))
		return n
	}
	if n.dialect != nil && source.dialect != nil && n.dialect.Name() != source.dialect.Name() {
		n.fail(fmt.Errorf("%w: CTE dialect %q, expected %q", ormerr.ErrInvalidDialect, source.dialect.Name(), n.dialect.Name()))
		return n
	}
	snapshot, err := snapshot(source, 0)
	if err != nil {
		n.fail(err)
		return n
	}
	if n.stmt.hasCTE(name) {
		n.fail(fmt.Errorf("%w: duplicate CTE name %q", ormerr.ErrInvalidIdentifier, name))
		return n
	}
	n.stmt.ctes = append(slices.Clone(n.stmt.ctes), cte{
		name: name, columns: slices.Clone(columns), query: snapshot, recursive: recursive,
	})
	return n
}

func validateCTEColumns(columns []string) error {
	seen := make(map[string]struct{}, len(columns))
	for _, column := range columns {
		if !identifier.ValidComponent(column) {
			return fmt.Errorf("%w: CTE column %q", ormerr.ErrInvalidIdentifier, column)
		}
		if _, ok := seen[column]; ok {
			return fmt.Errorf("%w: duplicate CTE column %q", ormerr.ErrInvalidIdentifier, column)
		}
		seen[column] = struct{}{}
	}
	return nil
}

func (s *statement) hasCTE(name string) bool {
	for _, c := range s.ctes {
		if c.name == name {
			return true
		}
	}
	return false
}

func (q *Query) validateCTEs() error {
	seen := make(map[string]struct{}, len(q.stmt.ctes))
	for _, c := range q.stmt.ctes {
		if !identifier.ValidComponent(c.name) {
			return fmt.Errorf("%w: CTE name %q", ormerr.ErrInvalidIdentifier, c.name)
		}
		if _, ok := seen[c.name]; ok {
			return fmt.Errorf("%w: duplicate CTE name %q", ormerr.ErrInvalidIdentifier, c.name)
		}
		seen[c.name] = struct{}{}
		if err := validateCTEColumns(c.columns); err != nil {
			return err
		}
		if c.query == nil {
			return fmt.Errorf("%w: nil CTE source", ormerr.ErrInvalidSubquery)
		}
		if c.query.dialect.Name() != q.dialect.Name() {
			return fmt.Errorf("%w: CTE dialect %q, expected %q", ormerr.ErrInvalidDialect, c.query.dialect.Name(), q.dialect.Name())
		}
		if err := c.query.validate(); err != nil {
			return err
		}
	}
	return nil
}

func (b *compiler) withClause(s *statement) {
	if len(s.ctes) == 0 || b.err != nil {
		return
	}
	b.sql.WriteString("WITH ")
	for _, c := range s.ctes {
		if c.recursive {
			b.sql.WriteString("RECURSIVE ")
			break
		}
	}
	for i, c := range s.ctes {
		if i > 0 {
			b.sql.WriteString(", ")
		}
		b.identifier(c.name, false)
		if len(c.columns) > 0 {
			b.columnList(c.columns)
		}
		b.sql.WriteString(" AS (")
		b.selectSource(c.query)
		b.sql.WriteByte(')')
	}
	b.sql.WriteByte(' ')
}
