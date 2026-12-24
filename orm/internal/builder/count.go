package builder

import (
	"github.com/lanwenhong/lgobase/orm/dialect"
	"github.com/lanwenhong/lgobase/orm/internal/ormerr"
)

// BuildCount compiles a count over this query. Pagination and final ordering
// are omitted so callers receive the total matching rows. DISTINCT, GROUP BY,
// HAVING and set operations are counted through a derived table, preserving
// their row semantics.
func (q *Query) BuildCount() (string, []any, error) {
	if q == nil {
		return "", nil, ormerr.ErrInvalidDialect
	}
	if err := q.validate(); err != nil {
		return "", nil, err
	}
	needsDerived := q.stmt.distinct || len(q.stmt.distinctOn) > 0 || q.stmt.set != nil ||
		len(q.stmt.groups) > 0 || len(q.stmt.groupingSets) > 0 || len(q.stmt.cube) > 0 || q.stmt.having.node != nil
	if needsDerived {
		inner := q.clone()
		inner.stmt.orders = nil
		inner.stmt.page = dialect.Pagination{}
		inner.stmt.lock = locking{}
		outer := New(q.dialect)
		outer.stmt.source = source{sub: inner, alias: "lorm_count"}
		outer.stmt.columns = []Expr{Col("*").Count()}
		return outer.BuildSelect()
	}
	count := q.clone()
	count.stmt.columns = []Expr{Col("*").Count()}
	count.stmt.distinct = false
	count.stmt.distinctOn = nil
	count.stmt.orders = nil
	count.stmt.page = dialect.Pagination{}
	count.stmt.lock = locking{}
	return count.BuildSelect()
}
