package builder

import (
	"fmt"
	"reflect"
	"slices"

	"github.com/lanwenhong/lgobase/orm/dialect"
	"github.com/lanwenhong/lgobase/orm/internal/identifier"
	"github.com/lanwenhong/lgobase/orm/internal/ormerr"
)

// Direction is an ORDER BY direction; SQL expressions are not accepted here.
type Direction string

const (
	Asc  Direction = "ASC"
	Desc Direction = "DESC"
)

// NullsOrder controls explicit NULL placement in ORDER BY.
type NullsOrder uint8

const (
	NullsDefault NullsOrder = iota
	NullsFirst
	NullsLast
)

type order struct {
	expr      Expr
	direction Direction
	nulls     NullsOrder
}

type cte struct {
	name      string
	columns   []string
	query     *Query
	recursive bool
}

type statement struct {
	source
	ctes             []cte
	set              *setOperation
	columns          []Expr
	joins            []join
	updateJoins      []join
	deleteJoins      []join
	groups           []Expr
	rollup           bool
	having           Condition
	where            Condition
	orders           []order
	page             dialect.Pagination
	writeOrders      []order
	writePage        dialect.Pagination
	maxExecutionTime *int
	lock             locking
	distinct         bool
	globalWrite      bool
	softDeleteColumn string
	unscoped         bool
	returning        []Expr
	distinctOn       []Expr
	groupingSets     [][]Expr
	cube             []Expr
}

// Query is an immutable SQL description. Use New to select a dialect. Bound
// values are retained as supplied: callers own synchronization of pointers,
// byte slices and other mutable value objects, including driver.Valuer values.
type Query struct {
	dialect dialect.Dialect
	stmt    statement
	err     error
}

// New creates a SQL builder, not a database connection or connection pool.
func New(d dialect.Dialect) *Query {
	q := &Query{dialect: d}
	if d == nil {
		q.err = ormerr.ErrInvalidDialect
	} else {
		v := reflect.ValueOf(d)
		switch v.Kind() {
		case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
			if v.IsNil() {
				q.err = ormerr.ErrInvalidDialect
			}
		}
	}
	return q
}

func (q *Query) clone() *Query {
	if q == nil {
		return &Query{err: ormerr.ErrInvalidDialect}
	}
	copy := *q
	return &copy
}

func (q *Query) fail(err error) {
	if q.err == nil {
		q.err = err
	}
}

// Table sets a table name, optionally qualified by a schema/database name.
func (q *Query) Table(name string) *Query {
	n := q.clone()
	n.stmt.sub = nil
	n.stmt.table = name
	n.stmt.tableExplicit = true
	n.stmt.softDeleteColumn = ""
	if name == "" {
		n.fail(ormerr.ErrMissingTable)
	} else if err := identifier.Validate(name, false); err != nil {
		n.fail(err)
	}
	return n
}

// Model derives a table name from a struct, pointer, slice or array model.
// Explicit Table calls always take precedence, regardless of chain order.
// Field tags and custom table-name hooks are handled by the model metadata
// layer in a later batch.
func (q *Query) Model(model any) *Query {
	n := q.clone()
	table, err := inferModelTable(model)
	if err != nil {
		n.fail(err)
		return n
	}
	if n.stmt.tableExplicit {
		return n
	}
	n.stmt.sub = nil
	n.stmt.table = table
	n.stmt.tableExplicit = false
	if meta, metaErr := DescribeModel(model); metaErr == nil && meta.SoftDelete != nil {
		n.stmt.softDeleteColumn = meta.SoftDelete.Column
	}
	return n
}

// Unscoped disables the automatic soft-delete filter for this query. It also
// permits DeleteModelContext to perform a physical delete.
func (q *Query) Unscoped() *Query {
	n := q.clone()
	n.stmt.unscoped = true
	return n
}

// UnscopedEnabled reports whether this query opted out of soft-delete rules.
func (q *Query) UnscopedEnabled() bool {
	return q != nil && q.stmt.unscoped
}

func (s statement) effectiveWhere() Condition {
	if s.unscoped || s.softDeleteColumn == "" {
		return s.where
	}
	softDelete := Col(s.softDeleteColumn).Eq(nil)
	if s.where.node == nil {
		return softDelete
	}
	return And(softDelete, s.where)
}

