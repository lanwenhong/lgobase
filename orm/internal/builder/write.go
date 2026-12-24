package builder

import (
	"fmt"
	"slices"

	"github.com/lanwenhong/lgobase/orm/dialect"
	"github.com/lanwenhong/lgobase/orm/internal/identifier"
	"github.com/lanwenhong/lgobase/orm/internal/ormerr"
)

func (q *Query) writeCompiler(insert bool) (*compiler, error) {
	b, err := q.compiler()
	if err != nil {
		return nil, err
	}
	s := q.stmt
	association := len(s.updateJoins) > 0 || len(s.deleteJoins) > 0
	if s.systemTime != nil {
		return nil, fmt.Errorf("%w: system-versioned table clauses are only valid on SELECT", ormerr.ErrUnsupportedClause)
	}
	if s.set != nil || s.sub != nil || len(s.joins) > 0 || (insert && association) || len(s.groups) > 0 || len(s.groupingSets) > 0 || len(s.cube) > 0 || s.having.node != nil ||
		(s.alias != "" && !association) || len(s.columns) > 0 || s.distinct || len(s.distinctOn) > 0 || len(s.orders) > 0 || s.page.HasLimit || s.page.HasOffset || s.page.HasFetch || s.lock.enabled() || len(s.hints) > 0 || s.maxExecutionTime != nil || (insert && (len(s.writeOrders) > 0 || s.writePage.HasLimit || s.writePage.HasOffset || s.writePage.HasFetch)) {
		return nil, fmt.Errorf("%w: SELECT modifiers on write", ormerr.ErrUnsupportedClause)
	}
	if association {
		if _, ok := b.dialect.(dialect.AssociationWriteDialect); !ok {
			return nil, fmt.Errorf("%w: joined writes are not supported by %s", ormerr.ErrUnsupportedClause, b.dialect.Name())
		}
		joins := s.updateJoins
		if len(joins) == 0 {
			joins = s.deleteJoins
		}
		for i, j := range joins {
			if j.kind != "INNER JOIN" || j.source.lateral || j.on.node == nil || len(j.using) > 0 {
				return nil, fmt.Errorf("%w: invalid association source %d", ormerr.ErrInvalidCondition, i+1)
			}
		}
	}
	effectiveWhere := s.effectiveWhere()
	if insert && effectiveWhere.node != nil {
		return nil, fmt.Errorf("%w: WHERE on INSERT", ormerr.ErrUnsupportedClause)
	}
	if !insert && effectiveWhere.node == nil && !s.globalWrite {
		return nil, ormerr.ErrMissingWhere
	}
	return b, nil
}

func (b *compiler) validateWritePagination(s *statement, association bool) error {
	if len(s.writeOrders) == 0 && !s.writePage.HasLimit && !s.writePage.HasOffset {
		return nil
	}
	if association {
		return fmt.Errorf("%w: ORDER BY/LIMIT on joined writes is not supported", ormerr.ErrUnsupportedClause)
	}
	d, ok := b.dialect.(dialect.WritePaginationDialect)
	if !ok || !d.WritePaginationSupported() {
		return fmt.Errorf("%w: write ORDER BY/LIMIT is not supported by %s", ormerr.ErrUnsupportedClause, b.dialect.Name())
	}
	if s.writePage.HasOffset {
		return fmt.Errorf("%w: write OFFSET is not supported", ormerr.ErrUnsupportedClause)
	}
	for _, item := range s.writeOrders {
		if item.expr.err != nil {
			return item.expr.err
		}
	}
	return nil
}

func (b *compiler) writeOrderLimit(s *statement) {
	for i, item := range s.writeOrders {
		if i == 0 {
			b.sql.WriteString(" ORDER BY ")
		} else {
			b.sql.WriteString(", ")
		}
		b.expression(item.expr)
		b.sql.WriteByte(' ')
		b.sql.WriteString(string(item.direction))
	}
	if s.writePage.HasLimit {
		b.sql.WriteString(" LIMIT ")
		b.sql.WriteString(b.bind(s.writePage.Limit))
	}
}

func (b *compiler) writeColumns(values map[string]any) ([]string, error) {
	columns := make([]string, 0, len(values))
	for column := range values {
		columns = append(columns, column)
	}
	slices.Sort(columns)
	return columns, b.validateWriteColumns(columns)
}

// Keep positional INSERT columns and conflict targets in caller order.
// The dialect validator always receives a sorted list.
func (b *compiler) validateColumnList(columns []string) error {
	sorted := slices.Clone(columns)
	slices.Sort(sorted)
	return b.validateWriteColumns(sorted)
}

