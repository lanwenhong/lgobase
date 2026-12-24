package orm

import "github.com/lanwenhong/lgobase/orm/internal/builder"

// CastType identifies a portable CAST target. Other names are rejected.
type CastType = builder.CastType

const (
	CastText     = builder.CastText
	CastInt64    = builder.CastInt64
	CastDate     = builder.CastDate
	CastDateTime = builder.CastDateTime
	CastDecimal  = builder.CastDecimal
)

// Cast converts a value, expression or scalar query to a supported type.
// CastDecimal requires precision and scale, e.g. Cast(value, CastDecimal, 12, 2).
func Cast(value any, target CastType, size ...int) Expr { return builder.Cast(value, target, size...) }

// Coalesce returns the first non-NULL argument. Provide at least one argument.
func Coalesce(values ...any) Expr { return builder.Coalesce(values...) }

// NullIf returns NULL if value and other compare equal, or value otherwise.
func NullIf(value, other any) Expr { return builder.NullIf(value, other) }

// Concat joins one or more values as text. Any NULL input yields NULL.
func Concat(values ...any) Expr { return builder.Concat(values...) }

// Round rounds to whole units or to the given number of decimal places.
func Round(value any, places ...int) Expr { return builder.Round(value, places...) }

// Abs returns the absolute value.
func Abs(value any) Expr { return builder.Abs(value) }
