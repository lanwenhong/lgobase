// Package postgres implements PostgreSQL SQL rendering, without a driver.
package postgres

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/lanwenhong/lgobase/orm/dialect"
	"github.com/lanwenhong/lgobase/orm/internal/ormerr"
)

// Dialect renders PostgreSQL identifier quotes, numbered binds and pagination.
// ServerVersion optionally pins version-sensitive capabilities. An empty value
// preserves the historical behavior and assumes a current PostgreSQL release.
type Dialect struct {
	ServerVersion string
}

var (
	_ dialect.Dialect                 = Dialect{}
	_ dialect.LockingDialect          = Dialect{}
	_ dialect.LateralDialect          = Dialect{}
	_ dialect.FullOuterJoinDialect    = Dialect{}
	_ dialect.AssociationWriteDialect = Dialect{}
	_ dialect.PatternDialect          = Dialect{}
	_ dialect.JSONDialect             = Dialect{}
	_ dialect.DateDialect             = Dialect{}
	_ dialect.NullOrderDialect        = Dialect{}
	_ dialect.AdvancedGroupingDialect = Dialect{}
	_ dialect.DistinctOnDialect       = Dialect{}
	_ dialect.FilterDialect           = Dialect{}
)

func (Dialect) Name() string                       { return "postgres" }
func (Dialect) QuoteIdentifier(name string) string { return `"` + name + `"` }
func (Dialect) BindVar(index int) string           { return "$" + strconv.Itoa(index) }
func (Dialect) DefaultInsertSyntax() string        { return "DEFAULT VALUES" }
func (Dialect) ReturningSupported() bool           { return true }
func (Dialect) RollupSyntax() dialect.RollupSyntax { return dialect.RollupFunction }
func (Dialect) ValidateLateral() error             { return nil }
func (Dialect) ValidateFullOuterJoin() error       { return nil }
func (Dialect) AssociationWriteSyntax() dialect.AssociationWriteSyntax {
	return dialect.AssociationPostgres
}

func (Dialect) PatternSyntax() dialect.PatternSyntax     { return dialect.PatternPostgres }
func (Dialect) JSONSyntax() dialect.JSONSyntax           { return dialect.JSONPostgres }
func (Dialect) DateAddSyntax() dialect.DateAddSyntax     { return dialect.DateAddPostgres }
func (Dialect) NullOrderSyntax() dialect.NullOrderSyntax { return dialect.NullOrderNative }
func (Dialect) AdvancedGroupingSupported() bool          { return true }
func (Dialect) DistinctOnSupported() bool                { return true }
func (Dialect) FilterSupported() bool                    { return true }
func (d Dialect) MergeSupported() bool {
	if strings.TrimSpace(d.ServerVersion) == "" {
		return true
	}
	major, ok := postgresMajorVersion(d.ServerVersion)
	return ok && major >= 15
}

func postgresMajorVersion(version string) (int, bool) {
	for _, field := range strings.Fields(version) {
		if field == "" || field[0] < '0' || field[0] > '9' {
			continue
		}
		majorText := strings.SplitN(field, ".", 2)[0]
		major, err := strconv.Atoi(majorText)
		return major, err == nil
	}
	return 0, false
}

func (Dialect) BuildExplainPrefix(options []dialect.ExplainOption) (string, error) {
	parts := make([]string, 0, len(options))
	seen := make(map[dialect.ExplainOption]bool, len(options))
	format := false
	for _, option := range options {
		if option < dialect.ExplainAnalyze || option > dialect.ExplainFormatJSON || seen[option] {
			return "", fmt.Errorf("%w: invalid or duplicate EXPLAIN option", ormerr.ErrUnsupportedClause)
		}
		seen[option] = true
		switch option {
		case dialect.ExplainAnalyze:
			parts = append(parts, "ANALYZE")
		case dialect.ExplainVerbose:
			parts = append(parts, "VERBOSE")
		case dialect.ExplainCosts:
			parts = append(parts, "COSTS")
		case dialect.ExplainFormatText:
			if format {
				return "", fmt.Errorf("%w: duplicate EXPLAIN format", ormerr.ErrUnsupportedClause)
			}
			format = true
			parts = append(parts, "FORMAT TEXT")
		case dialect.ExplainFormatJSON:
			if format {
				return "", fmt.Errorf("%w: duplicate EXPLAIN format", ormerr.ErrUnsupportedClause)
			}
			format = true
			parts = append(parts, "FORMAT JSON")
		}
	}
	if len(parts) == 0 {
		return "EXPLAIN ", nil
	}
	return "EXPLAIN (" + strings.Join(parts, ", ") + ") ", nil
}

// BuildLocking renders PostgreSQL's SELECT row-locking syntax.
func (Dialect) BuildLocking(clause dialect.LockingClause) (string, error) {
	var strength string
	switch clause.Strength {
	case dialect.LockForUpdate:
		strength = "FOR UPDATE"
	case dialect.LockForShare:
		strength = "FOR SHARE"
	default:
		return "", fmt.Errorf("%w: invalid locking strength", ormerr.ErrUnsupportedClause)
	}
	if clause.NoWait && clause.SkipLocked {
		return "", fmt.Errorf("%w: NOWAIT and SKIP LOCKED are mutually exclusive", ormerr.ErrUnsupportedClause)
	}
	if clause.NoWait {
		strength += " NOWAIT"
	} else if clause.SkipLocked {
		strength += " SKIP LOCKED"
	}
	return strength, nil
}

// ValidateIdentifier prevents PostgreSQL from silently resolving a longer
// name to a different object with the same first 63 bytes (default NAMEDATALEN).
func (Dialect) ValidateIdentifier(name string) error {
	if len(name) > 63 {
		return fmt.Errorf("%w: postgres identifier exceeds 63 bytes", ormerr.ErrInvalidIdentifier)
	}
	return nil
}

func (Dialect) BuildPagination(page dialect.Pagination, bind func(any) string) (string, error) {
	if page.HasFetch || page.FetchWithTies {
		return "", fmt.Errorf("%w: FETCH pagination is not supported by the PostgreSQL dialect", ormerr.ErrUnsupportedClause)
	}
	if page.HasLimit && page.Limit < 0 || page.HasOffset && page.Offset < 0 {
		return "", ormerr.ErrInvalidPagination
	}
	clause := ""
	if page.HasLimit {
		clause = " LIMIT " + bind(page.Limit)
	}
	if page.HasOffset {
		clause += " OFFSET " + bind(page.Offset)
	}
	return clause, nil
}

// FunctionSyntax avoids PostgreSQL CONCAT's NULL skipping and resolves ROUND
// for both numeric and floating-point inputs, including untyped parameters.
func (Dialect) FunctionSyntax() dialect.FunctionSyntax {
	return dialect.FunctionSyntax{
		TextType: "TEXT", Int64Type: "BIGINT", DateTimeType: "TIMESTAMP(6)",
		ConcatWithPipes: true, RoundAsNumeric: true,
		AggregateNumericType: "NUMERIC", CountParamType: "TEXT",
		StringAgg: dialect.StringAggSyntax{Name: "STRING_AGG", DelimiterFirst: true},
	}
}

// UpsertSyntax uses PostgreSQL's ON CONFLICT and EXCLUDED row.
func (Dialect) UpsertSyntax(bool) (dialect.UpsertSyntax, error) {
	return dialect.OnConflict, nil
}