func (b *compiler) validateWriteColumns(sorted []string) error {
	if len(sorted) == 0 {
		return fmt.Errorf("%w: empty write column list", ormerr.ErrInvalidValues)
	}
	for i, column := range sorted {
		if !identifier.ValidComponent(column) {
			return fmt.Errorf("%w: write column %q", ormerr.ErrInvalidIdentifier, column)
		}
		if i > 0 && sorted[i-1] == column {
			return fmt.Errorf("%w: duplicate write column %q", ormerr.ErrInvalidValues, column)
		}
	}
	if v, ok := b.dialect.(dialect.WriteColumnValidator); ok {
		return v.ValidateWriteColumns(sorted)
	}
	return nil
}

// BuildInsert compiles one or more map rows with identical column sets. Columns
// are sorted so SQL and arguments are deterministic. An empty map inserts one
// row using the database defaults.
func (q *Query) BuildInsert(rows ...map[string]any) (string, []any, error) {
	return q.buildInsert(rows, nil)
}

// BuildReplace compiles MariaDB's REPLACE statement. REPLACE deletes a row
// that conflicts with a unique key and inserts the new row, so it is kept
// separate from Upsert and never reuses ON DUPLICATE KEY UPDATE semantics.
func (q *Query) BuildReplace(rows ...map[string]any) (string, []any, error) {
	return q.buildReplace(rows)
}

func (q *Query) buildInsert(rows []map[string]any, u *Upsert) (string, []any, error) {
	b, err := q.writeCompiler(true)
	if err != nil {
		return "", nil, err
	}
	if len(rows) == 0 {
		return "", nil, fmt.Errorf("%w: no rows", ormerr.ErrInvalidValues)
	}
	columns, err := b.writeColumns(rows[0])
	if err != nil && len(rows[0]) != 0 {
		return "", nil, err
	}
	b.withClause(&q.stmt)
	b.reserveRowArgs(len(rows), len(columns))
	if len(rows[0]) == 0 {
		if len(rows) != 1 {
			return "", nil, fmt.Errorf("%w: multiple default-only rows", ormerr.ErrInvalidValues)
		}
		return b.insert(q.stmt.table, nil, rows, nil, u, q.stmt.returning)
	}
	for _, row := range rows[1:] {
		if len(row) != len(columns) {
			return "", nil, fmt.Errorf("%w: mismatched INSERT columns", ormerr.ErrInvalidValues)
		}
		for _, column := range columns {
			if _, ok := row[column]; !ok {
				return "", nil, fmt.Errorf("%w: mismatched INSERT columns", ormerr.ErrInvalidValues)
			}
		}
	}
	return b.insert(q.stmt.table, columns, rows, nil, u, q.stmt.returning)
}

func (b *compiler) insertValues(columns []string, rows []map[string]any) {
	b.sql.WriteString(" VALUES ")
	for rowIndex, row := range rows {
		if rowIndex > 0 {
			b.sql.WriteString(", ")
		}
		b.sql.WriteByte('(')
		for i, column := range columns {
			if i > 0 {
				b.sql.WriteString(", ")
			}
			if isDefault(row[column]) {
				b.sql.WriteString("DEFAULT")
			} else {
				b.sql.WriteString(b.bind(row[column]))
			}
		}
		b.sql.WriteByte(')')
	}
}

// BuildInsertSelect inserts a SELECT or set result into explicit target
// columns in the supplied order. Wildcard expansion and assignment types
// require schema information and are checked by the database.
func (q *Query) BuildInsertSelect(columns []string, source *Query) (string, []any, error) {
	return q.buildInsertSelect(columns, source, nil)
}

// BuildReplaceSelect compiles REPLACE ... SELECT for dialects that expose it.
func (q *Query) BuildReplaceSelect(columns []string, source *Query) (string, []any, error) {
	return q.buildReplaceSelect(columns, source)
}

