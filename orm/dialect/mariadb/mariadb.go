// Package mariadb implements MariaDB SQL rendering. It is intentionally
// separate from the Oracle MySQL dialect because several capabilities use
// different grammar or version rules even though both use the MySQL wire
// protocol.
package mariadb

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/lanwenhong/lgobase/orm/dialect"
	"github.com/lanwenhong/lgobase/orm/internal/ormerr"
)

// Dialect renders MariaDB identifiers, positional parameters and pagination.
// ServerVersion is optional. When present it must be a MariaDB major.minor.patch
// version and is used for features with a documented minimum version.
type Dialect struct {
	ServerVersion string
}

var (
	_ dialect.Dialect                     = Dialect{}
	_ dialect.SelectWildcardValidator     = Dialect{}
	_ dialect.InPaginationValidator       = Dialect{}
	_ dialect.IntersectExceptValidator    = Dialect{}
	_ dialect.LockingDialect              = Dialect{}
	_ dialect.LateralDialect              = Dialect{}
	_ dialect.FullOuterJoinDialect        = Dialect{}
	_ dialect.AssociationWriteDialect     = Dialect{}
	_ dialect.PatternDialect              = Dialect{}
	_ dialect.JSONDialect                 = Dialect{}
	_ dialect.DateDialect                 = Dialect{}
	_ dialect.NullOrderDialect            = Dialect{}
	_ dialect.AdvancedGroupingDialect     = Dialect{}
	_ dialect.DistinctOnDialect           = Dialect{}
	_ dialect.FilterDialect               = Dialect{}
	_ dialect.ReturningCapabilityDialect  = Dialect{}
	_ dialect.ReturningAssociationDialect = Dialect{}
	_ dialect.ReturningExpressionDialect  = Dialect{}
	_ dialect.ReplaceDialect              = Dialect{}
	_ dialect.SystemVersionedDialect      = Dialect{}
	_ dialect.UpsertDialect               = Dialect{}
	_ dialect.UpsertRowAliasDialect       = Dialect{}
	_ dialect.UpsertIncomingDialect       = Dialect{}
)

func (Dialect) Name() string                       { return "mariadb" }
func (Dialect) QuoteIdentifier(name string) string { return "`" + name + "`" }
func (Dialect) BindVar(int) string                 { return "?" }
func (Dialect) DefaultInsertSyntax() string        { return "() VALUES ()" }
func (Dialect) ReturningSupportedFor(operation dialect.ReturningOperation) bool {
	return operation == dialect.ReturningInsert || operation == dialect.ReturningDelete || operation == dialect.ReturningReplace
}

func (Dialect) ReplaceSupported() bool { return true }

func (d Dialect) BuildSystemTime(clause dialect.SystemTimeClause, bind func(any) string) (string, error) {
	if d.ServerVersion != "" {
		v, err := d.version()
		if err != nil {
			return "", err
		}
		if v[0] < 10 || (v[0] == 10 && v[1] < 3) {
			return "", fmt.Errorf("%w: system-versioned tables require MariaDB 10.3 or newer (target %s)", ormerr.ErrUnsupportedClause, d.ServerVersion)
		}
	}
	switch clause.Kind {
	case dialect.SystemTimeAsOf:
		return " FOR SYSTEM_TIME AS OF " + bind(clause.From), nil
	case dialect.SystemTimeBetween:
		return " FOR SYSTEM_TIME BETWEEN " + bind(clause.From) + " AND " + bind(clause.To), nil
	case dialect.SystemTimeFromTo:
		return " FOR SYSTEM_TIME FROM " + bind(clause.From) + " TO " + bind(clause.To), nil
	case dialect.SystemTimeAll:
		return " FOR SYSTEM_TIME ALL", nil
	default:
		return "", fmt.Errorf("%w: invalid system-time clause", ormerr.ErrUnsupportedClause)
	}
}

// MariaDB does not implement RETURNING for multi-table DELETE.  Keeping this
// capability separate from the operation check prevents a joined write from
// accidentally emitting a statement the server cannot parse.
func (Dialect) ReturningAssociationSupported(operation dialect.ReturningOperation) bool {
	return operation == dialect.ReturningInsert
}

// MariaDB's DML RETURNING projection is row-oriented. Aggregate functions are
// rejected, while scalar subqueries are allowed when they satisfy the normal
// Scalar contract of selecting one column.
func (Dialect) ReturningAggregatesSupported() bool { return false }
func (Dialect) ReturningSubqueriesSupported() bool { return true }

