package orm

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sync/atomic"
	"time"

	"github.com/jmoiron/sqlx"
)

// RoutingConfig configures a primary database and optional read replicas.
// Writes always use Primary. Reads use Replicas in round-robin order unless
// ReadAfterWrite is still active. A non-zero ReadAfterWrite window keeps reads
// on Primary after a successful write to provide bounded read-after-write
// consistency.
type RoutingConfig struct {
	Primary                 *DB
	Replicas                []*DB
	ReadAfterWrite          time.Duration
	ReplicaRecoveryInterval time.Duration
}

const (
	defaultReplicaRecoveryInterval = 5 * time.Second
	defaultReplicaProbeTimeout     = time.Second
)

type replicaRoute struct {
	db      *DB
	healthy atomic.Bool
	probeAt atomic.Int64
	probing atomic.Bool
}

func (s *replicaRoute) markFailure(interval time.Duration) {
	s.healthy.Store(false)
	s.probeAt.Store(time.Now().Add(interval).UnixNano())
}

func (s *replicaRoute) tryRecover(ctx context.Context, interval time.Duration) bool {
	if s.healthy.Load() {
		return true
	}
	if time.Now().UnixNano() < s.probeAt.Load() || !s.probing.CompareAndSwap(false, true) {
		return false
	}
	defer s.probing.Store(false)
	probeCtx, cancel := context.WithTimeout(ctx, defaultReplicaProbeTimeout)
	err := s.db.Ping(probeCtx)
	cancel()
	if err == nil {
		s.probeAt.Store(0)
		s.healthy.Store(true)
		return true
	}
	s.probeAt.Store(time.Now().Add(interval).UnixNano())
	return false
}

// Router routes structured ORM operations between one primary and zero or more
// read replicas. It never accepts SQL text and therefore preserves the same
// SQL construction and parameter binding guarantees as DB.
type Router struct {
	primary          *DB
	replicas         []*replicaRoute
	recoveryInterval time.Duration
	next             atomic.Uint64
	lastWrite        atomic.Int64
	windowNS         atomic.Int64
}

// NewRouter creates a router with a one-second read-after-write consistency
// window. Use NewRouterWithConfig to choose a different window.
func NewRouter(primary *DB, replicas ...*DB) (*Router, error) {
	return NewRouterWithConfig(RoutingConfig{
		Primary:        primary,
		Replicas:       replicas,
		ReadAfterWrite: time.Second,
	})
}

// NewRouterWithConfig validates the primary and replicas and creates a router.
// All pools must use the same SQL dialect. Replica order is retained for
// deterministic round-robin selection.
func NewRouterWithConfig(config RoutingConfig) (*Router, error) {
	if config.Primary == nil || config.Primary.pool == nil {
		return nil, fmt.Errorf("%w: nil primary database", ErrInvalidConfig)
	}
	if err := validateDialect(config.Primary.dialect); err != nil {
		return nil, err
	}
	if config.ReadAfterWrite < 0 {
		return nil, fmt.Errorf("%w: negative read-after-write window", ErrInvalidConfig)
	}
	recoveryInterval := config.ReplicaRecoveryInterval
	if recoveryInterval == 0 {
		recoveryInterval = defaultReplicaRecoveryInterval
	}
	if recoveryInterval < 0 {
		return nil, fmt.Errorf("%w: negative replica recovery interval", ErrInvalidConfig)
	}
	seen := map[*DB]struct{}{config.Primary: {}}
	replicas := make([]*replicaRoute, 0, len(config.Replicas))
	for i, replica := range config.Replicas {
		if replica == nil || replica.pool == nil {
			return nil, fmt.Errorf("%w: nil replica at index %d", ErrInvalidConfig, i)
		}
		if err := validateDialect(replica.dialect); err != nil {
			return nil, err
		}
		if replica.dialect.Name() != config.Primary.dialect.Name() {
			return nil, fmt.Errorf("%w: replica %d dialect %q differs from primary %q", ErrInvalidConfig, i, replica.dialect.Name(), config.Primary.dialect.Name())
		}
		if _, ok := seen[replica]; ok {
			return nil, fmt.Errorf("%w: duplicate primary or replica pool at index %d", ErrInvalidConfig, i)
		}
		seen[replica] = struct{}{}
		state := &replicaRoute{db: replica}
		state.healthy.Store(true)
		replicas = append(replicas, state)
	}
	r := &Router{primary: config.Primary, replicas: replicas, recoveryInterval: recoveryInterval}
	r.windowNS.Store(int64(config.ReadAfterWrite))
	return r, nil
}

