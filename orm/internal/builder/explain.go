package builder

import (
	"fmt"

	"github.com/lanwenhong/lgobase/orm/dialect"
	"github.com/lanwenhong/lgobase/orm/internal/ormerr"
)

// BuildExplain compiles a SELECT with a dialect-safe EXPLAIN prefix. It never
// executes the statement. Values remain bound in the same order as the query.
func (q *Query) BuildExplain(options ...dialect.ExplainOption) (string, []any, error) {
	if q != nil && (len(q.stmt.updateJoins) > 0 || len(q.stmt.deleteJoins) > 0) {
		return "", nil, fmt.Errorf("%w: joined write cannot be explained as SELECT", ormerr.ErrUnsupportedClause)
	}
	b, err := q.compiler()
	if err != nil {
		return "", nil, err
	}
	prefix := "EXPLAIN "
	if len(options) > 0 {
		d, ok := b.dialect.(dialect.ExplainDialect)
		if !ok {
			return "", nil, fmt.Errorf("%w: EXPLAIN options are not supported by %s", ormerr.ErrUnsupportedClause, b.dialect.Name())
		}
		prefix, err = d.BuildExplainPrefix(options)
		if err != nil {
			return "", nil, err
		}
	}
	b.sql.WriteString(prefix)
	b.withClause(&q.stmt)
	b.selectStatement(&q.stmt)
	return b.result()
}