// As sets a single identifier as a table alias. Ordinary writes reject aliases,
// while association UPDATE and DELETE use the alias to identify their target.
func (q *Query) As(alias string) *Query {
	n := q.clone()
	n.stmt.alias = alias
	if !identifier.ValidComponent(alias) {
		n.fail(fmt.Errorf("%w: alias %q", ormerr.ErrInvalidIdentifier, alias))
	}
	return n
}

// Select replaces the selected columns. An unset selection defaults to *.
// Names may be qualified (u.id); * and u.* are allowed. Raw SQL is not accepted.
func (q *Query) Select(columns ...string) *Query {
	exprs := make([]Expr, len(columns))
	for i, column := range columns {
		exprs[i] = Col(column)
	}
	return q.selectExpr(exprs)
}

// SelectExpr replaces the SELECT list with the given expressions.
func (q *Query) SelectExpr(exprs ...Expr) *Query {
	return q.selectExpr(slices.Clone(exprs))
}

func (q *Query) selectExpr(exprs []Expr) *Query {
	n := q.clone()
	if len(exprs) == 0 {
		n.fail(fmt.Errorf("%w: empty SELECT", ormerr.ErrInvalidIdentifier))
	}
	for i, e := range exprs {
		if n.err != nil {
			break
		}
		if err := e.validate(true); err != nil {
			n.fail(err)
		} else if e.column == "*" {
			if v, ok := n.dialect.(dialect.SelectWildcardValidator); ok {
				n.fail(v.ValidateSelectWildcard(i))
			}
		} else if e.windowCapable {
			n.fail(fmt.Errorf("%w: window function requires OVER", ormerr.ErrUnsupportedClause))
		}
	}
	n.stmt.columns = exprs
	return n
}

// Returning selects rows produced by a write statement.
func (q *Query) Returning(columns ...string) *Query {
	n := q.clone()
	if len(columns) == 0 {
		n.fail(fmt.Errorf("%w: empty RETURNING", ormerr.ErrInvalidIdentifier))
		return n
	}
	n.stmt.returning = make([]Expr, len(columns))
	for i, column := range columns {
		n.stmt.returning[i] = Col(column)
		if err := n.stmt.returning[i].validate(true); err != nil {
			n.fail(err)
			break
		}
	}
	return n
}

// ReturningExpr accepts structured expressions for PostgreSQL RETURNING.
func (q *Query) ReturningExpr(exprs ...Expr) *Query {
	n := q.clone()
	if len(exprs) == 0 {
		n.fail(fmt.Errorf("%w: empty RETURNING", ormerr.ErrInvalidExpression))
		return n
	}
	n.stmt.returning = slices.Clone(exprs)
	for _, expr := range n.stmt.returning {
		if err := expr.validate(true); err != nil {
			n.fail(err)
			break
		}
		if expr.window || expr.windowCapable {
			n.fail(fmt.Errorf("%w: window function in RETURNING", ormerr.ErrUnsupportedClause))
			break
		}
	}
	return n
}

// Distinct enables SELECT DISTINCT.
func (q *Query) Distinct() *Query {
	n := q.clone()
	if len(n.stmt.distinctOn) > 0 {
		n.fail(fmt.Errorf("%w: DISTINCT cannot be combined with DISTINCT ON", ormerr.ErrUnsupportedClause))
	}
	n.stmt.distinct = true
	return n
}

// DistinctOn selects the first row for each PostgreSQL DISTINCT ON key.
func (q *Query) DistinctOn(columns ...string) *Query {
	exprs := make([]Expr, len(columns))
	for i, column := range columns {
		exprs[i] = Col(column)
	}
	return q.DistinctOnExpr(exprs...)
}

