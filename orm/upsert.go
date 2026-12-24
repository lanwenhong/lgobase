package orm

import "github.com/lanwenhong/lgobase/orm/internal/builder"

// ConflictTarget is selected with Query.OnConflict or Query.OnAnyConflict.
type ConflictTarget = builder.ConflictTarget

// Upsert builds an INSERT with an explicit conflict policy.
type Upsert = builder.Upsert

// IncomingValue references a column of the proposed insert row.
type IncomingValue = builder.IncomingValue

// Incoming references an explicit INSERT column in DoUpdate.
// All ordinary values, including strings, are bound as data.
func Incoming(column string) IncomingValue { return builder.Incoming(column) }