func (q *Query) buildReplace(rows []map[string]any) (string, []any, error) {
	b, err := q.writeCompiler(true)
	if err != nil {
		return "", nil, err
	}
	d, ok := b.dialect.(dialect.ReplaceDialect)
	if !ok || !d.ReplaceSupported() {
		return "", nil, fmt.Errorf("%w: REPLACE is not supported by %s", ormerr.ErrUnsupportedClause, b.dialect.Name())
	}
	if len(rows) == 0 {
		return "", nil, fmt.Errorf("%w: no rows", ormerr.ErrInvalidValues)
	}
	columns, err := b.writeColumns(rows[0])
	if err != nil && len(rows[0]) != 0 {
		return "", nil, err
	}
	if len(rows[0]) == 0 {
		if len(rows) != 1 {
			return "", nil, fmt.Errorf("%w: multiple default-only rows", ormerr.ErrInvalidValues)
		}
	}
	for _, row := range rows[1:] {
		if len(row) != len(columns) {
			return "", nil, fmt.Errorf("%w: mismatched REPLACE columns", ormerr.ErrInvalidValues)
		}
		for _, column := range columns {
			if _, ok := row[column]; !ok {
				return "", nil, fmt.Errorf("%w: mismatched REPLACE columns", ormerr.ErrInvalidValues)
			}
		}
	}
	b.withClause(&q.stmt)
	b.reserveRowArgs(len(rows), len(columns))
	b.sql.WriteString("REPLACE INTO ")
	b.identifier(q.stmt.table, false)
	if len(columns) == 0 {
		if d, ok := b.dialect.(dialect.DefaultInsertDialect); !ok {
			b.fail(fmt.Errorf("%w: default-only REPLACE for %s", ormerr.ErrUnsupportedClause, b.dialect.Name()))
		} else {
			b.sql.WriteByte(' ')
			b.sql.WriteString(d.DefaultInsertSyntax())
		}
	} else {
		b.sql.WriteByte(' ')
		b.columnList(columns)
		b.insertValues(columns, rows)
	}
	if b.err == nil {
		b.returning(q.stmt.returning, dialect.ReturningReplace, false)
	}
	return b.result()
}

func (q *Query) buildReplaceSelect(columns []string, source *Query) (string, []any, error) {
	b, err := q.writeCompiler(true)
	if err != nil {
		return "", nil, err
	}
	d, ok := b.dialect.(dialect.ReplaceDialect)
	if !ok || !d.ReplaceSupported() {
		return "", nil, fmt.Errorf("%w: REPLACE is not supported by %s", ormerr.ErrUnsupportedClause, b.dialect.Name())
	}
	if err := b.validateColumnList(columns); err != nil {
		return "", nil, err
	}
	src, err := snapshot(source, 0)
	if err != nil {
		return "", nil, err
	}
	if src.stmt.hasLocking() {
		return "", nil, fmt.Errorf("%w: row locking cannot be used by REPLACE ... SELECT", ormerr.ErrUnsupportedClause)
	}
	if width, _ := src.stmt.projectionWidth(); width != 0 && width != len(columns) {
		return "", nil, fmt.Errorf("%w: REPLACE has %d target columns but SELECT has %d", ormerr.ErrInvalidSubquery, len(columns), width)
	}
	b.withClause(&q.stmt)
	b.sql.WriteString("REPLACE INTO ")
	b.identifier(q.stmt.table, false)
	b.sql.WriteByte(' ')
	b.columnList(columns)
	b.sql.WriteByte(' ')
	b.selectSource(src)
	if b.err == nil {
		b.returning(q.stmt.returning, dialect.ReturningReplace, false)
	}
	return b.result()
}

func (q *Query) buildInsertSelect(columns []string, source *Query, u *Upsert) (string, []any, error) {
	b, err := q.writeCompiler(true)
	if err != nil {
		return "", nil, err
	}
	if err := b.validateColumnList(columns); err != nil {
		return "", nil, err
	}
	src, err := snapshot(source, 0)
	if err != nil {
		return "", nil, err
	}
	if src.stmt.hasLocking() {
		return "", nil, fmt.Errorf("%w: row locking cannot be used by INSERT ... SELECT", ormerr.ErrUnsupportedClause)
	}
	// A set can have a known width from one branch even if another uses *.
	if width, _ := src.stmt.projectionWidth(); width != 0 && width != len(columns) {
		return "", nil, fmt.Errorf("%w: INSERT has %d target columns but SELECT has %d", ormerr.ErrInvalidSubquery, len(columns), width)
	}
	b.withClause(&q.stmt)
	return b.insert(q.stmt.table, columns, nil, src, u, q.stmt.returning)
}