// DistinctOnExpr selects the first row for each PostgreSQL DISTINCT ON key.
func (q *Query) DistinctOnExpr(exprs ...Expr) *Query {
	n := q.clone()
	if len(exprs) == 0 {
		n.fail(fmt.Errorf("%w: empty DISTINCT ON", ormerr.ErrInvalidIdentifier))
		return n
	}
	if n.stmt.distinct {
		n.fail(fmt.Errorf("%w: DISTINCT cannot be combined with DISTINCT ON", ormerr.ErrUnsupportedClause))
		return n
	}
	for _, e := range exprs {
		if err := e.validate(false); err != nil {
			n.fail(err)
			return n
		}
		if e.aggregate || e.window || e.windowCapable {
			n.fail(fmt.Errorf("%w: invalid DISTINCT ON expression", ormerr.ErrUnsupportedClause))
			return n
		}
	}
	n.stmt.distinctOn = slices.Clone(exprs)
	return n
}

// Where ANDs conditions with any preceding conditions. Empty/nil conditions are
// errors, never silently removed. Explicit grouping uses And and Or.
func (q *Query) Where(conditions ...Condition) *Query {
	n := q.clone()
	n.addCondition(&n.stmt.where, filter(conditions))
	return n
}

// GroupBy appends one or more column names to GROUP BY.
func (q *Query) GroupBy(columns ...string) *Query {
	exprs := make([]Expr, len(columns))
	for i, column := range columns {
		exprs[i] = Col(column)
	}
	return q.GroupByExpr(exprs...)
}

// GroupByExpr appends unaliased, non-aggregate expressions. Reuse the
// same Expr in SelectExpr and GroupByExpr to group a parameterized projection.
func (q *Query) GroupByExpr(exprs ...Expr) *Query {
	n := q.clone()
	if len(n.stmt.groupingSets) > 0 || len(n.stmt.cube) > 0 {
		n.fail(fmt.Errorf("%w: GROUP BY cannot be combined with another grouping form", ormerr.ErrUnsupportedClause))
		return n
	}
	if len(exprs) == 0 {
		n.fail(fmt.Errorf("%w: empty GROUP BY", ormerr.ErrInvalidIdentifier))
		return n
	}
	for _, e := range exprs {
		if err := e.validate(false); err != nil {
			n.fail(err)
			return n
		}
		if e.aggregate {
			n.fail(fmt.Errorf("%w: aggregate in GROUP BY", ormerr.ErrUnsupportedClause))
			return n
		}
		if e.window {
			n.fail(fmt.Errorf("%w: window function in GROUP BY", ormerr.ErrUnsupportedClause))
			return n
		}
		if e.windowCapable {
			n.fail(fmt.Errorf("%w: window function requires OVER before GROUP BY", ormerr.ErrUnsupportedClause))
			return n
		}
	}
	n.stmt.groups = slices.Concat(n.stmt.groups, exprs)
	return n
}

// GroupByRollup appends columns and emits hierarchical subtotal rows.
func (q *Query) GroupByRollup(columns ...string) *Query {
	exprs := make([]Expr, len(columns))
	for i, column := range columns {
		exprs[i] = Col(column)
	}
	return q.GroupByRollupExpr(exprs...)
}

// GroupByRollupExpr appends expressions and enables dialect-specific ROLLUP.
func (q *Query) GroupByRollupExpr(exprs ...Expr) *Query {
	n := q.GroupByExpr(exprs...)
	if n.err == nil {
		n.stmt.rollup = true
	}
	return n
}

// GroupByGroupingSets adds GROUPING SETS. An empty set represents the grand-total grouping.
func (q *Query) GroupByGroupingSets(sets ...[]string) *Query {
	exprSets := make([][]Expr, len(sets))
	for i, set := range sets {
		exprs := make([]Expr, len(set))
		for j, column := range set {
			exprs[j] = Col(column)
		}
		exprSets[i] = exprs
	}
	return q.GroupByGroupingSetsExpr(exprSets...)
}

// GroupByGroupingSetsExpr adds structured GROUPING SETS expressions.
func (q *Query) GroupByGroupingSetsExpr(sets ...[]Expr) *Query {
	n := q.clone()
	if len(sets) == 0 {
		n.fail(fmt.Errorf("%w: empty GROUPING SETS", ormerr.ErrInvalidIdentifier))
		return n
	}
	if len(n.stmt.groups) > 0 || n.stmt.rollup || len(n.stmt.cube) > 0 {
		n.fail(fmt.Errorf("%w: GROUPING SETS cannot be combined with another grouping form", ormerr.ErrUnsupportedClause))
		return n
	}
	owned := make([][]Expr, len(sets))
	for i, set := range sets {
		owned[i] = slices.Clone(set)
		for _, e := range set {
			if err := validateGroupingExpr(e); err != nil {
				n.fail(err)
				return n
			}
		}
	}
	n.stmt.groupingSets = owned
	return n
}

