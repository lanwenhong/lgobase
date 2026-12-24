package orm

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"
)

// Plugin is a named ORM extension. Plugins are initialized in registration
// order and duplicate names are rejected.
type Plugin interface {
	Name() string
}

// PluginInitializer receives the database after its pool has been opened and
// pinged. Initialization errors stop registration and are returned unchanged.
type PluginInitializer interface {
	Initialize(context.Context, *DB) error
}

// ExecutionKind identifies the database/sql operation that is being observed.
// The value describes the driver call, not whether the statement is a read or
// write. QueryRow is separate because database/sql defers its row error until
// Scan.
type ExecutionKind string

const (
	ExecutionKindExec     ExecutionKind = "exec"
	ExecutionKindQuery    ExecutionKind = "query"
	ExecutionKindQueryRow ExecutionKind = "query_row"
)

// ExecutionEvent describes one parameterized execution. SQL and arguments are
// snapshots for trusted plugins. Mutating them never changes the statement
// sent to database/sql.
type ExecutionEvent struct {
	Kind      ExecutionKind
	SQL       string
	Args      []any
	StartedAt time.Time
	Rows      int64
}

// ExecutionPlugin observes or rejects execution. BeforeExecute runs in
// registration order. AfterExecute runs in reverse registration order.
type ExecutionPlugin interface {
	BeforeExecute(context.Context, *ExecutionEvent) error
	AfterExecute(context.Context, *ExecutionEvent, error) error
}

type pluginRegistry struct {
	mu         sync.RWMutex
	registerMu sync.Mutex
	plugins    []Plugin
	execution  atomic.Bool
}

func newPluginRegistry() *pluginRegistry { return &pluginRegistry{} }

func (r *pluginRegistry) register(ctx context.Context, db *DB, plugin Plugin) error {
	// Registration and initialization are one ordered operation. A separate
	// mutex keeps an initializer free to inspect or use the DB without holding
	// the snapshot lock, while preventing a concurrent execution from seeing a
	// plugin before its initializer has completed.
	r.registerMu.Lock()
	defer r.registerMu.Unlock()

	if plugin == nil {
		return fmt.Errorf("%w: nil plugin", ErrInvalidConfig)
	}
	name := plugin.Name()
	if name == "" {
		return fmt.Errorf("%w: plugin name is empty", ErrInvalidConfig)
	}
	r.mu.Lock()
	for _, existing := range r.plugins {
		if existing.Name() == name {
			r.mu.Unlock()
			return fmt.Errorf("%w: duplicate plugin %q", ErrInvalidConfig, name)
		}
	}
	r.mu.Unlock()
	if initializer, ok := plugin.(PluginInitializer); ok {
		if err := initializer.Initialize(ctx, db); err != nil {
			return err
		}
	}
	r.mu.Lock()
	// The registration mutex makes this check stable with respect to other
	// registrations. Keep the duplicate check here as well so a registry is
	// safe if it is ever populated by a different internal path.
	for _, existing := range r.plugins {
		if existing.Name() == name {
			r.mu.Unlock()
			return fmt.Errorf("%w: duplicate plugin %q", ErrInvalidConfig, name)
		}
	}
	r.plugins = append(r.plugins, plugin)
	if _, ok := plugin.(ExecutionPlugin); ok {
		r.execution.Store(true)
	}
	r.mu.Unlock()
	return nil
}

func (r *pluginRegistry) hasExecutionPlugins() bool {
	return r != nil && r.execution.Load()
}

func (r *pluginRegistry) snapshot() []Plugin {
	if r == nil {
		return nil
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	return append([]Plugin(nil), r.plugins...)
}

func (r *pluginRegistry) before(ctx context.Context, event *ExecutionEvent) error {
	for _, plugin := range r.snapshot() {
		if hook, ok := plugin.(ExecutionPlugin); ok {
			if err := hook.BeforeExecute(ctx, event); err != nil {
				return err
			}
		}
	}
	return nil
}

func (r *pluginRegistry) after(ctx context.Context, event *ExecutionEvent, executionErr error) error {
	plugins := r.snapshot()
	var hookErr error
	for i := len(plugins) - 1; i >= 0; i-- {
		if hook, ok := plugins[i].(ExecutionPlugin); ok {
			if err := hook.AfterExecute(ctx, event, executionErr); err != nil {
				hookErr = joinPluginErrors(hookErr, err)
			}
		}
	}
	return hookErr
}

func joinPluginErrors(first, second error) error {
	if first == nil {
		return second
	}
	if second == nil {
		return first
	}
	return errors.Join(first, second)
}

func (r *pluginRegistry) execute(ctx context.Context, event *ExecutionEvent, run func() error) error {
	if err := r.before(ctx, event); err != nil {
		return err
	}
	executionErr := run()
	afterErr := r.after(ctx, event, executionErr)
	return joinPluginErrors(executionErr, afterErr)
}
