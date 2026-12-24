// Package ormerr defines the error values shared by the builder and dialects.
// Callers compare against the corresponding exported errors in package orm.
package ormerr

import "errors"

var (
	ErrInvalidSubquery      = errors.New("orm: invalid subquery")
	ErrInvalidDialect       = errors.New("orm: invalid dialect")
	ErrMissingTable         = errors.New("orm: missing table")
	ErrInvalidIdentifier    = errors.New("orm: invalid identifier")
	ErrInvalidExpression    = errors.New("orm: invalid expression")
	ErrInvalidCondition     = errors.New("orm: invalid condition")
	ErrInvalidPagination    = errors.New("orm: invalid pagination")
	ErrInvalidDirection     = errors.New("orm: invalid order direction")
	ErrInvalidValues        = errors.New("orm: invalid write values")
	ErrMissingWhere         = errors.New("orm: UPDATE/DELETE requires WHERE or AllowGlobalWrite")
	ErrUnsupportedClause    = errors.New("orm: unsupported clause for this operation")
	ErrDestructiveMigration = errors.New("orm: destructive migration is not allowed")
	ErrInvalidConfig        = errors.New("orm: invalid database configuration")
	ErrInvalidModel         = errors.New("orm: invalid model")
	ErrMissingPrimaryKey    = errors.New("orm: model has no primary key")
	ErrMissingKeyValue      = errors.New("orm: missing primary key value")
	ErrInvalidConversion    = errors.New("orm: invalid value conversion")
	ErrInvalidRow           = errors.New("orm: invalid model row")
	ErrDriverValue          = errors.New("orm: invalid driver value")
	ErrOptimisticConflict   = errors.New("orm: optimistic lock conflict")
)
