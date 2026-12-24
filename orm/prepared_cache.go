package orm

import (
	"container/list"
	"context"
	"database/sql"
	"fmt"
	"strings"
	"sync"
)

// statementCache owns statements created for automatic prepared execution.
// The cache is scoped to one DB or one transaction because a statement is
// bound to the pool/transaction that prepared it.
type statementCache struct {
	mu         sync.Mutex
	maxSize    int
	dialect    string
	items      map[string]*cachedStatement
	lru        *list.List
	closed     bool
	generation uint64
	hits       uint64
	misses     uint64
	evictions  uint64
}

type cachedStatement struct {
	key     string
	stmt    *sql.Stmt
	element *list.Element
}

// PreparedCacheStats is a cumulative snapshot of an automatic prepared
// statement cache. Hits, misses and evictions remain cumulative until the DB
// is closed. Size and Capacity describe the current cache state.
type PreparedCacheStats struct {
	Hits      uint64
	Misses    uint64
	Evictions uint64
	Size      int
	Capacity  int
}

func newStatementCache(maxSize int, dialect string) *statementCache {
	if maxSize == 0 {
		maxSize = DefaultPrepareCacheSize
	}
	if maxSize < 0 {
		maxSize = DefaultPrepareCacheSize
	}
	return &statementCache{
		maxSize: maxSize,
		dialect: strings.ToLower(strings.TrimSpace(dialect)),
		items:   make(map[string]*cachedStatement),
		lru:     list.New(),
	}
}

func (c *statementCache) key(text string) string {
	return c.dialect + "|" + text
}

func (c *statementCache) getOrPrepare(ctx context.Context, text string, prepare func(context.Context, string) (*sql.Stmt, error)) (*sql.Stmt, error) {
	if c == nil {
		return nil, fmt.Errorf("%w: nil prepared statement cache", ErrInvalidConfig)
	}
	key := c.key(text)
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil, fmt.Errorf("%w: prepared statement cache is closed", ErrInvalidConfig)
	}
	if item := c.items[key]; item != nil {
		c.hits++
		c.lru.MoveToFront(item.element)
		stmt := item.stmt
		c.mu.Unlock()
		return stmt, nil
	}
	generation := c.generation
	c.misses++
	c.mu.Unlock()

	stmt, err := prepare(ctx, text)
	if err != nil {
		return nil, err
	}
	if stmt == nil {
		return nil, fmt.Errorf("%w: driver returned nil prepared statement", ErrInvalidConfig)
	}

	var closeStmt *sql.Stmt
	var evicted *sql.Stmt
	c.mu.Lock()
	if c.closed {
		closeStmt = stmt
		c.mu.Unlock()
		_ = closeStmt.Close()
		return nil, fmt.Errorf("%w: prepared statement cache is closed", ErrInvalidConfig)
	}
	if generation != c.generation {
		c.mu.Unlock()
		_ = stmt.Close()
		return c.getOrPrepare(ctx, text, prepare)
	}
	// A concurrent miss may have prepared the same SQL while this goroutine
	// was outside the lock. Keep one statement and close the duplicate.
	if item := c.items[key]; item != nil {
		c.lru.MoveToFront(item.element)
		closeStmt = stmt
		stmt = item.stmt
		c.mu.Unlock()
		_ = closeStmt.Close()
		return stmt, nil
	}
	item := &cachedStatement{key: key, stmt: stmt}
	item.element = c.lru.PushFront(item)
	c.items[key] = item
	if c.lru.Len() > c.maxSize {
		oldest := c.lru.Back()
		if oldest != nil {
			removed := oldest.Value.(*cachedStatement)
			delete(c.items, removed.key)
			c.lru.Remove(oldest)
			evicted = removed.stmt
			c.evictions++
		}
	}
	c.mu.Unlock()
	if evicted != nil {
		_ = evicted.Close()
	}
	return stmt, nil
}

func (c *statementCache) Len() int {
	if c == nil {
		return 0
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.items)
}

func (c *statementCache) MaxSize() int {
	if c == nil {
		return 0
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.maxSize
}

func (c *statementCache) Stats() PreparedCacheStats {
	if c == nil {
		return PreparedCacheStats{}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return PreparedCacheStats{
		Hits:      c.hits,
		Misses:    c.misses,
		Evictions: c.evictions,
		Size:      len(c.items),
		Capacity:  c.maxSize,
	}
}

// Reset closes all current statements but leaves the cache available for
// subsequent execution.
func (c *statementCache) Reset() error {
	if c == nil {
		return nil
	}
	statements := c.detachStatements(false)
	var firstErr error
	for _, stmt := range statements {
		if err := stmt.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// Close permanently disables the cache and closes every owned statement.
func (c *statementCache) Close() error {
	if c == nil {
		return nil
	}
	statements := c.detachStatements(true)
	var firstErr error
	for _, stmt := range statements {
		if err := stmt.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

func (c *statementCache) detachStatements(closeCache bool) []*sql.Stmt {
	c.mu.Lock()
	defer c.mu.Unlock()
	if closeCache {
		c.closed = true
	}
	c.generation++
	statements := make([]*sql.Stmt, 0, len(c.items))
	for _, item := range c.items {
		statements = append(statements, item.stmt)
	}
	c.items = make(map[string]*cachedStatement)
	c.lru.Init()
	return statements
}

type sqlPreparer interface {
	PrepareContext(context.Context, string) (*sql.Stmt, error)
}

// cachedExecutor preserves the normal sqlExecutor contract while replacing
// only the statement acquisition step. SQL text still comes from the builder,
// and all values continue to be passed separately as bound parameters.
type cachedExecutor struct {
	cache    *statementCache
	preparer sqlPreparer
	fallback sqlExecutor
}

func (e cachedExecutor) statement(ctx context.Context, text string) (*sql.Stmt, error) {
	return e.cache.getOrPrepare(ctx, text, e.preparer.PrepareContext)
}

func (e cachedExecutor) QueryContext(ctx context.Context, text string, args ...any) (*sql.Rows, error) {
	stmt, err := e.statement(ctx, text)
	if err != nil {
		return nil, err
	}
	return stmt.QueryContext(ctx, args...)
}

func (e cachedExecutor) QueryRowContext(ctx context.Context, text string, args ...any) *sql.Row {
	stmt, err := e.statement(ctx, text)
	if err != nil {
		// sqlExecutor follows database/sql's QueryRowContext signature, which
		// reports errors from Row.Scan. Falling back preserves that contract when
		// the cache cannot prepare the statement.
		return e.fallback.QueryRowContext(ctx, text, args...)
	}
	return stmt.QueryRowContext(ctx, args...)
}

func (e cachedExecutor) ExecContext(ctx context.Context, text string, args ...any) (sql.Result, error) {
	stmt, err := e.statement(ctx, text)
	if err != nil {
		return nil, err
	}
	return stmt.ExecContext(ctx, args...)
}
