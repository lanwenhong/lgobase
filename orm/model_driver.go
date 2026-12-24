package orm

import (
	"database/sql/driver"

	"github.com/lanwenhong/lgobase/orm/internal/builder"
)

// ConvertValueForDriver converts a model value using database/sql parameter
// rules, including driver.Valuer.
func ConvertValueForDriver(value any) (driver.Value, error) {
	return builder.ConvertValueForDriver(value)
}
