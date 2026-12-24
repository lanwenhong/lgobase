package builder

import (
	"database/sql"
	"fmt"
	"strings"

	"github.com/lanwenhong/lgobase/orm/internal/identifier"
	"github.com/lanwenhong/lgobase/orm/internal/ormerr"
)

// NamedArg supplies a value for a :name placeholder in Raw or RawCondition.
// Construct it with Named so the name is validated before a query is built.
type NamedArg struct {
	name  string
	value any
	err   error
}

// Named creates a named value for a controlled raw template.
func Named(name string, value any) NamedArg {
	a := NamedArg{name: name, value: value}
	if !identifier.ValidComponent(name) {
		a.err = fmt.Errorf("%w: named parameter %q", ormerr.ErrInvalidIdentifier, name)
	}
	return a
}

// Identifier is a safely quoted identifier accepted by a controlled raw
// template. It is never accepted as an ordinary bound value.
type Identifier struct {
	name string
	err  error
}

// Ident creates a safely quoted identifier for a controlled raw template.
// Qualified names and a final wildcard are supported.
func Ident(name string) Identifier {
	i := Identifier{name: name, err: identifier.Validate(name, true)}
	return i
}

type rawToken struct {
	literal string
	binding *rawBinding
}

type rawBinding struct{ value any }

type rawTemplate struct {
	tokens []rawToken
}

type rawPlaceholder struct {
	name  string
	named bool
}

// Raw returns an explicit SQL expression template. The template text is
// trusted application code. Values must be supplied through ? or :name
// placeholders and are bound when the query is built. Semicolons and SQL
// comments are rejected to keep the template single-statement and auditable.
func Raw(template string, args ...any) Expr {
	t, err := newRawTemplate(template, args...)
	return Expr{node: rawExpression{template: t}, err: err}
}

// RawExpr is an explicit alias for Raw.
func RawExpr(template string, args ...any) Expr { return Raw(template, args...) }

// RawCondition returns an explicit SQL predicate template for Where, On or
// Having. Its values follow the same binding rules as Raw.
func RawCondition(template string, args ...any) Condition {
	t, err := newRawTemplate(template, args...)
	return Condition{node: rawCondition{template: t}, err: err}
}

type rawExpression struct{ template *rawTemplate }

func (r rawExpression) buildExpr(b *compiler) { r.template.build(b) }

type rawCondition struct{ template *rawTemplate }

func (r rawCondition) build(b *compiler) { r.template.build(b) }

func (t *rawTemplate) build(b *compiler) {
	if t == nil {
		b.fail(fmt.Errorf("%w: nil raw template", ormerr.ErrInvalidExpression))
		return
	}
	for _, token := range t.tokens {
		if token.binding == nil {
			b.sql.WriteString(token.literal)
			continue
		}
		b.rawBind(token.binding.value)
	}
}

func (b *compiler) rawBind(value any) {
	switch v := value.(type) {
	case Identifier:
		if v.err != nil {
			b.fail(v.err)
			return
		}
		b.identifier(v.name, true)
	case *Identifier:
		if v == nil {
			b.fail(fmt.Errorf("%w: nil identifier argument", ormerr.ErrInvalidValues))
			return
		}
		if v.err != nil {
			b.fail(v.err)
			return
		}
		b.identifier(v.name, true)
	default:
		b.sql.WriteString(b.bind(value))
	}
}