// Both INSERT forms use one compiler for the source and conflict clause.
func (b *compiler) insert(table string, columns []string, rows []map[string]any, src *Query, u *Upsert, returning []Expr) (string, []any, error) {
	var plan conflictPlan
	if u != nil {
		var err error
		plan, err = b.planConflict(u, table, src != nil)
		if err != nil {
			return "", nil, err
		}
	}
	b.sql.WriteString("INSERT INTO ")
	b.identifier(table, false)
	if plan.syntax == dialect.OnConflict && plan.table == "excluded" {
		// Do not shadow PostgreSQL's proposed row.
		b.sql.WriteString(" AS ")
		b.identifier("_orm_target", false)
	}
	b.sql.WriteByte(' ')
	if len(columns) > 0 {
		b.columnList(columns)
	}
	switch {
	case src == nil:
		if len(columns) == 0 {
			d, ok := b.dialect.(dialect.DefaultInsertDialect)
			if !ok {
				b.fail(fmt.Errorf("%w: default-only insert for %s", ormerr.ErrUnsupportedClause, b.dialect.Name()))
			} else {
				b.sql.WriteString(d.DefaultInsertSyntax())
			}
		} else {
			b.insertValues(columns, rows)
		}
		if plan.alias != "" {
			b.sql.WriteString(" AS ")
			b.identifier(plan.alias, false)
		}
	case plan.alias != "":
		// A derived column list maps even unnamed expressions and UNION
		// results to the destination names by position on MySQL.
		b.sql.WriteString(" SELECT * FROM ")
		b.subquery(src)
		b.sql.WriteString(" AS ")
		b.identifier(plan.alias, false)
		b.sql.WriteByte(' ')
		b.columnList(columns)
	default:
		b.sql.WriteByte(' ')
		b.selectSource(src)
	}
	if u != nil && b.err == nil {
		b.conflictClause(u, plan, columns)
	}
	if u != nil && len(u.returning) > 0 {
		returning = u.returning
	}
	if b.err == nil {
		b.returning(returning, dialect.ReturningInsert, false)
	}
	return b.result()
}

// BuildUpdate compiles UPDATE and requires WHERE unless AllowGlobalWrite was
// explicitly enabled. Map keys are sorted; false, zero, "" and nil are included.
func (q *Query) BuildUpdate(values map[string]any) (string, []any, error) {
	return q.buildUpdate(values, false)
}

// BuildUpdateExpr accepts Expr and single-column *Query assignments alongside
// bound values. Strings are always data. SET expressions read the original row.
// WHERE is required unless AllowGlobalWrite was explicitly enabled.
func (q *Query) BuildUpdateExpr(values map[string]any) (string, []any, error) {
	return q.buildUpdate(values, true)
}

func (q *Query) buildUpdate(values map[string]any, expressions bool) (string, []any, error) {
	if len(q.stmt.deleteJoins) > 0 {
		return "", nil, fmt.Errorf("%w: DELETE USING cannot be used by UPDATE", ormerr.ErrUnsupportedClause)
	}
	b, err := q.writeCompiler(false)
	if err != nil {
		return "", nil, err
	}
	if err := b.validateWritePagination(&q.stmt, len(q.stmt.updateJoins) > 0); err != nil {
		return "", nil, err
	}
	columns, err := b.writeColumns(values)
	if err != nil {
		return "", nil, err
	}
	var assignments map[string]Expr
	if expressions {
		assignments = make(map[string]Expr, len(columns))
		for _, column := range columns {
			e := operand(values[column])
			if e.err != nil {
				return "", nil, e.err
			}
			if e.aggregate {
				return "", nil, fmt.Errorf("%w: aggregate in SET for %q", ormerr.ErrUnsupportedClause, column)
			}
			if e.window {
				return "", nil, fmt.Errorf("%w: window function in SET for %q", ormerr.ErrUnsupportedClause, column)
			}
			if e.windowCapable {
				return "", nil, fmt.Errorf("%w: window function requires OVER in SET for %q", ormerr.ErrUnsupportedClause, column)
			}
			assignments[column] = e
		}
		if d, ok := b.dialect.(dialect.SequentialUpdateDialect); ok && len(columns) > 1 {
			columns, err = orderAssignments(d, q.stmt.table, columns, assignments)
			if err != nil {
				return "", nil, err
			}
		}
	}
	b.withClause(&q.stmt)
	b.sql.WriteString("UPDATE ")
	b.identifier(q.stmt.table, false)
	joined := len(q.stmt.updateJoins) > 0
	if q.stmt.alias != "" {
		b.sql.WriteString(" AS ")
		b.identifier(q.stmt.alias, false)
	}
	if joined && associationSyntax(b) == dialect.AssociationMySQL {
		b.writeAssociationJoins(q.stmt.updateJoins)
	}
	b.sql.WriteString(" SET ")
	for i, column := range columns {
		if i > 0 {
			b.sql.WriteString(", ")
		}
		if joined && associationSyntax(b) == dialect.AssociationMySQL && q.stmt.alias != "" {
			b.identifier(q.stmt.alias+"."+column, false)
		} else {
			b.identifier(column, false)
		}
		b.sql.WriteString(" = ")
		if isDefault(values[column]) {
			b.sql.WriteString("DEFAULT")
		} else if expressions {
			b.expression(assignments[column])
		} else {
			b.sql.WriteString(b.bind(values[column]))
		}
	}
	if joined && associationSyntax(b) == dialect.AssociationPostgres {
		b.writeAssociationFrom(q.stmt.updateJoins)
		b.predicate(" WHERE ", associationWhere(q.stmt.effectiveWhere(), q.stmt.updateJoins))
	} else {
		b.predicate(" WHERE ", q.stmt.effectiveWhere())
	}
	b.writeOrderLimit(&q.stmt)
	b.returning(q.stmt.returning, dialect.ReturningUpdate, joined)
	return b.result()
}

