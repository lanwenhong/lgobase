package orm

import "github.com/lanwenhong/lgobase/orm/internal/builder"

// Window describes a reusable SQL window definition.
type Window = builder.Window

// FrameBound identifies a ROWS or RANGE frame boundary.
type FrameBound = builder.FrameBound

func PartitionBy(columns ...string) Window { return builder.PartitionBy(columns...) }
func PartitionByExpr(exprs ...Expr) Window { return builder.Window{}.PartitionByExpr(exprs...) }

func UnboundedPreceding() FrameBound  { return builder.UnboundedPreceding() }
func Preceding(offset int) FrameBound { return builder.Preceding(offset) }
func CurrentRow() FrameBound          { return builder.CurrentRow() }
func Following(offset int) FrameBound { return builder.Following(offset) }
func UnboundedFollowing() FrameBound  { return builder.UnboundedFollowing() }

func RowNumber() Expr                    { return builder.RowNumber() }
func Rank() Expr                         { return builder.Rank() }
func DenseRank() Expr                    { return builder.DenseRank() }
func Lag(value any, offset ...int) Expr  { return builder.Lag(value, offset...) }
func Lead(value any, offset ...int) Expr { return builder.Lead(value, offset...) }
