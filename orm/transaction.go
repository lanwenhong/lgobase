package orm

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// TransactionContext runs fn in a new transaction. A nil callback is rejected
// before opening a connection. Callback errors roll back and are returned. A
// successful callback commits. Panics roll back and are re-panicked.
func (db *DB) TransactionContext(ctx context.Context, fn func(*Tx) error) (err error) {
	if err := db.validateCall(ctx); err != nil {
		return err
	}
	if fn == nil {
		return fmt.Errorf("%w: nil transaction callback", ErrInvalidConfig)
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() {
		if recovered := recover(); recovered != nil {
			rollbackErr := tx.Rollback()
			if rollbackErr != nil && !errors.Is(rollbackErr, sql.ErrTxDone) {
				if panicErr, ok := recovered.(error); ok {
					panic(errors.Join(panicErr, rollbackErr))
				}
				panic(errors.Join(fmt.Errorf("transaction callback panic: %v", recovered), rollbackErr))
			}
			panic(recovered)
		}
	}()
	if err := fn(tx); err != nil {
		if rollbackErr := tx.Rollback(); rollbackErr != nil {
			return errors.Join(err, rollbackErr)
		}
		return err
	}
	if commitErr := tx.Commit(); commitErr != nil {
		if rollbackErr := tx.Rollback(); rollbackErr != nil && !errors.Is(rollbackErr, sql.ErrTxDone) {
			return errors.Join(commitErr, rollbackErr)
		}
		return commitErr
	}
	return nil
}
