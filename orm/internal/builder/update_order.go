package builder

import (
	"fmt"
	"strings"

	"github.com/lanwenhong/lgobase/orm/dialect"
	"github.com/lanwenhong/lgobase/orm/internal/ormerr"
)

// A reader must run before the assignment whose old value it uses. For
// example, SET previous = balance, balance = balance - ? works on both
// sequential and simultaneous engines. A swap has no such ordering.
func orderAssignments(d dialect.SequentialUpdateDialect, table string, columns []string, assignments map[string]Expr) ([]string, error) {
	targets := make(map[string]int, len(columns))
	for i, col := range columns {
		targets[d.UpdateColumnKey(col)] = i
	}
	readers := make([][]int, len(columns))
	tableName := table[strings.LastIndexByte(table, '.')+1:]

	// Reuse the expression compiler so references inside CASE predicates and
	// nested expressions follow the same rules as the SQL actually emitted.
	// The probe's SQL and binds never enter the statement's argument list.
	for i, col := range columns {
		e := assignments[col]
		if _, bound := e.node.(*boundValue); bound {
			continue
		}
		probe := compiler{dialect: d}
		probe.readColumn = func(name string) {
			if dot := strings.LastIndexByte(name, '.'); dot >= 0 {
				qualifier := name[:dot]
				if !strings.EqualFold(qualifier, tableName) && !strings.EqualFold(qualifier, table) {
					return
				}
				name = name[dot+1:]
			}
			// Without schema metadata an unqualified subquery column might
			// refer to the outer row. Conservatively treat it as a possible read.
			if j, ok := targets[d.UpdateColumnKey(name)]; ok && j != i {
				readers[j] = append(readers[j], i)
			}
		}
		probe.expression(e)
		if probe.err != nil {
			return nil, probe.err
		}
	}

	// Visit the sorted targets and their readers in deterministic order.
	const (
		visiting = 1
		done     = 2
	)
	state := make([]byte, len(columns))
	result := make([]string, 0, len(columns))
	var visit func(int) error
	visit = func(i int) error {
		switch state[i] {
		case visiting:
			return fmt.Errorf("%w: %s: cyclic SET references involving %q", ormerr.ErrUnsupportedClause, d.Name(), columns[i])
		case done:
			return nil
		}
		state[i] = visiting
		for _, reader := range readers[i] {
			if err := visit(reader); err != nil {
				return err
			}
		}
		state[i] = done
		result = append(result, columns[i])
		return nil
	}
	for i := range columns {
		if err := visit(i); err != nil {
			return nil, err
		}
	}
	return result, nil
}
