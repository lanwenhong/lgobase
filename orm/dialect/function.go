package dialect

// FunctionDialect supplies syntax for CAST, null-propagating concatenation
// and ROUND. The SQL type names are trusted dialect constants.
type FunctionDialect interface {
	FunctionSyntax() FunctionSyntax
}

// PatternSyntax identifies portable pattern-matching operators.
type PatternSyntax uint8

const (
	PatternPostgres PatternSyntax = iota + 1
	PatternMySQL
)

// PatternDialect renders case-insensitive LIKE and regular-expression comparisons.
type PatternDialect interface {
	PatternSyntax() PatternSyntax
}

// JSONSyntax identifies portable JSON expression grammar.
type JSONSyntax uint8

const (
	JSONPostgres JSONSyntax = iota + 1
	JSONMySQL
)

// JSONDialect renders JSON path, mutation, containment and existence expressions.
type JSONDialect interface {
	JSONSyntax() JSONSyntax
}

// DateAddSyntax identifies date arithmetic grammar.
type DateAddSyntax uint8

const (
	DateAddPostgres DateAddSyntax = iota + 1
	DateAddMySQL
)

// DateDialect renders portable date arithmetic.
type DateDialect interface {
	DateAddSyntax() DateAddSyntax
}

// StringLiteralDialect quotes a trusted string literal for grammar positions
// that cannot accept a parameter marker. The builder only uses this for the
// MySQL GROUP_CONCAT SEPARATOR clause after requiring a bound string value.
type StringLiteralDialect interface {
	QuoteStringLiteral(value string) (string, error)
}

// StringAggSyntax describes portable string aggregation grammar.
type StringAggSyntax struct {
	Name                 string
	DelimiterFirst       bool
	OrderBeforeDelimiter bool
	SeparatorKeyword     string
}

// FunctionSyntax describes the dialect-specific parts of scalar functions.
type FunctionSyntax struct {
	TextType, Int64Type, DateTimeType string
	StringAgg                         StringAggSyntax
	// ConcatWithPipes uses text casts and || instead of native CONCAT.
	ConcatWithPipes bool
	// RoundAsNumeric resolves PostgreSQL's numeric overload for ROUND.
	RoundAsNumeric bool
	// Optional cast targets for untyped numeric aggregate and COUNT inputs.
	AggregateNumericType, CountParamType string
}
