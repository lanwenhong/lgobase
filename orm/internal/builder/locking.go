package builder

import (
	"fmt"

	"github.com/lanwenhong/lgobase/orm/dialect"
	"github.com/lanwenhong/lgobase/orm/internal/ormerr"
)

type lockMode uint8

const (
	lockNone lockMode = iota
	lockUpdate
	lockShare
)

type locking struct {
	mode       lockMode
	noWait     bool
	skipLocked bool
}

func (l locking) enabled() bool {
	return l.mode != lockNone || l.noWait || l.skipLocked
}

func (s *statement) hasLocking() bool {
	return s.lock.enabled() || (s.set != nil && s.set.hasLocking())
}

func (l locking) strength() dialect.LockingStrength {
	switch l.mode {
	case lockUpdate:
		return dialect.LockForUpdate
	case lockShare:
		return dialect.LockForShare
	default:
		return 0
	}
}

// ForUpdate locks selected rows for update. It returns a new query.
func (q *Query) ForUpdate() *Query {
	n := q.clone()
	n.stmt.lock.mode = lockUpdate
	return n
}

// ForShare takes a shared row lock on selected rows. It returns a new query.
func (q *Query) ForShare() *Query {
	n := q.clone()
	n.stmt.lock.mode = lockShare
	return n
}

// NoWait makes a row-locking SELECT fail immediately when a row is locked.
// It must be combined with ForUpdate or ForShare.
func (q *Query) NoWait() *Query {
	n := q.clone()
	n.stmt.lock.noWait = true
	return n
}

// SkipLocked makes a row-locking SELECT skip rows that cannot be locked.
// It must be combined with ForUpdate or ForShare.
func (q *Query) SkipLocked() *Query {
	n := q.clone()
	n.stmt.lock.skipLocked = true
	return n
}

func (s *statement) validateLocking() error {
	l := s.lock
	if !l.enabled() {
		return nil
	}
	if l.mode == lockNone {
		return fmt.Errorf("%w: NOWAIT or SKIP LOCKED requires FOR UPDATE or FOR SHARE", ormerr.ErrUnsupportedClause)
	}
	if l.noWait && l.skipLocked {
		return fmt.Errorf("%w: NOWAIT and SKIP LOCKED are mutually exclusive", ormerr.ErrUnsupportedClause)
	}
	if s.distinct {
		return fmt.Errorf("%w: row locking cannot be combined with DISTINCT", ormerr.ErrUnsupportedClause)
	}
	if len(s.groups) > 0 || s.having.node != nil {
		return fmt.Errorf("%w: row locking cannot be combined with GROUP BY or HAVING", ormerr.ErrUnsupportedClause)
	}
	for _, expr := range s.columns {
		if expr.aggregate {
			return fmt.Errorf("%w: row locking cannot be combined with aggregate projection", ormerr.ErrUnsupportedClause)
		}
		if expr.window {
			return fmt.Errorf("%w: row locking cannot be combined with window projection", ormerr.ErrUnsupportedClause)
		}
		if expr.windowCapable {
			return fmt.Errorf("%w: window function requires OVER before row locking", ormerr.ErrUnsupportedClause)
		}
	}
	return nil
}

func (b *compiler) locking(l locking) {
	if !l.enabled() || b.err != nil {
		return
	}
	d, ok := b.dialect.(dialect.LockingDialect)
	if !ok {
		b.fail(fmt.Errorf("%w: row locking is not supported by %s", ormerr.ErrUnsupportedClause, b.dialect.Name()))
		return
	}
	clause, err := d.BuildLocking(dialect.LockingClause{
		Strength:   l.strength(),
		NoWait:     l.noWait,
		SkipLocked: l.skipLocked,
	})
	if err != nil {
		b.fail(err)
		return
	}
	b.sql.WriteByte(' ')
	b.sql.WriteString(clause)
}