func newRawTemplate(template string, args ...any) (*rawTemplate, error) {
	if strings.TrimSpace(template) == "" {
		return nil, fmt.Errorf("%w: empty raw template", ormerr.ErrInvalidExpression)
	}
	tokens, placeholders, err := parseRawTemplate(template)
	if err != nil {
		return nil, err
	}
	positional := make([]any, 0, len(args))
	named := make(map[string]any)
	usedNames := make(map[string]struct{})
	for _, arg := range args {
		switch v := arg.(type) {
		case NamedArg:
			if v.err != nil {
				return nil, v.err
			}
			if !identifier.ValidComponent(v.name) {
				return nil, fmt.Errorf("%w: named parameter %q", ormerr.ErrInvalidIdentifier, v.name)
			}
			if _, exists := named[v.name]; exists {
				return nil, fmt.Errorf("%w: duplicate named parameter %q", ormerr.ErrInvalidValues, v.name)
			}
			if err := validateRawValue(v.value); err != nil {
				return nil, err
			}
			named[v.name] = v.value
		case *NamedArg:
			if v == nil {
				return nil, fmt.Errorf("%w: nil named parameter", ormerr.ErrInvalidValues)
			}
			if v.err != nil {
				return nil, v.err
			}
			if !identifier.ValidComponent(v.name) {
				return nil, fmt.Errorf("%w: named parameter %q", ormerr.ErrInvalidIdentifier, v.name)
			}
			if _, exists := named[v.name]; exists {
				return nil, fmt.Errorf("%w: duplicate named parameter %q", ormerr.ErrInvalidValues, v.name)
			}
			if err := validateRawValue(v.value); err != nil {
				return nil, err
			}
			named[v.name] = v.value
		case sql.NamedArg:
			if err := addSQLNamed(named, v.Name, v.Value); err != nil {
				return nil, err
			}
		case *sql.NamedArg:
			if v == nil {
				return nil, fmt.Errorf("%w: nil named parameter", ormerr.ErrInvalidValues)
			}
			if err := addSQLNamed(named, v.Name, v.Value); err != nil {
				return nil, err
			}
		default:
			if err := validateRawValue(arg); err != nil {
				return nil, err
			}
			positional = append(positional, arg)
		}
	}
	result := &rawTemplate{tokens: make([]rawToken, 0, len(tokens))}
	position := 0
	positionalIndex := 0
	for _, token := range tokens {
		if token.binding == nil {
			result.tokens = append(result.tokens, token)
			continue
		}
		placeholder := placeholders[position]
		position++
		var value any
		if placeholder.named {
			var ok bool
			value, ok = named[placeholder.name]
			if !ok {
				return nil, fmt.Errorf("%w: missing named parameter %q", ormerr.ErrInvalidValues, placeholder.name)
			}
			usedNames[placeholder.name] = struct{}{}
		} else {
			if positionalIndex >= len(positional) {
				return nil, fmt.Errorf("%w: missing positional parameter %d", ormerr.ErrInvalidValues, positionalIndex+1)
			}
			value = positional[positionalIndex]
			positionalIndex++
		}
		result.tokens = append(result.tokens, rawToken{binding: &rawBinding{value: value}})
	}
	if len(positional) != countPositional(placeholders) {
		return nil, fmt.Errorf("%w: expected %d positional parameters, got %d", ormerr.ErrInvalidValues, countPositional(placeholders), len(positional))
	}
	for name := range named {
		if _, ok := usedNames[name]; !ok {
			return nil, fmt.Errorf("%w: unused named parameter %q", ormerr.ErrInvalidValues, name)
		}
	}
	return result, nil
}

func addSQLNamed(named map[string]any, name string, value any) error {
	if !identifier.ValidComponent(name) {
		return fmt.Errorf("%w: named parameter %q", ormerr.ErrInvalidIdentifier, name)
	}
	if _, exists := named[name]; exists {
		return fmt.Errorf("%w: duplicate named parameter %q", ormerr.ErrInvalidValues, name)
	}
	if err := validateRawValue(value); err != nil {
		return err
	}
	named[name] = value
	return nil
}

func countPositional(placeholders []rawPlaceholder) int {
	count := 0
	for _, placeholder := range placeholders {
		if !placeholder.named {
			count++
		}
	}
	return count
}

func validateRawValue(value any) error {
	switch v := value.(type) {
	case Identifier:
		if v.err != nil {
			return v.err
		}
		return nil
	case *Identifier:
		if v == nil {
			return fmt.Errorf("%w: nil identifier argument", ormerr.ErrInvalidValues)
		}
		if v.err != nil {
			return v.err
		}
		return nil
	case NamedArg, *NamedArg, sql.NamedArg, *sql.NamedArg:
		return fmt.Errorf("%w: nested named parameter", ormerr.ErrInvalidValues)
	default:
		return validateBoundValue(value)
	}
}