func (Dialect) RollupSyntax() dialect.RollupSyntax { return dialect.RollupWithRollup }

// MariaDB resolves unquoted column names case-insensitively for writes.
func (Dialect) UpdateColumnKey(name string) string { return strings.ToLower(name) }

func (d Dialect) ValidateWriteColumns(columns []string) error {
	seen := make(map[string]struct{}, len(columns))
	for _, column := range columns {
		key := d.UpdateColumnKey(column)
		if _, ok := seen[key]; ok {
			return fmt.Errorf("%w: mariadb duplicate write column %q", ormerr.ErrInvalidValues, column)
		}
		seen[key] = struct{}{}
	}
	return nil
}

// ValidateIntersectExcept checks the MariaDB version when one was supplied.
// INTERSECT and EXCEPT were introduced in MariaDB 10.3.
func (d Dialect) ValidateIntersectExcept() error {
	if d.ServerVersion == "" {
		return nil
	}
	v, err := d.version()
	if err != nil {
		return err
	}
	if v[0] < 10 || (v[0] == 10 && v[1] < 3) {
		return fmt.Errorf("%w: INTERSECT and EXCEPT require MariaDB 10.3 or newer (target %s)", ormerr.ErrUnsupportedClause, d.ServerVersion)
	}
	return nil
}

func (Dialect) ValidateLateral() error {
	return fmt.Errorf("%w: explicit LATERAL is not supported by the MariaDB dialect", ormerr.ErrUnsupportedClause)
}

func (Dialect) ValidateFullOuterJoin() error {
	return fmt.Errorf("%w: FULL OUTER JOIN is not supported by MariaDB", ormerr.ErrUnsupportedClause)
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
		return "", fmt.Errorf("%w: NUL in MariaDB string literal", ormerr.ErrInvalidValues)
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
		b.WriteByte('`')
		b.WriteString(index)
		b.WriteByte('`')
	}
	b.WriteByte(')')
	return b.String(), nil
}

// MariaDB uses a different statement-timeout hint. The current public ORM
// option is expressed in MySQL milliseconds, so reject it until a dedicated
// MariaDB seconds-based API is added instead of emitting misleading SQL.
func (Dialect) BuildMaxExecutionTimeHint(int) (string, error) {
	return "", fmt.Errorf("%w: MAX_EXECUTION_TIME is not a MariaDB hint", ormerr.ErrUnsupportedClause)
}

func (Dialect) BuildExplainPrefix(options []dialect.ExplainOption) (string, error) {
	if len(options) == 0 {
		return "EXPLAIN ", nil
	}
	var format string
	for _, option := range options {
		switch option {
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
		default:
			return "", fmt.Errorf("%w: MariaDB EXPLAIN option is not supported", ormerr.ErrUnsupportedClause)
		}
	}
	if format == "" {
		return "EXPLAIN ", nil
	}
	return "EXPLAIN FORMAT=" + format + " ", nil
}

// BuildLocking uses MariaDB's shared-lock spelling. MariaDB's public syntax
// does not guarantee NOWAIT/SKIP LOCKED for LOCK IN SHARE MODE, so those
// combinations are rejected until they are version-tested explicitly.
func (Dialect) BuildLocking(clause dialect.LockingClause) (string, error) {
	if clause.NoWait && clause.SkipLocked {
		return "", fmt.Errorf("%w: NOWAIT and SKIP LOCKED are mutually exclusive", ormerr.ErrUnsupportedClause)
	}
	switch clause.Strength {
	case dialect.LockForUpdate:
		strength := "FOR UPDATE"
		if clause.NoWait {
			strength += " NOWAIT"
		} else if clause.SkipLocked {
			strength += " SKIP LOCKED"
		}
		return strength, nil
	case dialect.LockForShare:
		if clause.NoWait || clause.SkipLocked {
			return "", fmt.Errorf("%w: MariaDB shared locks do not expose portable NOWAIT/SKIP LOCKED syntax", ormerr.ErrUnsupportedClause)
		}
		return "LOCK IN SHARE MODE", nil
	default:
		return "", fmt.Errorf("%w: invalid locking strength", ormerr.ErrUnsupportedClause)
	}
}

