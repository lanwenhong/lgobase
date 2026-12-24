package orm

import "github.com/lanwenhong/lgobase/orm/internal/builder"

// DefaultValue represents the database column default in write values.
type DefaultValue = builder.DefaultValue

// Default emits the SQL DEFAULT keyword. It is distinct from nil and Go zero values.
func Default() DefaultValue { return builder.Default() }