// Primary returns the configured primary database.
func (r *Router) Primary() *DB {
	if r == nil {
		return nil
	}
	return r.primary
}

// Replicas returns a copy of the configured replica list.
func (r *Router) Replicas() []*DB {
	if r == nil {
		return nil
	}
	replicas := make([]*DB, len(r.replicas))
	for i, replica := range r.replicas {
		replicas[i] = replica.db
	}
	return replicas
}

// ReplicaHealth reports the current runtime state of a read replica.
type ReplicaHealth struct {
	Index       int
	Healthy     bool
	NextProbeAt time.Time
}

// ReplicaHealth returns a snapshot of each configured replica. A failed
// replica remains configured and is eligible for lazy recovery probing.
func (r *Router) ReplicaHealth() []ReplicaHealth {
	if r == nil {
		return nil
	}
	result := make([]ReplicaHealth, len(r.replicas))
	for i, replica := range r.replicas {
		probeAt := replica.probeAt.Load()
		nextProbeAt := time.Time{}
		if probeAt > 0 {
			nextProbeAt = time.Unix(0, probeAt)
		}
		result[i] = ReplicaHealth{
			Index:       i,
			Healthy:     replica.healthy.Load(),
			NextProbeAt: nextProbeAt,
		}
	}
	return result
}

// ReadAfterWrite returns the currently configured consistency window.
func (r *Router) ReadAfterWrite() time.Duration {
	if r == nil {
		return 0
	}
	return time.Duration(r.windowNS.Load())
}

// SetReadAfterWrite updates the consistency window. It is safe to call while
// requests are running. Negative durations are rejected.
func (r *Router) SetReadAfterWrite(window time.Duration) error {
	if r == nil {
		return fmt.Errorf("%w: nil router", ErrInvalidConfig)
	}
	if window < 0 {
		return fmt.Errorf("%w: negative read-after-write window", ErrInvalidConfig)
	}
	r.windowNS.Store(int64(window))
	return nil
}

func (r *Router) primaryDB() (*DB, error) {
	if r == nil || r.primary == nil {
		return nil, fmt.Errorf("%w: nil router", ErrInvalidConfig)
	}
	return r.primary, nil
}

func (r *Router) readDB(ctx context.Context) (*DB, *replicaRoute, error) {
	primary, err := r.primaryDB()
	if err != nil {
		return nil, nil, err
	}
	if ctx == nil {
		return nil, nil, fmt.Errorf("%w: nil context", ErrInvalidConfig)
	}
	if len(r.replicas) == 0 {
		return primary, nil, nil
	}
	window := time.Duration(r.windowNS.Load())
	if window > 0 {
		last := r.lastWrite.Load()
		if last > 0 && time.Since(time.Unix(0, last)) < window {
			return primary, nil, nil
		}
	}
	idx := r.next.Add(1) - 1
	for offset := 0; offset < len(r.replicas); offset++ {
		replica := r.replicas[(idx+uint64(offset))%uint64(len(r.replicas))]
		if replica.healthy.Load() || replica.tryRecover(ctx, r.recoveryInterval) {
			return replica.db, replica, nil
		}
	}
	// A read can continue against the primary while every replica is out of
	// service. The configured replica entries remain intact for recovery probes.
	return primary, nil, nil
}

func (r *Router) markWrite() { r.lastWrite.Store(time.Now().UnixNano()) }

func (r *Router) observeReplicaFailure(ctx context.Context, replica *replicaRoute, err error) {
	if replica != nil && isReplicaConnectivityError(ctx, err) {
		replica.markFailure(r.recoveryInterval)
	}
}

func (r *Router) Dialect() Dialect {
	if r == nil || r.primary == nil {
		return nil
	}
	return r.primary.Dialect()
}

func (r *Router) NewQuery() *Query {
	if r == nil || r.primary == nil {
		return New(nil)
	}
	return r.primary.NewQuery()
}

func (r *Router) Model(model any) *Query {
	if r == nil || r.primary == nil {
		return New(nil).Model(model)
	}
	return r.primary.Model(model)
}

func (r *Router) DB() (*sql.DB, error) {
	primary, err := r.primaryDB()
	if err != nil {
		return nil, err
	}
	return primary.DB()
}

// SQLX returns the primary SQLX pool. Replica pools are available through
// Replicas and must be selected explicitly when SQLX-only operations are used.
func (r *Router) SQLX() (*sqlx.DB, error) {
	primary, err := r.primaryDB()
	if err != nil {
		return nil, err
	}
	return primary.SQLX()
}

