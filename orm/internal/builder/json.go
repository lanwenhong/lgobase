package builder

import (
	"fmt"

	"github.com/lanwenhong/lgobase/orm/dialect"
	"github.com/lanwenhong/lgobase/orm/internal/ormerr"
)

type jsonOperation uint8

const (
	jsonExtract jsonOperation = iota + 1
	jsonExtractText
	jsonSet
	jsonContains
	jsonExists
)

type jsonExpr struct {
	op          jsonOperation
	value       Expr
	path        Expr
	replacement Expr
}

// JSONExtract returns a JSON value at a bound JSON path.
func JSONExtract(value any, path string) Expr {
	return jsonPath(value, path, jsonExtract)
}

// JSONExtractText returns a scalar text value at a bound JSON path.
func JSONExtractText(value any, path string) Expr {
	return jsonPath(value, path, jsonExtractText)
}

// JSONSet returns a document with the value at a bound JSON path replaced.
func JSONSet(value any, path string, replacement any) Expr {
	if path == "" {
		return invalidFunction("JSON path cannot be empty")
	}
	v := operand(value)
	if v.err != nil {
		return v
	}
	r := operand(replacement)
	if r.err != nil {
		return r
	}
	return Expr{node: jsonExpr{op: jsonSet, value: v, path: Val(path), replacement: r}, aggregate: v.aggregate || r.aggregate, window: v.window || r.window, windowCapable: v.windowCapable || r.windowCapable}
}

// JSONContains tests whether value contains a JSON candidate document.
func JSONContains(value, candidate any) Expr {
	v := operand(value)
	if v.err != nil {
		return v
	}
	c := operand(candidate)
	if c.err != nil {
		return c
	}
	return Expr{node: jsonExpr{op: jsonContains, value: v, replacement: c}, aggregate: v.aggregate || c.aggregate, window: v.window || c.window, windowCapable: v.windowCapable || c.windowCapable}
}

// JSONExists tests whether a document contains a value at a bound JSON path.
func JSONExists(value any, path string) Expr { return jsonPath(value, path, jsonExists) }

func jsonPath(value any, path string, op jsonOperation) Expr {
	if path == "" {
		return invalidFunction("JSON path cannot be empty")
	}
	v := operand(value)
	if v.err != nil {
		return v
	}
	return Expr{node: jsonExpr{op: op, value: v, path: Val(path)}, aggregate: v.aggregate, window: v.window, windowCapable: v.windowCapable}
}

func (e jsonExpr) buildExpr(b *compiler) {
	d, ok := b.dialect.(dialect.JSONDialect)
	if !ok {
		b.fail(fmt.Errorf("%w: JSON expressions are not supported by %s", ormerr.ErrUnsupportedClause, b.dialect.Name()))
		return
	}
	switch d.JSONSyntax() {
	case dialect.JSONMySQL:
		e.buildMySQL(b)
	case dialect.JSONPostgres:
		e.buildPostgres(b)
	default:
		b.fail(fmt.Errorf("%w: invalid JSON syntax", ormerr.ErrUnsupportedClause))
	}
}

func (e jsonExpr) buildMySQL(b *compiler) {
	switch e.op {
	case jsonExtract:
		b.sql.WriteString("JSON_EXTRACT(")
		b.expression(e.value)
		b.sql.WriteString(", ")
		b.expression(e.path)
		b.sql.WriteByte(')')
	case jsonExtractText:
		b.sql.WriteString("JSON_UNQUOTE(JSON_EXTRACT(")
		b.expression(e.value)
		b.sql.WriteString(", ")
		b.expression(e.path)
		b.sql.WriteString("))")
	case jsonSet:
		b.sql.WriteString("JSON_SET(")
		b.expression(e.value)
		b.sql.WriteString(", ")
		b.expression(e.path)
		b.sql.WriteString(", ")
		b.expression(e.replacement)
		b.sql.WriteByte(')')
	case jsonContains:
		b.sql.WriteString("JSON_CONTAINS(")
		b.expression(e.value)
		b.sql.WriteString(", ")
		b.expression(e.replacement)
		b.sql.WriteByte(')')
	case jsonExists:
		b.sql.WriteString("JSON_CONTAINS_PATH(")
		b.expression(e.value)
		b.sql.WriteString(", 'one', ")
		b.expression(e.path)
		b.sql.WriteByte(')')
	}
}

func (e jsonExpr) buildPostgres(b *compiler) {
	jsonValue := func(value Expr) {
		b.sql.WriteString("CAST(")
		b.expression(value)
		b.sql.WriteString(" AS JSONB)")
	}
	pathValue := func(path Expr) {
		b.sql.WriteString("CAST(")
		b.expression(path)
		b.sql.WriteString(" AS JSONPATH)")
	}
	switch e.op {
	case jsonExtract:
		b.sql.WriteString("jsonb_path_query_first(")
		jsonValue(e.value)
		b.sql.WriteString(", ")
		pathValue(e.path)
		b.sql.WriteByte(')')
	case jsonExtractText:
		b.sql.WriteString("(jsonb_path_query_first(")
		jsonValue(e.value)
		b.sql.WriteString(", ")
		pathValue(e.path)
		b.sql.WriteString(") #>> '{}')")
	case jsonSet:
		b.sql.WriteString("jsonb_set(")
		jsonValue(e.value)
		b.sql.WriteString(", string_to_array(regexp_replace(")
		b.expression(e.path)
		b.sql.WriteString(", '^\\$\\.?', ''), '.')::text[], ")
		jsonValue(e.replacement)
		b.sql.WriteString(", true)")
	case jsonContains:
		b.sql.WriteByte('(')
		jsonValue(e.value)
		b.sql.WriteString(" @> ")
		jsonValue(e.replacement)
		b.sql.WriteByte(')')
	case jsonExists:
		b.sql.WriteString("jsonb_path_exists(")
		jsonValue(e.value)
		b.sql.WriteString(", ")
		pathValue(e.path)
		b.sql.WriteByte(')')
	}
}

func (e Expr) JSONExtract(path string) Expr     { return JSONExtract(e, path) }
func (e Expr) JSONExtractText(path string) Expr { return JSONExtractText(e, path) }
func (e Expr) JSONSet(path string, replacement any) Expr {
	return JSONSet(e, path, replacement)
}
func (e Expr) JSONContains(candidate any) Expr { return JSONContains(e, candidate) }
func (e Expr) JSONExists(path string) Expr     { return JSONExists(e, path) }