// MariaDB continues to use VALUES(column) for proposed values in an upsert.
func (Dialect) UpsertSyntax(bool) (dialect.UpsertSyntax, error) { return dialect.OnDuplicateKey, nil }
func (Dialect) UpsertRowAliasSupported() bool                   { return false }

func (d Dialect) UpsertIncoming(column string) string {
	return "VALUES(" + d.QuoteIdentifier(column) + ")"
}

func (d Dialect) ValidateSelectWildcard(index int) error {
	if index != 0 {
		return fmt.Errorf("%w: mariadb: bare * must be first in SELECT; use a qualified wildcard such as t.*", ormerr.ErrUnsupportedClause)
	}
	return nil
}

func (Dialect) ValidateInPagination(page dialect.Pagination) error {
	if page.HasLimit || page.HasOffset || page.HasFetch {
		return fmt.Errorf("%w: mariadb: LIMIT/OFFSET in an IN or NOT IN subquery; wrap the paginated query with FromSub", ormerr.ErrUnsupportedClause)
	}
	return nil
}

func (d Dialect) BuildPagination(page dialect.Pagination, bind func(any) string) (string, error) {
	if page.HasFetch {
		// Standard OFFSET/FETCH was added in MariaDB 10.6. An explicitly
		// configured older server must fail during build instead of receiving
		// syntax it cannot parse.
		if d.ServerVersion != "" {
			v, err := d.version()
			if err != nil {
				return "", err
			}
			if v[0] < 10 || (v[0] == 10 && v[1] < 6) {
				return "", fmt.Errorf("%w: OFFSET/FETCH requires MariaDB 10.6 or newer (target %s)", ormerr.ErrUnsupportedClause, d.ServerVersion)
			}
		}
		if page.HasLimit || page.Fetch < 0 || page.HasOffset && page.Offset < 0 {
			return "", ormerr.ErrInvalidPagination
		}
		clause := ""
		if page.HasOffset {
			clause += " OFFSET " + bind(page.Offset) + " ROWS"
		}
		if page.HasOffset {
			clause += " FETCH NEXT " + bind(page.Fetch) + " ROWS"
		} else {
			clause += " FETCH FIRST " + bind(page.Fetch) + " ROWS"
		}
		if page.FetchWithTies {
			clause += " WITH TIES"
		} else {
			clause += " ONLY"
		}
		return clause, nil
	}
	if page.HasLimit && page.Limit < 0 || page.HasOffset && page.Offset < 0 {
		return "", ormerr.ErrInvalidPagination
	}
	clause := ""
	if page.HasLimit {
		clause = " LIMIT " + bind(page.Limit)
	} else if page.HasOffset {
		clause = " LIMIT 18446744073709551615"
	}
	if page.HasOffset {
		clause += " OFFSET " + bind(page.Offset)
	}
	return clause, nil
}

func (Dialect) FunctionSyntax() dialect.FunctionSyntax {
	return dialect.FunctionSyntax{
		TextType: "CHAR", Int64Type: "SIGNED", DateTimeType: "DATETIME(6)",
		StringAgg: dialect.StringAggSyntax{Name: "GROUP_CONCAT", OrderBeforeDelimiter: true, SeparatorKeyword: " SEPARATOR "},
	}
}

func (d Dialect) version() ([3]uint64, error) {
	var out [3]uint64
	base, _, _ := strings.Cut(strings.TrimSpace(d.ServerVersion), "-")
	parts := strings.Split(base, ".")
	if len(parts) != 3 || strings.Contains(strings.ToLower(d.ServerVersion), "mysql") {
		return out, fmt.Errorf("%w: expected MariaDB major.minor.patch, got %q", ormerr.ErrInvalidDialect, d.ServerVersion)
	}
	for i, part := range parts {
		n, err := strconv.ParseUint(part, 10, 32)
		if err != nil {
			return out, fmt.Errorf("%w: invalid MariaDB version %q", ormerr.ErrInvalidDialect, d.ServerVersion)
		}
		out[i] = n
	}
	// Oracle MySQL versions use an 8.x major number.  MariaDB's supported
	// release line starts at 10.x, so reject a syntactically valid MySQL
	// version as an invalid dialect rather than reporting a feature gate.
	if out[0] < 10 {
		return out, fmt.Errorf("%w: expected MariaDB major.minor.patch, got %q", ormerr.ErrInvalidDialect, d.ServerVersion)
	}
	return out, nil
}
