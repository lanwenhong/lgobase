// Package orm builds parameterized SQL without opening a database or executing
// queries. Query chains are immutable and may be reused concurrently, provided
// callers do not mutate bound parameter objects or custom dialects concurrently.
//
// Use Table to name a table, or Model with a struct, pointer or slice to derive
// a default table name. Structured conditions such as Eq and Or describe
// predicates, and BuildSelect, BuildInsert, BuildUpdate or BuildDelete to compile
// a statement. BuildUpdateExpr supports atomic arithmetic, column references
// and scalar subqueries in SET. Ordinary strings remain bound data.
// SelectExpr accepts Col, Val, aggregate and Scalar expressions.
// Add, Sub, Mul and Div compose expressions with explicit grouping.
// Case builds conditional expressions with When, Then, optional Else and End.
// Coalesce, NullIf, Cast, Concat, Round and Abs compose scalar expressions.
// Aggregate functions accept a column name or expression, including CASE.
// Join, GroupBy, GroupByExpr, Having, Scopes and FromSub compose queries without raw SQL.
// Union, Intersect, Except and their All variants combine SELECTs before
// final ordering and pagination. BuildInsertSelect maps the resulting rows
// or a single SELECT to explicit target columns by position.
// OnConflict and OnAnyConflict select a conflict policy for BuildInsert
// and BuildInsertSelect. DoUpdate accepts Incoming references or bound
// values. PostgreSQL DoNothing and MySQL KeepExisting have different
// trigger behavior.
// Default emits the database DEFAULT keyword for writes. An empty insert map
// emits the dialect's default-only INSERT form. Returning builds PostgreSQL
// RETURNING clauses, and MariaDB INSERT/DELETE RETURNING clauses, while
// reporting unsupported operations at build time.
// BuildReplace is the explicit MariaDB REPLACE form. Fetch and WithTies expose
// MariaDB's standard pagination spelling with structured limits and ordering.
// ForSystemTimeAsOf, ForSystemTimeBetween, ForSystemTimeFromTo and
// ForSystemTimeAll expose MariaDB system-versioned table reads with bound
// temporal values. They are SELECT-only and rejected by other dialects.
// Raw and RawCondition provide explicit parameterized templates. Dynamic
// identifiers use Ident and values use positional or named bindings.
// String, date/time, JSON and pattern helpers remain structured expressions
// with dialect-specific rendering and bound values.
// DISTINCT ON, aggregate FILTER, explicit NULL ordering and advanced grouping
// expose dialect differences as validated builder capabilities.
// UseIndex, ForceIndex and IgnoreIndex provide fixed MySQL index hints, while
// BuildExplain emits a dialect-safe EXPLAIN prefix. OrderByWrite and LimitWrite
// are reserved for MySQL single-table UPDATE and DELETE. NewMerge builds the
// structured PostgreSQL MERGE grammar and rejects unsupported dialects.
// MaxExecutionTime is the only optimizer hint exposed by the ordinary API and
// accepts a validated nonnegative integer instead of arbitrary comment text.
// Query, Expr and Condition are aliases for the implementation in
// internal/builder. See the package README for the source layout.
// Database execution and model mapping are intentionally separate.
package orm
