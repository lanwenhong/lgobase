package builder

// Upper converts text to uppercase.
func Upper(value any) Expr { return function("UPPER", value) }

// Lower converts text to lowercase.
func Lower(value any) Expr { return function("LOWER", value) }

// Trim removes whitespace from both ends of text.
func Trim(value any) Expr { return function("TRIM", value) }

// Length returns the character length of text on both built-in dialects.
func Length(value any) Expr { return function("CHAR_LENGTH", value) }

// Replace substitutes every occurrence of oldValue in value.
func Replace(value, oldValue, newValue any) Expr {
	return function("REPLACE", value, oldValue, newValue)
}

// Left returns the requested number of characters from the left side.
func Left(value, count any) Expr { return function("LEFT", value, count) }

// Right returns the requested number of characters from the right side.
func Right(value, count any) Expr { return function("RIGHT", value, count) }

func (e Expr) Upper() Expr                         { return Upper(e) }
func (e Expr) Lower() Expr                         { return Lower(e) }
func (e Expr) Trim() Expr                          { return Trim(e) }
func (e Expr) Length() Expr                        { return Length(e) }
func (e Expr) Replace(oldValue, newValue any) Expr { return Replace(e, oldValue, newValue) }
func (e Expr) Left(count any) Expr                 { return Left(e, count) }
func (e Expr) Right(count any) Expr                { return Right(e, count) }
