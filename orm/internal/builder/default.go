package builder

// DefaultValue requests the database column default. It is SQL structure,
// never a bound string value.
type DefaultValue struct{}

func Default() DefaultValue { return DefaultValue{} }

func isDefault(value any) bool {
	switch value.(type) {
	case DefaultValue, *DefaultValue:
		return true
	default:
		return false
	}
}

type defaultExpression struct{}

func (defaultExpression) buildExpr(b *compiler) { b.sql.WriteString("DEFAULT") }
