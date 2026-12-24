package orm

import (
	"reflect"

	"github.com/lanwenhong/lgobase/orm/internal/builder"
)

// ConvertValue converts a database value to a model field type with explicit
// range and format checks. Scanner and Valuer hooks are added in a later batch.
func ConvertValue(value any, target reflect.Type) (any, error) {
	return builder.ConvertValue(value, target)
}