func parseRawTemplate(template string) ([]rawToken, []rawPlaceholder, error) {
	tokens := make([]rawToken, 0, 4)
	places := make([]rawPlaceholder, 0, 4)
	start := 0
	quote := byte(0)
	flush := func(end int) {
		if end > start {
			tokens = append(tokens, rawToken{literal: template[start:end]})
		}
	}
	for i := 0; i < len(template); {
		c := template[i]
		if quote != 0 {
			if c == '\\' && i+1 < len(template) {
				i += 2
				continue
			}
			if c == quote {
				if i+1 < len(template) && template[i+1] == quote {
					i += 2
					continue
				}
				quote = 0
			}
			i++
			continue
		}
		switch c {
		case '\'', '"', '`':
			quote = c
			i++
		case ';', '#':
			return nil, nil, fmt.Errorf("%w: raw template contains statement/comment delimiter", ormerr.ErrInvalidExpression)
		case '?':
			flush(i)
			tokens = append(tokens, rawToken{binding: &rawBinding{}})
			places = append(places, rawPlaceholder{})
			i++
			start = i
		case '-':
			if i+1 < len(template) && template[i+1] == '-' {
				return nil, nil, fmt.Errorf("%w: SQL comments are not allowed in raw templates", ormerr.ErrInvalidExpression)
			}
			i++
		case '/':
			if i+1 < len(template) && template[i+1] == '*' {
				return nil, nil, fmt.Errorf("%w: SQL comments are not allowed in raw templates", ormerr.ErrInvalidExpression)
			}
			i++
		case ':':
			if i > 0 && template[i-1] == ':' || i+1 >= len(template) || !rawNameStart(template[i+1]) {
				i++
				continue
			}
			j := i + 2
			for j < len(template) && rawNameContinue(template[j]) {
				j++
			}
			flush(i)
			tokens = append(tokens, rawToken{binding: &rawBinding{}})
			places = append(places, rawPlaceholder{name: template[i+1 : j], named: true})
			i = j
			start = i
		case '@':
			if i > 0 && template[i-1] == '@' || i+1 >= len(template) || !rawNameStart(template[i+1]) {
				i++
				continue
			}
			j := i + 2
			for j < len(template) && rawNameContinue(template[j]) {
				j++
			}
			flush(i)
			tokens = append(tokens, rawToken{binding: &rawBinding{}})
			places = append(places, rawPlaceholder{name: template[i+1 : j], named: true})
			i = j
			start = i
		case '$':
			if i+1 < len(template) && template[i+1] >= '0' && template[i+1] <= '9' {
				return nil, nil, fmt.Errorf("%w: dialect placeholders are not allowed in raw templates", ormerr.ErrInvalidExpression)
			}
			if end, ok := rawDollarDelimiter(template, i); ok {
				close := strings.Index(template[end:], template[i:end])
				if close < 0 {
					return nil, nil, fmt.Errorf("%w: unterminated dollar-quoted string in raw template", ormerr.ErrInvalidExpression)
				}
				i = end + close + (end - i)
				continue
			}
			i++
		default:
			i++
		}
	}
	if quote != 0 {
		return nil, nil, fmt.Errorf("%w: unterminated quoted string in raw template", ormerr.ErrInvalidExpression)
	}
	flush(len(template))
	return tokens, places, nil
}

func rawNameStart(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '_'
}

func rawNameContinue(c byte) bool {
	return rawNameStart(c) || c >= '0' && c <= '9'
}

func rawDollarDelimiter(template string, start int) (int, bool) {
	if start+1 >= len(template) {
		return 0, false
	}
	if template[start+1] == '$' {
		return start + 2, true
	}
	if !rawNameStart(template[start+1]) {
		return 0, false
	}
	i := start + 2
	for i < len(template) && rawNameContinue(template[i]) {
		i++
	}
	if i < len(template) && template[i] == '$' {
		return i + 1, true
	}
	return 0, false
}
