package orm

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"

	"github.com/lanwenhong/lgobase/orm/internal/identifier"
)

var nestedSavepointSequence atomic.Uint64

// SavePointContext creates a validated database savepoint inside the
// transaction. Savepoint names are identifiers, never SQL fragments.
func (tx *Tx) SavePointContext(ctx context.Context, name string) error {
	return tx.execSavepointContext(ctx, name, "SAVEPOINT ")
}

// RollbackToContext rolls the transaction back to a validated savepoint.
func (tx *Tx) RollbackToContext(ctx context.Context, name string) error {
	return tx.execSavepointContext(ctx, name, "ROLLBACK TO SAVEPOINT ")
}

// ReleaseSavePointContext releases a validated savepoint.
func (tx *Tx) ReleaseSavePointContext(ctx context.Context, name string) error {
	return tx.execSavepointContext(ctx, name, "RELEASE SAVEPOINT ")
}

func (tx *Tx) execSavepointContext(ctx context.Context, name, prefix string) error {
	if err := tx.validateCall(ctx); err != nil {
		return err
	}
	if !identifier.ValidComponent(name) {
		return fmt.Errorf("%w: savepoint %q", ErrInvalidIdentifier, name)
	}
	quoted := tx.dialect.QuoteIdentifier(name)
	_, err := executeContextWithPlugins(ctx, tx.tx.Tx, tx.logger, tx.plugins, func() (string, []any, error) {
		return prefix + quoted, nil, nil
	})
	return err
}

// TransactionContext runs a nested transaction using a savepoint. A
// successful callback releases the savepoint. Callback errors and panics roll
// back to it while preserving the outer transaction.
func (tx *Tx) TransactionContext(ctx context.Context, fn func(*Tx) error) (err error) {
	if err := tx.validateCall(ctx); err != nil {
		return err
	}
	if fn == nil {
		return fmt.Errorf("%w: nil nested transaction callback", ErrInvalidConfig)
	}
	name := fmt.Sprintf("_orm_sp_%d", nestedSavepointSequence.Add(1))
	if err := tx.SavePointContext(ctx, name); err != nil {
		return err
	}
	defer func() {
		if recovered := recover(); recovered != nil {
			rollbackErr := tx.RollbackToContext(ctx, name)
			releaseErr := tx.ReleaseSavePointContext(ctx, name)
			if combined := joinTransactionErrors(rollbackErr, releaseErr); combined != nil {
				panic(joinTransactionPanic(recovered, combined))
			}
			panic(recovered)
		}
	}()
	if err := fn(tx); err != nil {
		rollbackErr := tx.RollbackToContext(ctx, name)
		releaseErr := tx.ReleaseSavePointContext(ctx, name)
		return joinTransactionErrors(err, rollbackErr, releaseErr)
	}
	return tx.ReleaseSavePointContext(ctx, name)
}

func joinTransactionErrors(errs ...error) error {
	var present []error
	for _, err := range errs {
		if err != nil {
			present = append(present, err)
		}
	}
	return errors.Join(present...)
}

func joinTransactionPanic(recovered any, extra error) any {
	if panicErr, ok := recovered.(error); ok {
		return errors.Join(panicErr, extra)
	}
	return errors.Join(fmt.Errorf("nested transaction panic: %v", recovered), extra)
}