func (r *Router) Ping(ctx context.Context) error {
	if ctx == nil {
		return fmt.Errorf("%w: nil context", ErrInvalidConfig)
	}
	primary, err := r.primaryDB()
	if err != nil {
		return err
	}
	if err := primary.Ping(ctx); err != nil {
		return err
	}
	for _, replica := range r.replicas {
		if err := replica.db.Ping(ctx); err != nil {
			r.observeReplicaFailure(ctx, replica, err)
			return err
		}
		replica.probeAt.Store(0)
		replica.healthy.Store(true)
	}
	return nil
}

func (r *Router) Close() error {
	if r == nil {
		return nil
	}
	var errs []error
	seen := map[*DB]struct{}{}
	databases := make([]*DB, 0, len(r.replicas)+1)
	databases = append(databases, r.primary)
	for _, replica := range r.replicas {
		databases = append(databases, replica.db)
	}
	for _, db := range databases {
		if db == nil {
			continue
		}
		if _, ok := seen[db]; ok {
			continue
		}
		seen[db] = struct{}{}
		if err := db.Close(); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// QueryContext routes a read to a replica or the primary during the
// read-after-write window.
func (r *Router) QueryContext(ctx context.Context, query *Query) (*Rows, error) {
	db, replica, err := r.readDB(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, query)
	if err != nil {
		r.observeReplicaFailure(ctx, replica, err)
	} else if rows != nil && replica != nil {
		trace := rows.trace
		rows.trace = func(count int64, resultErr error) {
			if trace != nil {
				trace(count, resultErr)
			}
			r.observeReplicaFailure(ctx, replica, resultErr)
		}
	}
	return rows, err
}
func (r *Router) QueryRowContext(ctx context.Context, query *Query) (*Row, error) {
	db, replica, err := r.readDB(ctx)
	if err != nil {
		return nil, err
	}
	row, err := db.QueryRowContext(ctx, query)
	if err != nil {
		r.observeReplicaFailure(ctx, replica, err)
	} else if row != nil && replica != nil {
		trace := row.trace
		row.trace = func(count int64, resultErr error) {
			if trace != nil {
				trace(count, resultErr)
			}
			r.observeReplicaFailure(ctx, replica, resultErr)
		}
	}
	return row, err
}

func (r *Router) ExecInsertContext(ctx context.Context, query *Query, rows ...map[string]any) (*Result, error) {
	db, err := r.primaryDB()
	if err != nil {
		return nil, err
	}
	result, err := db.ExecInsertContext(ctx, query, rows...)
	if err == nil {
		r.markWrite()
	}
	return result, err
}
func (r *Router) ExecInsertSelectContext(ctx context.Context, query *Query, columns []string, source *Query) (*Result, error) {
	db, err := r.primaryDB()
	if err != nil {
		return nil, err
	}
	result, err := db.ExecInsertSelectContext(ctx, query, columns, source)
	if err == nil {
		r.markWrite()
	}
	return result, err
}
func (r *Router) ExecUpdateContext(ctx context.Context, query *Query, values map[string]any) (*Result, error) {
	db, err := r.primaryDB()
	if err != nil {
		return nil, err
	}
	result, err := db.ExecUpdateContext(ctx, query, values)
	if err == nil {
		r.markWrite()
	}
	return result, err
}
func (r *Router) ExecUpdateExprContext(ctx context.Context, query *Query, values map[string]any) (*Result, error) {
	db, err := r.primaryDB()
	if err != nil {
		return nil, err
	}
	result, err := db.ExecUpdateExprContext(ctx, query, values)
	if err == nil {
		r.markWrite()
	}
	return result, err
}
func (r *Router) ExecDeleteContext(ctx context.Context, query *Query) (*Result, error) {
	db, err := r.primaryDB()
	if err != nil {
		return nil, err
	}
	result, err := db.ExecDeleteContext(ctx, query)
	if err == nil {
		r.markWrite()
	}
	return result, err
}
func (r *Router) ExecUpsertContext(ctx context.Context, upsert Upsert, rows ...map[string]any) (*Result, error) {
	db, err := r.primaryDB()
	if err != nil {
		return nil, err
	}
	result, err := db.ExecUpsertContext(ctx, upsert, rows...)
	if err == nil {
		r.markWrite()
	}
	return result, err
}

func (r *Router) QueryInsertContext(ctx context.Context, query *Query, rows ...map[string]any) (*Rows, error) {
	db, err := r.primaryDB()
	if err != nil {
		return nil, err
	}
	result, err := db.QueryInsertContext(ctx, query, rows...)
	if err == nil {
		r.markWrite()
	}
	return result, err
}
func (r *Router) QueryUpdateContext(ctx context.Context, query *Query, values map[string]any) (*Rows, error) {
	db, err := r.primaryDB()
	if err != nil {
		return nil, err
	}
	result, err := db.QueryUpdateContext(ctx, query, values)
	if err == nil {
		r.markWrite()
	}
	return result, err
}
func (r *Router) QueryUpdateExprContext(ctx context.Context, query *Query, values map[string]any) (*Rows, error) {
	db, err := r.primaryDB()
	if err != nil {
		return nil, err
	}
	result, err := db.QueryUpdateExprContext(ctx, query, values)
	if err == nil {
		r.markWrite()
	}
	return result, err
}
func (r *Router) QueryDeleteContext(ctx context.Context, query *Query) (*Rows, error) {
	db, err := r.primaryDB()
	if err != nil {
		return nil, err
	}
	result, err := db.QueryDeleteContext(ctx, query)
	if err == nil {
		r.markWrite()
	}
	return result, err
}
func (r *Router) QueryUpsertContext(ctx context.Context, upsert Upsert, rows ...map[string]any) (*Rows, error) {
	db, err := r.primaryDB()
	if err != nil {
		return nil, err
	}
	result, err := db.QueryUpsertContext(ctx, upsert, rows...)
	if err == nil {
		r.markWrite()
	}
	return result, err
}

func (r *Router) QueryRowInsertContext(ctx context.Context, query *Query, rows ...map[string]any) (*Row, error) {
	db, err := r.primaryDB()
	if err != nil {
		return nil, err
	}
	result, err := db.QueryRowInsertContext(ctx, query, rows...)
	if err == nil {
		r.markWrite()
	}
	return result, err
}
func (r *Router) QueryRowUpdateContext(ctx context.Context, query *Query, values map[string]any) (*Row, error) {
	db, err := r.primaryDB()
	if err != nil {
		return nil, err
	}
	result, err := db.QueryRowUpdateContext(ctx, query, values)
	if err == nil {
		r.markWrite()
	}
	return result, err
}
func (r *Router) QueryRowUpdateExprContext(ctx context.Context, query *Query, values map[string]any) (*Row, error) {
	db, err := r.primaryDB()
	if err != nil {
		return nil, err
	}
	result, err := db.QueryRowUpdateExprContext(ctx, query, values)
	if err == nil {
		r.markWrite()
	}
	return result, err
}
func (r *Router) QueryRowDeleteContext(ctx context.Context, query *Query) (*Row, error) {
	db, err := r.primaryDB()
	if err != nil {
		return nil, err
	}
	result, err := db.QueryRowDeleteContext(ctx, query)
	if err == nil {
		r.markWrite()
	}
	return result, err
}
func (r *Router) QueryRowUpsertContext(ctx context.Context, upsert Upsert, rows ...map[string]any) (*Row, error) {
	db, err := r.primaryDB()
	if err != nil {
		return nil, err
	}
	result, err := db.QueryRowUpsertContext(ctx, upsert, rows...)
	if err == nil {
		r.markWrite()
	}
	return result, err
}

func (r *Router) BeginTx(ctx context.Context, opts *sql.TxOptions) (*Tx, error) {
	db, err := r.primaryDB()
	if err != nil {
		return nil, err
	}
	tx, err := db.BeginTx(ctx, opts)
	if err != nil {
		return nil, err
	}
	tx.onCommit = r.markWrite
	return tx, nil
}
func (r *Router) TransactionContext(ctx context.Context, fn func(*Tx) error) error {
	db, err := r.primaryDB()
	if err != nil {
		return err
	}
	if err := db.TransactionContext(ctx, fn); err != nil {
		return err
	}
	// The callback may have issued writes through Tx. Marking after commit keeps
	// subsequent reads on the primary while replicas catch up.
	r.markWrite()
	return nil
}

func (r *Router) ScanContext(ctx context.Context, query *Query, dest any) error {
	db, replica, err := r.readDB(ctx)
	if err != nil {
		return err
	}
	if query == nil {
		query = db.Model(dest)
	}
	err = db.ScanContext(ctx, query, dest)
	r.observeReplicaFailure(ctx, replica, err)
	return err
}
func (r *Router) FindContext(ctx context.Context, query *Query, dest any) error {
	return r.ScanContext(ctx, query, dest)
}

// PreloadContext routes the parent and batched association reads through the
// same selected read pool.
func (r *Router) PreloadContext(ctx context.Context, query *Query, dest any, associations ...string) error {
	db, replica, err := r.readDB(ctx)
	if err != nil {
		return err
	}
	err = db.PreloadContext(ctx, query, dest, associations...)
	r.observeReplicaFailure(ctx, replica, err)
	return err
}
func (r *Router) FirstContext(ctx context.Context, query *Query, dest any) error {
	db, replica, err := r.readDB(ctx)
	if err != nil {
		return err
	}
	if query == nil {
		query = db.Model(dest)
	}
	err = db.FirstContext(ctx, query, dest)
	r.observeReplicaFailure(ctx, replica, err)
	return err
}
func (r *Router) LastContext(ctx context.Context, query *Query, dest any) error {
	db, replica, err := r.readDB(ctx)
	if err != nil {
		return err
	}
	if query == nil {
		query = db.Model(dest)
	}
	err = db.LastContext(ctx, query, dest)
	r.observeReplicaFailure(ctx, replica, err)
	return err
}
func (r *Router) TakeContext(ctx context.Context, query *Query, dest any) error {
	db, replica, err := r.readDB(ctx)
	if err != nil {
		return err
	}
	if query == nil {
		query = db.Model(dest)
	}
	err = db.TakeContext(ctx, query, dest)
	r.observeReplicaFailure(ctx, replica, err)
	return err
}
func (r *Router) CountContext(ctx context.Context, query *Query) (int64, error) {
	db, replica, err := r.readDB(ctx)
	if err != nil {
		return 0, err
	}
	count, err := db.CountContext(ctx, query)
	r.observeReplicaFailure(ctx, replica, err)
	return count, err
}
func (r *Router) PluckContext(ctx context.Context, query *Query, column string, dest any) error {
	db, replica, err := r.readDB(ctx)
	if err != nil {
		return err
	}
	err = db.PluckContext(ctx, query, column, dest)
	r.observeReplicaFailure(ctx, replica, err)
	return err
}
func (r *Router) FindInBatchesContext(ctx context.Context, query *Query, dest any, batchSize int, callback func(batch int, dest any) error) error {
	db, replica, err := r.readDB(ctx)
	if err != nil {
		return err
	}
	if query == nil {
		query = db.Model(dest)
	}
	err = db.FindInBatchesContext(ctx, query, dest, batchSize, callback)
	r.observeReplicaFailure(ctx, replica, err)
	return err
}

func (r *Router) CreateContext(ctx context.Context, model any, columns ...string) (*Result, error) {
	db, err := r.primaryDB()
	if err != nil {
		return nil, err
	}
	result, err := db.CreateContext(ctx, model, columns...)
	if err == nil {
		r.markWrite()
	}
	return result, err
}
func (r *Router) UpdateModelContext(ctx context.Context, query *Query, model any, columns ...string) (*Result, error) {
	db, err := r.primaryDB()
	if err != nil {
		return nil, err
	}
	result, err := db.UpdateModelContext(ctx, query, model, columns...)
	if err == nil {
		r.markWrite()
	}
	return result, err
}
func (r *Router) UpdateModelOptimisticContext(ctx context.Context, query *Query, model any, columns ...string) (*Result, error) {
	db, err := r.primaryDB()
	if err != nil {
		return nil, err
	}
	result, err := db.UpdateModelOptimisticContext(ctx, query, model, columns...)
	if err == nil {
		r.markWrite()
	}
	return result, err
}
func (r *Router) UpdateModelWithVersionContext(ctx context.Context, query *Query, model any, columns ...string) (*Result, error) {
	db, err := r.primaryDB()
	if err != nil {
		return nil, err
	}
	result, err := db.UpdateModelWithVersionContext(ctx, query, model, columns...)
	if err == nil {
		r.markWrite()
	}
	return result, err
}
func (r *Router) DeleteModelContext(ctx context.Context, query *Query, model any) (*Result, error) {
	db, err := r.primaryDB()
	if err != nil {
		return nil, err
	}
	result, err := db.DeleteModelContext(ctx, query, model)
	if err == nil {
		r.markWrite()
	}
	return result, err
}
func (r *Router) RestoreModelContext(ctx context.Context, query *Query, model any) (*Result, error) {
	db, err := r.primaryDB()
	if err != nil {
		return nil, err
	}
	result, err := db.RestoreModelContext(ctx, query, model)
	if err == nil {
		r.markWrite()
	}
	return result, err
}
func (r *Router) CreateInBatchesContext(ctx context.Context, models any, batchSize int, columns ...string) (int64, error) {
	db, err := r.primaryDB()
	if err != nil {
		return 0, err
	}
	result, err := db.CreateInBatchesContext(ctx, models, batchSize, columns...)
	if err == nil && result > 0 {
		r.markWrite()
	}
	return result, err
}

func (r *Router) TableForMonth(base string, at time.Time) (*Query, error) {
	db, err := r.primaryDB()
	if err != nil {
		return nil, err
	}
	return db.TableForMonth(base, at)
}
