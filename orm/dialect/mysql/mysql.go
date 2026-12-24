// Package mysql implements MySQL SQL rendering; it is not a database driver.
package mysql

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/lanwenhong/lgobase/orm/dialect"
	"github.com/lanwenhong/lgobase/orm/internal/ormerr"
)

// Dialect renders identifier quotes, positional parameters and MySQL pagination.
type Dialect struct {
	// ServerVersion optionally pins set operations and upserts to a MySQL
	// major.minor.patch release. Empty assumes MySQL 8.0.31 or newer.
	ServerVersion string
}

var (
	_ dialect.Dialect                  = Dialect{}
	_ dialect.SelectWildcardValidator  = Dialect{}
	_ dialect.InPaginationValidator    = Dialect{}
	_ dialect.IntersectExceptValidator = Dialect{}
	_ dialect.LockingDialect           = Dialect{}
	_ dialect.LateralDialect           = Dialect{}
	_ dialect.FullOuterJoinDialect     = Dialect{}
	_ dialect.AssociationWriteDialect  = Dialect{}
	_ dialect.PatternDialect           = Dialect{}
	_ dialect.JSONDialect              = Dialect{}
	_ dialect.DateDialect              = Dialect{}
	_ dialect.NullOrderDialect         = Dialect{}
	_ dialect.AdvancedGroupingDialect  = Dialect{}
	_ dialect.DistinctOnDialect        = Dialect{}
	_ dialect.FilterDialect            = Dialect{}
)

func (Dialect) Name() string                       { return "mysql" }
func (Dialect) QuoteIdentifier(name string) string { return "`" + name + "`" }
func (Dialect) BindVar(int) string                 { return "?" }
func (Dialect) DefaultInsertSyntax() string        { return "() VALUES ()" }
func (Dialect) ReturningSupported() bool           { return false }
func (Dialect) RollupSyntax() dialect.RollupSyntax { return dialect.RollupWithRollup }

// UpdateColumnKey accounts for MySQL's case-insensitive columns and
// left-to-right single-table UPDATE evaluation.
func (Dialect) UpdateColumnKey(name string) string { return strings.ToLower(name) }

// ValidateWriteColumns rejects assignments that would overwrite each other.
// MySQL resolves column names case-insensitively even when quoted.
func (d Dialect) ValidateWriteColumns(columns []string) error {
	if len(columns) < 2 {
		return nil
	}
	seen := make(map[string]struct{}, len(columns))
	for _, col := range columns {
		key := d.UpdateColumnKey(col)
		if _, duplicate := seen[key]; duplicate {
			return fmt.Errorf("%w: mysql duplicate write column %q", ormerr.ErrInvalidValues, col)
		}
		seen[key] = struct{}{}
	}
	return nil
}

// ValidateIntersectExcept checks the configured MySQL version without
// connecting to a server. Ignore build suffixes such as "-commercial".
func (d Dialect) ValidateIntersectExcept() error {
	return d.requireMySQL8(31, "INTERSECT and EXCEPT")
}

func (d Dialect) ValidateLateral() error {
	return d.requireMySQL8(14, "LATERAL")
}

func (Dialect) ValidateFullOuterJoin() error {
	return fmt.Errorf("%w: FULL OUTER JOIN is not supported by MySQL", ormerr.ErrUnsupportedClause)
}

func (Dialect) AssociationWriteSyntax() dialect.AssociationWriteSyntax {
	return dialect.AssociationMySQL
}

func (Dialect) PatternSyntax() dialect.PatternSyntax     { return dialect.PatternMySQL }
func (Dialect) JSONSyntax() dialect.JSONSyntax           { return dialect.JSONMySQL }
func (Dialect) DateAddSyntax() dialect.DateAddSyntax     { return dialect.DateAddMySQL }
func (Dialect) NullOrderSyntax() dialect.NullOrderSyntax { return dialect.NullOrderEmulated }
func (Dialect) AdvancedGroupingSupported() bool          { return false }
func (Dialect) DistinctOnSupported() bool                { return false }
func (Dialect) FilterSupported() bool                    { return false }

func (Dialect) QuoteStringLiteral(value string) (string, error) {
	if strings.IndexByte(value, 0) >= 0 {
		return "", fmt.Errorf("%w: NUL in MySQL string literal", ormerr.ErrInvalidValues)
	}
	value = strings.NewReplacer("\\", "\\\\", "'", "''").Replace(value)
	return "'" + value + "'", nil
}
func (Dialect) WritePaginationSupported() bool { return true }

func (Dialect) BuildIndexHint(kind dialect.IndexHintKind, indexes []string) (string, error) {
	if len(indexes) == 0 {
		return "", fmt.Errorf("%w: empty index hint", ormerr.ErrInvalidIdentifier)
	}
	var keyword string
	switch kind {
	case dialect.UseIndexHint:
		keyword = "USE INDEX"
	case dialect.ForceIndexHint:
		keyword = "FORCE INDEX"
	case dialect.IgnoreIndexHint:
		keyword = "IGNORE INDEX"
	default:
		return "", fmt.Errorf("%w: invalid index hint", ormerr.ErrUnsupportedClause)
	}
	var b strings.Builder
	b.WriteString(keyword)
	b.WriteString(" (")
	for i, index := range indexes {
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteString("`")
		b.WriteString(index)
		b.WriteString("`")
	}
	b.WriteByte(')')
	return b.String(), nil
}

