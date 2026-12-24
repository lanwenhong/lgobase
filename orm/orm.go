package orm

import (
	"github.com/lanwenhong/lgobase/orm/dialect"
	"github.com/lanwenhong/lgobase/orm/internal/builder"
	"github.com/lanwenhong/lgobase/orm/internal/ormerr"
)

// Query is an immutable SQL description. Use New to select a dialect. Bound
// values are retained as supplied: callers own synchronization of pointers,
// byte slices and other mutable value objects, including driver.Valuer values.
type Query = builder.Query

// Expr is an immutable SQL expression. Its zero value is invalid.
// Only SELECT projections may have an alias.
type Expr = builder.Expr

// CaseBuilder builds an immutable CASE expression with When, Then, Else and End.
type CaseBuilder = builder.CaseBuilder

// Condition is an immutable predicate tree. Its zero value is invalid.
type Condition = builder.Condition

// ColumnTuple groups columns for row-wise IN and NOT IN comparisons.
type ColumnTuple = builder.ColumnTuple

// Direction is an ORDER BY direction; SQL expressions are not accepted here.
type Direction = builder.Direction

// NullsOrder controls explicit NULL placement in ORDER BY.
type NullsOrder = builder.NullsOrder

// DateUnit is a fixed date arithmetic unit.
type DateUnit = builder.DateUnit

// Scope transforms a query into a reusable query variant. Use Query.Scopes to
// apply one or more scopes in order.
type Scope = builder.Scope

// Merge builds a structured PostgreSQL MERGE statement.
type Merge = builder.Merge

// ModelField describes one persisted struct field discovered from lorm tags.
type ModelField = builder.ModelField

// ModelMeta is a metadata snapshot discovered from a model type.
type ModelMeta = builder.ModelMeta

// ModelAssociation describes a hasOne, hasMany, belongsTo or manyToMany relation.
type ModelAssociation = builder.ModelAssociation

// ModelKeyValue is one ordered primary-key value extracted from a model.
type ModelKeyValue = builder.ModelKeyValue

// FieldValueState distinguishes unselected, NULL, zero and present values.
type FieldValueState = builder.FieldValueState

// ModelFieldValue pairs a model field with its value state.
type ModelFieldValue = builder.ModelFieldValue

// TableNamer supplies a code-defined table name for Model and DescribeModel.
type TableNamer = builder.TableNamer

// ExplainOption selects a fixed EXPLAIN option.
type ExplainOption = dialect.ExplainOption

// NamedArg supplies a value for a :name placeholder in Raw or RawCondition.
type NamedArg = builder.NamedArg

// Identifier is a safely quoted identifier accepted by a controlled raw template.
type Identifier = builder.Identifier

// Dialect renders database-specific identifier quoting, placeholders and SELECT
// pagination. Implementations must be safe for concurrent use. Identifiers are
// validated by orm before QuoteIdentifier is called, one component at a time.
// Implementations are trusted SQL generators, not user-supplied request data.
//
// This first interface covers basic CRUD only. It does not imply support for
// database-specific upsert, RETURNING, locking or schema migration semantics.
type Dialect = dialect.Dialect

// Pagination distinguishes an unset limit/offset from an explicit zero.
type Pagination = dialect.Pagination

const (
	Asc               = builder.Asc
	Desc              = builder.Desc
	NullsDefault      = builder.NullsDefault
	NullsFirst        = builder.NullsFirst
	NullsLast         = builder.NullsLast
	DateYear          = builder.DateYear
	DateMonth         = builder.DateMonth
	DateDay           = builder.DateDay
	DateHour          = builder.DateHour
	DateMinute        = builder.DateMinute
	DateSecond        = builder.DateSecond
	ExplainAnalyze    = dialect.ExplainAnalyze
	ExplainVerbose    = dialect.ExplainVerbose
	ExplainCosts      = dialect.ExplainCosts
	ExplainFormatText = dialect.ExplainFormatText
	ExplainFormatJSON = dialect.ExplainFormatJSON
)

const (
	FieldUnselected = builder.FieldUnselected
	FieldNull       = builder.FieldNull
	FieldZero       = builder.FieldZero
	FieldPresent    = builder.FieldPresent
)