// GroupByCube adds CUBE grouping.
func (q *Query) GroupByCube(columns ...string) *Query {
	exprs := make([]Expr, len(columns))
	for i, column := range columns {
		exprs[i] = Col(column)
	}
	return q.GroupByCubeExpr(exprs...)
}

// GroupByCubeExpr adds structured CUBE grouping.
func (q *Query) GroupByCubeExpr(exprs ...Expr) *Query {
	n := q.clone()
	if len(exprs) == 0 {
		n.fail(fmt.Errorf("%w: empty CUBE", ormerr.ErrInvalidIdentifier))
		return n
	}
	if len(n.stmt.groups) > 0 || n.stmt.rollup || len(n.stmt.groupingSets) > 0 {
		n.fail(fmt.Errorf("%w: CUBE cannot be combined with another grouping form", ormerr.ErrUnsupportedClause))
		return n
	}
	for _, e := range exprs {
		if err := validateGroupingExpr(e); err != nil {
			n.fail(err)
			return n
		}
	}
	n.stmt.cube = slices.Clone(exprs)
	return n
}

func validateGroupingExpr(e Expr) error {
	if err := e.validate(false); err != nil {
		return err
	}
	if e.aggregate || e.window || e.windowCapable {
		return fmt.Errorf("%w: invalid grouping expression", ormerr.ErrUnsupportedClause)
	}
	return nil
}

// Having filters grouped results. Repeated calls are combined with AND.
func (q *Query) Having(conditions ...Condition) *Query {
	n := q.clone()
	c := And(conditions...)
	if c.window || c.windowCapable {
		n.fail(fmt.Errorf("%w: window function in HAVING", ormerr.ErrUnsupportedClause))
		return n
	}
	n.addCondition(&n.stmt.having, c)
	return n
}

func (q *Query) addCondition(dst *Condition, c Condition) {
	if c.err != nil {
		q.fail(c.err)
		return
	}
	if dst.node != nil {
		c = And(*dst, c)
	}
	*dst = c
}

// OrderBy appends a column and direction to ORDER BY.
func (q *Query) OrderBy(column string, direction Direction) *Query {
	return q.OrderByExpr(Col(column), direction)
}

// OrderByExpr orders by an expression without an AS alias.
func (q *Query) OrderByExpr(expr Expr, direction Direction) *Query {
	n := q.clone()
	if err := expr.validate(false); err != nil {
		n.fail(err)
	}
	if expr.windowCapable {
		n.fail(fmt.Errorf("%w: window function requires OVER before ORDER BY", ormerr.ErrUnsupportedClause))
	}
	if direction != Asc && direction != Desc {
		n.fail(fmt.Errorf("%w: %q", ormerr.ErrInvalidDirection, direction))
	}
	n.stmt.orders = append(slices.Clone(n.stmt.orders), order{expr: expr, direction: direction})
	return n
}

// OrderByNulls appends an ORDER BY with explicit NULL placement.
func (q *Query) OrderByNulls(column string, direction Direction, nulls NullsOrder) *Query {
	return q.OrderByExprNulls(Col(column), direction, nulls)
}

// OrderByExprNulls appends a structured ORDER BY with explicit NULL placement.
func (q *Query) OrderByExprNulls(expr Expr, direction Direction, nulls NullsOrder) *Query {
	n := q.OrderByExpr(expr, direction)
	if nulls != NullsDefault && nulls != NullsFirst && nulls != NullsLast {
		n.fail(fmt.Errorf("%w: invalid NULL ordering", ormerr.ErrInvalidDirection))
		return n
	}
	if len(n.stmt.orders) > 0 {
		n.stmt.orders = slices.Clone(n.stmt.orders)
		n.stmt.orders[len(n.stmt.orders)-1].nulls = nulls
	}
	return n
}