func (Dialect) BuildMaxExecutionTimeHint(milliseconds int) (string, error) {
	if milliseconds < 0 {
		return "", fmt.Errorf("%w: negative max execution time", ormerr.ErrInvalidPagination)
	}
	return fmt.Sprintf("/*+ MAX_EXECUTION_TIME(%d) */", milliseconds), nil
}

func (Dialect) BuildExplainPrefix(options []dialect.ExplainOption) (string, error) {
	var format string
	analyze := false
	for _, option := range options {
		switch option {
		case dialect.ExplainAnalyze:
			if analyze {
				return "", fmt.Errorf("%w: duplicate EXPLAIN ANALYZE", ormerr.ErrUnsupportedClause)
			}
			analyze = true
		case dialect.ExplainFormatJSON:
			if format != "" {
				return "", fmt.Errorf("%w: duplicate EXPLAIN format", ormerr.ErrUnsupportedClause)
			}
			format = "JSON"
		case dialect.ExplainFormatText:
			if format != "" {
				return "", fmt.Errorf("%w: duplicate EXPLAIN format", ormerr.ErrUnsupportedClause)
			}
			format = "TRADITIONAL"
		case dialect.ExplainVerbose, dialect.ExplainCosts:
			return "", fmt.Errorf("%w: EXPLAIN option is not supported by MySQL", ormerr.ErrUnsupportedClause)
		default:
			return "", fmt.Errorf("%w: invalid EXPLAIN option", ormerr.ErrUnsupportedClause)
		}
	}
	if analyze {
		if format != "" {
			return "", fmt.Errorf("%w: MySQL does not combine ANALYZE with FORMAT", ormerr.ErrUnsupportedClause)
		}
		return "EXPLAIN ANALYZE ", nil
	}
	if format != "" {
		return "EXPLAIN FORMAT=" + format + " ", nil
	}
	return "EXPLAIN ", nil
}

// BuildLocking renders the InnoDB locking-read syntax shared by MySQL 8 and
// PostgreSQL. Version-specific behavior is left to the compatibility matrix.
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

// UpsertSyntax uses new-row aliases instead of the deprecated VALUES(col).
func (d Dialect) UpsertSyntax(needsRowAlias bool) (dialect.UpsertSyntax, error) {
	if needsRowAlias {
		if err := d.requireMySQL8(19, "upsert row aliases"); err != nil {
			return 0, err
		}
	}
	return dialect.OnDuplicateKey, nil
}

func (d Dialect) requireMySQL8(patch uint64, feature string) error {
	if d.ServerVersion == "" {
		return nil
	}
	base, _, _ := strings.Cut(d.ServerVersion, "-")
	parts := strings.Split(base, ".")
	if len(parts) != 3 || strings.Contains(strings.ToLower(d.ServerVersion), "mariadb") {
		return fmt.Errorf("%w: expected MySQL major.minor.patch, got %q", ormerr.ErrInvalidDialect, d.ServerVersion)
	}
	var v [3]uint64
	for i, part := range parts {
		n, err := strconv.ParseUint(part, 10, 32)
		if err != nil {
			return fmt.Errorf("%w: invalid MySQL version %q", ormerr.ErrInvalidDialect, d.ServerVersion)
		}
		v[i] = n
	}
	if v[0] < 8 || (v[0] == 8 && v[1] == 0 && v[2] < patch) {
		return fmt.Errorf("%w: %s require MySQL 8.0.%d or newer (target %s)", ormerr.ErrUnsupportedClause, feature, patch, d.ServerVersion)
	}
	return nil
}

// ValidateSelectWildcard checks the zero-based position of an unqualified *.
func (Dialect) ValidateSelectWildcard(index int) error {
	if index != 0 {
		return fmt.Errorf("%w: mysql: bare * must be first in SELECT; use a qualified wildcard such as t.*", ormerr.ErrUnsupportedClause)
	}
	return nil
}

// ValidateInPagination rejects LIMIT in the immediate IN/NOT IN subquery.
// OFFSET alone also emits a LIMIT in BuildPagination.
func (Dialect) ValidateInPagination(page dialect.Pagination) error {
	if page.HasLimit || page.HasOffset || page.HasFetch {
		return fmt.Errorf("%w: mysql: LIMIT/OFFSET in an IN or NOT IN subquery; wrap the paginated query with FromSub", ormerr.ErrUnsupportedClause)
	}
	return nil
}

func (Dialect) BuildPagination(page dialect.Pagination, bind func(any) string) (string, error) {
	if page.HasFetch || page.FetchWithTies {
		return "", fmt.Errorf("%w: FETCH pagination is not supported by MySQL", ormerr.ErrUnsupportedClause)
	}
	if page.HasLimit && page.Limit < 0 || page.HasOffset && page.Offset < 0 {
		return "", ormerr.ErrInvalidPagination
	}
	clause := ""
	if page.HasLimit {
		clause = " LIMIT " + bind(page.Limit)
	} else if page.HasOffset {
		// MySQL requires a limit when OFFSET is used. Its documented maximum
		// LIMIT value represents all remaining rows, without an extra parameter.
		clause = " LIMIT 18446744073709551615"
	}
	if page.HasOffset {
		clause += " OFFSET " + bind(page.Offset)
	}
	return clause, nil
}

// FunctionSyntax maps portable cast targets to MySQL CAST syntax.
func (Dialect) FunctionSyntax() dialect.FunctionSyntax {
	return dialect.FunctionSyntax{
		TextType: "CHAR", Int64Type: "SIGNED", DateTimeType: "DATETIME(6)",
		StringAgg: dialect.StringAggSyntax{Name: "GROUP_CONCAT", OrderBeforeDelimiter: true, SeparatorKeyword: " SEPARATOR "},
	}
}