// BuildDelete compiles DELETE and requires WHERE unless AllowGlobalWrite was
// explicitly enabled. It generates a physical delete, not a soft-delete update.
func (q *Query) BuildDelete() (string, []any, error) {
	if len(q.stmt.updateJoins) > 0 {
		return "", nil, fmt.Errorf("%w: UPDATE FROM cannot be used by DELETE", ormerr.ErrUnsupportedClause)
	}
	b, err := q.writeCompiler(false)
	if err != nil {
		return "", nil, err
	}
	if err := b.validateWritePagination(&q.stmt, len(q.stmt.deleteJoins) > 0); err != nil {
		return "", nil, err
	}
	b.withClause(&q.stmt)
	joined := len(q.stmt.deleteJoins) > 0
	syntax := dialect.AssociationWriteSyntax(0)
	if joined {
		syntax = associationSyntax(b)
	}
	if joined && syntax == dialect.AssociationMySQL {
		b.sql.WriteString("DELETE ")
		if q.stmt.alias != "" {
			b.identifier(q.stmt.alias, false)
		} else {
			b.identifier(q.stmt.table, false)
		}
		b.sql.WriteString(" FROM ")
	} else {
		b.sql.WriteString("DELETE FROM ")
	}
	b.identifier(q.stmt.table, false)
	if q.stmt.alias != "" {
		b.sql.WriteString(" AS ")
		b.identifier(q.stmt.alias, false)
	}
	if joined && syntax == dialect.AssociationMySQL {
		b.writeAssociationJoins(q.stmt.deleteJoins)
	}
	if joined && syntax == dialect.AssociationPostgres {
		b.writeAssociationUsing(q.stmt.deleteJoins)
		b.predicate(" WHERE ", associationWhere(q.stmt.effectiveWhere(), q.stmt.deleteJoins))
	} else {
		b.predicate(" WHERE ", q.stmt.effectiveWhere())
	}
	b.writeOrderLimit(&q.stmt)
	b.returning(q.stmt.returning, dialect.ReturningDelete, joined)
	return b.result()
}

func associationSyntax(b *compiler) dialect.AssociationWriteSyntax {
	d, ok := b.dialect.(dialect.AssociationWriteDialect)
	if !ok {
		b.fail(fmt.Errorf("%w: joined writes are not supported by %s", ormerr.ErrUnsupportedClause, b.dialect.Name()))
		return 0
	}
	s := d.AssociationWriteSyntax()
	if s != dialect.AssociationPostgres && s != dialect.AssociationMySQL {
		b.fail(fmt.Errorf("%w: invalid association write syntax", ormerr.ErrUnsupportedClause))
		return 0
	}
	return s
}

func (b *compiler) writeAssociationJoins(joins []join) {
	for _, j := range joins {
		b.sql.WriteByte(' ')
		b.sql.WriteString(j.kind)
		b.sql.WriteByte(' ')
		b.source(j.source)
		b.predicate(" ON ", j.on)
	}
}

func (b *compiler) writeAssociationFrom(joins []join) {
	if len(joins) == 0 {
		return
	}
	b.sql.WriteString(" FROM ")
	for i, j := range joins {
		if i > 0 {
			b.sql.WriteString(", ")
		}
		b.source(j.source)
	}
}

func (b *compiler) writeAssociationUsing(joins []join) {
	if len(joins) == 0 {
		return
	}
	b.sql.WriteString(" USING ")
	for i, j := range joins {
		if i > 0 {
			b.sql.WriteString(", ")
		}
		b.source(j.source)
	}
}

func associationWhere(base Condition, joins []join) Condition {
	conditions := make([]Condition, 0, len(joins)+1)
	for _, j := range joins {
		conditions = append(conditions, j.on)
	}
	if base.node != nil {
		conditions = append(conditions, base)
	}
	return And(conditions...)
}