// Limit sets a nonnegative SELECT limit. Zero explicitly selects no rows.
func (q *Query) Limit(limit int) *Query {
	n := q.clone()
	if limit < 0 {
		n.fail(fmt.Errorf("%w: negative limit", ormerr.ErrInvalidPagination))
	}
	n.stmt.page.Limit, n.stmt.page.HasLimit = limit, true
	return n
}

// Offset sets a nonnegative SELECT offset, even when no Limit is specified.
func (q *Query) Offset(offset int) *Query {
	n := q.clone()
	if offset < 0 {
		n.fail(fmt.Errorf("%w: negative offset", ormerr.ErrInvalidPagination))
	}
	n.stmt.page.Offset, n.stmt.page.HasOffset = offset, true
	return n
}

// Fetch sets a standard FETCH FIRST/NEXT row count. MariaDB supports this
// syntax from 10.6. It is separate from Limit so unsupported dialects can
// reject it instead of silently changing the generated SQL.
func (q *Query) Fetch(limit int) *Query {
	n := q.clone()
	if limit < 0 {
		n.fail(fmt.Errorf("%w: negative fetch", ormerr.ErrInvalidPagination))
	}
	n.stmt.page.Fetch, n.stmt.page.HasFetch = limit, true
	return n
}

// WithTies keeps rows that tie with the final ordered row. It requires Fetch
// and an ORDER BY clause and is validated when the query is built.
func (q *Query) WithTies() *Query {
	n := q.clone()
	n.stmt.page.FetchWithTies = true
	return n
}

// OrderByWrite appends a column ordering for a MySQL single-table UPDATE or
// DELETE. It is deliberately separate from SELECT OrderBy.
func (q *Query) OrderByWrite(column string, direction Direction) *Query {
	n := q.clone()
	e := Col(column)
	if err := e.validate(false); err != nil {
		n.fail(err)
	}
	if direction != Asc && direction != Desc {
		n.fail(fmt.Errorf("%w: %q", ormerr.ErrInvalidDirection, direction))
	}
	n.stmt.writeOrders = append(slices.Clone(n.stmt.writeOrders), order{expr: e, direction: direction})
	return n
}

// LimitWrite sets a nonnegative MySQL single-table UPDATE or DELETE limit.
func (q *Query) LimitWrite(limit int) *Query {
	n := q.clone()
	if limit < 0 {
		n.fail(fmt.Errorf("%w: negative write limit", ormerr.ErrInvalidPagination))
	}
	n.stmt.writePage.Limit, n.stmt.writePage.HasLimit = limit, true
	return n
}

// MaxExecutionTime adds MySQL's fixed MAX_EXECUTION_TIME optimizer hint to a
// SELECT. The duration is validated and rendered as a decimal integer by the
// trusted dialect implementation, never accepted as SQL text.
func (q *Query) MaxExecutionTime(milliseconds int) *Query {
	n := q.clone()
	if milliseconds < 0 {
		n.fail(fmt.Errorf("%w: negative max execution time", ormerr.ErrInvalidPagination))
		return n
	}
	n.stmt.maxExecutionTime = new(int)
	*n.stmt.maxExecutionTime = milliseconds
	return n
}

// UpdateOrderBy is an explicit alias for OrderByWrite.
func (q *Query) UpdateOrderBy(column string, direction Direction) *Query {
	return q.OrderByWrite(column, direction)
}

// DeleteOrderBy is an explicit alias for OrderByWrite.
func (q *Query) DeleteOrderBy(column string, direction Direction) *Query {
	return q.OrderByWrite(column, direction)
}

// UpdateLimit is an explicit alias for LimitWrite.
func (q *Query) UpdateLimit(limit int) *Query { return q.LimitWrite(limit) }

// DeleteLimit is an explicit alias for LimitWrite.
func (q *Query) DeleteLimit(limit int) *Query { return q.LimitWrite(limit) }

// AllowGlobalWrite explicitly permits UPDATE/DELETE without a WHERE.
// It returns a new query and does not change the safety policy of its parent.
func (q *Query) AllowGlobalWrite() *Query {
	n := q.clone()
	n.stmt.globalWrite = true
	return n
}