var (
	ErrInvalidSubquery        = ormerr.ErrInvalidSubquery
	ErrInvalidDialect         = ormerr.ErrInvalidDialect
	ErrMissingTable           = ormerr.ErrMissingTable
	ErrInvalidIdentifier      = ormerr.ErrInvalidIdentifier
	ErrInvalidExpression      = ormerr.ErrInvalidExpression
	ErrInvalidCondition       = ormerr.ErrInvalidCondition
	ErrInvalidPagination      = ormerr.ErrInvalidPagination
	ErrInvalidDirection       = ormerr.ErrInvalidDirection
	ErrInvalidValues          = ormerr.ErrInvalidValues
	ErrMissingWhere           = ormerr.ErrMissingWhere
	ErrUnsupportedClause      = ormerr.ErrUnsupportedClause
	ErrDestructiveMigration   = ormerr.ErrDestructiveMigration
	ErrInvalidConfig          = ormerr.ErrInvalidConfig
	ErrInvalidModel           = ormerr.ErrInvalidModel
	ErrMissingPrimaryKey      = ormerr.ErrMissingPrimaryKey
	ErrMissingKeyValue        = ormerr.ErrMissingKeyValue
	ErrInvalidConversion      = ormerr.ErrInvalidConversion
	ErrInvalidRow             = ormerr.ErrInvalidRow
	ErrDriverValue            = ormerr.ErrDriverValue
	ErrOptimisticConflict     = ormerr.ErrOptimisticConflict
	ErrOptimisticLockConflict = ormerr.ErrOptimisticConflict
)

// New creates a SQL builder without opening a database connection.
func New(d Dialect) *Query { return builder.New(d) }

// DescribeModel parses lorm tags without opening a database or executing SQL.
func DescribeModel(model any) (*ModelMeta, error) { return builder.DescribeModel(model) }

// NewMerge creates a structured MERGE builder without opening a connection.
func NewMerge(d Dialect) *Merge { return builder.NewMerge(d) }

// WhereScope creates a reusable scope that appends WHERE conditions.
func WhereScope(conditions ...Condition) Scope { return builder.WhereScope(conditions...) }

// Raw returns an explicit parameterized SQL expression template.
func Raw(template string, args ...any) Expr { return builder.Raw(template, args...) }

// RawExpr is an explicit alias for Raw.
func RawExpr(template string, args ...any) Expr { return builder.RawExpr(template, args...) }

// RawCondition returns an explicit parameterized predicate template.
func RawCondition(template string, args ...any) Condition {
	return builder.RawCondition(template, args...)
}

// Named creates a named value for a :name placeholder in a raw template.
func Named(name string, value any) NamedArg { return builder.Named(name, value) }

// Ident creates a safely quoted identifier for a raw template.
func Ident(name string) Identifier { return builder.Ident(name) }

// String expressions.
func Upper(value any) Expr                       { return builder.Upper(value) }
func Lower(value any) Expr                       { return builder.Lower(value) }
func Trim(value any) Expr                        { return builder.Trim(value) }
func Length(value any) Expr                      { return builder.Length(value) }
func Replace(value, oldValue, newValue any) Expr { return builder.Replace(value, oldValue, newValue) }
func Left(value, count any) Expr                 { return builder.Left(value, count) }
func Right(value, count any) Expr                { return builder.Right(value, count) }

// Date and time expressions.
func CurrentDate() Expr                             { return builder.CurrentDate() }
func CurrentTime() Expr                             { return builder.CurrentTime() }
func CurrentTimestamp() Expr                        { return builder.CurrentTimestamp() }
func DateAdd(value, amount any, unit DateUnit) Expr { return builder.DateAdd(value, amount, unit) }
func DateSub(value, amount any, unit DateUnit) Expr { return builder.DateSub(value, amount, unit) }

// JSON expressions.
func JSONExtract(value any, path string) Expr     { return builder.JSONExtract(value, path) }
func JSONExtractText(value any, path string) Expr { return builder.JSONExtractText(value, path) }
func JSONSet(value any, path string, replacement any) Expr {
	return builder.JSONSet(value, path, replacement)
}
func JSONContains(value, candidate any) Expr { return builder.JSONContains(value, candidate) }
func JSONExists(value any, path string) Expr { return builder.JSONExists(value, path) }
