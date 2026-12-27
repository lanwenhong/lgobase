// Package router implements the immutable route table used by web.Engine.
// A registration creates a new table snapshot, so request matching does not
// take a lock and never observes a partially registered route.
package router

import (
	"errors"
	"net/http"
	"sort"
	"strings"
)

var (
	ErrInvalidMethod  = errors.New("router: invalid HTTP method")
	ErrInvalidPath    = errors.New("router: invalid route path")
	ErrRouteConflict  = errors.New("router: route already registered")
	ErrNoHandler      = errors.New("router: route requires at least one handler")
	ErrRoutesFrozen   = errors.New("router: route table is frozen")
	ErrInvalidPattern = errors.New("router: invalid route pattern")
)

// Param is one decoded path parameter captured during route matching.
type Param struct {
	Key   string
	Value string
}

// Params contains path parameters in route order.
type Params []Param

// Table is an immutable collection of method-specific route trees.
type Table struct {
	methods         map[string]*methodTree
	standard        [7]*methodTree
	hasStaticRoutes bool
	routes          []Route
}

// Route describes one statically registered method and path.
type Route struct {
	Method string
	Path   string
}

type methodTree struct {
	root            *node
	exact           map[string]any
	exactPath       string
	exactValue      any
	exactSingle     bool
	paramFast       paramFastRoute
	hasParamFast    bool
	multiFast       multiParamFastRoute
	hasMultiFast    bool
	wildcardFast    wildcardFastRoute
	hasWildcardFast bool
}

type paramFastRoute struct {
	prefix string
	suffix string
	key    string
	value  any
}

type multiParamFastRoute struct {
	parts []multiParamPart
	value any
}

type multiParamPart struct {
	static string
	key    string
	param  bool
}

// wildcardFastRoute is the common catch-all shape used by static file and
// asset routes. The prefix is checked once and the remainder is captured as a
// string slice, matching the catchAll branch in Gin's radix tree matcher.
type wildcardFastRoute struct {
	prefix string
	key    string
	value  any
}

type node struct {
	static   map[string]*node
	param    *node
	paramKey string
	wildcard *node
	wildKey  string
	value    any
	set      bool
}

// New returns an empty route table.
func New() *Table {
	return &Table{methods: make(map[string]*methodTree)}
}

// Add returns a new table containing the route. The receiver is never
// modified, which makes snapshots safe to use concurrently with registration.
func (t *Table) Add(method, path string, value any) (*Table, error) {
	method, err := normalizeMethod(method)
	if err != nil {
		return nil, err
	}
	parts, err := parsePattern(path)
	if err != nil {
		return nil, err
	}
	if t == nil {
		t = New()
	}
	next := cloneTable(t)
	tree := next.methods[method]
	if tree == nil {
		tree = &methodTree{root: &node{}, exact: make(map[string]any)}
		next.methods[method] = tree
		if index, ok := standardMethodIndex(method); ok {
			next.standard[index] = tree
		}
	}
	current := tree.root
	seenParams := make(map[string]struct{})
	for _, part := range parts {
		switch part.kind {
		case segmentStatic:
			if current.static == nil {
				current.static = make(map[string]*node)
			}
			child := current.static[part.value]
			if child == nil {
				child = &node{}
				current.static[part.value] = child
			}
			current = child
		case segmentParam:
			if _, ok := seenParams[part.value]; ok {
				return nil, ErrInvalidPattern
			}
			seenParams[part.value] = struct{}{}
			if current.param == nil {
				current.param = &node{paramKey: part.value}
			} else if current.param.paramKey != part.value {
				// A parameter occupies one structural edge. Different names at
				// the same position would be ambiguous and are rejected.
				return nil, ErrRouteConflict
			}
			current = current.param
		case segmentWildcard:
			if current.wildcard == nil {
				current.wildcard = &node{wildKey: part.value}
			} else if current.wildKey != part.value {
				return nil, ErrRouteConflict
			}
			current = current.wildcard
		}
	}
	if current.set {
		return nil, ErrRouteConflict
	}
	current.value = value
	current.set = true
	allStatic := true
	for _, part := range parts {
		if part.kind != segmentStatic {
			allStatic = false
			break
		}
	}
	if allStatic {
		next.hasStaticRoutes = true
		if tree.exact == nil {
			tree.exact = make(map[string]any)
		}
		tree.exact[path] = value
		if len(tree.exact) == 1 {
			tree.exactPath = path
			tree.exactValue = value
			tree.exactSingle = true
		} else {
			tree.exactSingle = false
		}
	}
	paramIndex := -1
	for index, part := range parts {
		switch part.kind {
		case segmentParam:
			if paramIndex != -1 {
				paramIndex = -2
			} else {
				paramIndex = index
			}
		case segmentWildcard:
			paramIndex = -2
		}
	}
	if paramIndex >= 0 {
		paramName := parts[paramIndex].value
		marker := strings.Index(path, "/:"+paramName)
		if marker >= 0 {
			candidate := paramFastRoute{
				prefix: path[:marker+1],
				suffix: path[marker+2+len(paramName):],
				key:    paramName,
				value:  value,
			}
			if tree.hasParamFast {
				if tree.paramFast.prefix != candidate.prefix || tree.paramFast.suffix != candidate.suffix {
					tree.hasParamFast = false
				}
			} else if tree.paramFast.prefix == "" {
				tree.paramFast = candidate
				tree.hasParamFast = true
			}
		}
	}
	paramCount := 0
	hasWildcard := false
	for _, part := range parts {
		switch part.kind {
		case segmentParam:
			paramCount++
		case segmentWildcard:
			hasWildcard = true
		}
	}
	if paramCount > 1 && !hasWildcard {
		candidate := multiParamFastRoute{
			parts: make([]multiParamPart, len(parts)),
			value: value,
		}
		for index, part := range parts {
			candidate.parts[index] = multiParamPart{
				static: part.value,
				key:    part.value,
				param:  part.kind == segmentParam,
			}
		}
		if tree.hasMultiFast {
			if !sameMultiParamShape(tree.multiFast.parts, candidate.parts) {
				tree.hasMultiFast = false
			}
		} else if tree.multiFast.parts == nil {
			tree.multiFast = candidate
			tree.hasMultiFast = true
		}
	}
	if hasWildcard && len(parts) > 0 && parts[len(parts)-1].kind == segmentWildcard {
		allStaticPrefix := true
		for _, part := range parts[:len(parts)-1] {
			if part.kind != segmentStatic {
				allStaticPrefix = false
				break
			}
		}
		if allStaticPrefix {
			prefix := "/"
			if len(parts) > 1 {
				staticParts := make([]string, len(parts)-1)
				for index, part := range parts[:len(parts)-1] {
					staticParts[index] = part.value
				}
				prefix += strings.Join(staticParts, "/")
			}
			candidate := wildcardFastRoute{
				prefix: prefix,
				key:    parts[len(parts)-1].value,
				value:  value,
			}
			if tree.hasWildcardFast {
				if tree.wildcardFast.prefix != candidate.prefix || tree.wildcardFast.key != candidate.key {
					tree.hasWildcardFast = false
				}
			} else if tree.wildcardFast.prefix == "" {
				tree.wildcardFast = candidate
				tree.hasWildcardFast = true
			}
		}
	}
	next.routes = append(next.routes, Route{Method: method, Path: path})
	return next, nil
}

// HasStaticRoutes reports whether the table contains at least one exact
// static route. It lets the Engine skip the static lookup for parameter-only
// tables.
func (t *Table) HasStaticRoutes() bool {
	return t != nil && t.hasStaticRoutes
}

// Routes returns a copy of the statically registered routes in registration
// order. The returned slice can be modified without affecting the table.
func (t *Table) Routes() []Route {
	if t == nil || len(t.routes) == 0 {
		return nil
	}
	routes := make([]Route, len(t.routes))
	copy(routes, t.routes)
	return routes
}

// Match finds a route for method and path. If the path exists for another
// method, allowed contains those methods and value is nil. An empty allowed
// slice means the path was not registered at all.
func (t *Table) Match(method, path string) (value any, params Params, allowed []string, ok bool) {
	return t.MatchWithParams(method, path, nil)
}

// MatchSingleParam tries the precomputed single-parameter matcher without
// constructing the general MatchWithParams path. A false result means the
// caller must use MatchWithParams for complete route and method semantics.
func (t *Table) MatchSingleParam(method, path string, params Params) (value any, matched Params, ok bool) {
	if t == nil {
		return nil, nil, false
	}
	var tree *methodTree
	if index, found := standardMethodIndex(method); found {
		tree = t.standard[index]
	} else {
		tree = t.methods[method]
	}
	if tree == nil || !tree.hasParamFast {
		return nil, nil, false
	}
	return tree.matchParamFast(path, params[:0])
}

// MatchMultiParam tries the precomputed multi-parameter matcher. A false
// result means the caller must use MatchWithParams for complete route and
// method semantics.
func (t *Table) MatchMultiParam(method, path string, params Params) (value any, matched Params, ok bool) {
	if t == nil {
		return nil, nil, false
	}
	var tree *methodTree
	if index, found := standardMethodIndex(method); found {
		tree = t.standard[index]
	} else {
		tree = t.methods[method]
	}
	if tree == nil || !tree.hasMultiFast {
		return nil, nil, false
	}
	return tree.matchMultiParamFast(path, params[:0])
}

// MatchFast tries the specialized matchers with one method-tree lookup. The
// order mirrors the general tree matcher: single parameters, multiple
// parameters, then catch-all routes. A false result means the caller must use
// MatchWithParams for complete route and method semantics.
func (t *Table) MatchFast(method, path string, params Params) (value any, matched Params, ok bool) {
	if t == nil {
		return nil, nil, false
	}
	var tree *methodTree
	if index, found := standardMethodIndex(method); found {
		tree = t.standard[index]
	} else {
		tree = t.methods[method]
	}
	if tree == nil {
		return nil, nil, false
	}
	params = params[:0]
	if tree.hasParamFast {
		if value, matched, found := tree.matchParamFast(path, params); found {
			return value, matched, true
		}
	}
	if tree.hasMultiFast {
		if value, matched, found := tree.matchMultiParamFast(path, params); found {
			return value, matched, true
		}
	}
	if tree.hasWildcardFast {
		if value, matched, found := tree.matchWildcardFast(path, params); found {
			return value, matched, true
		}
	}
	return nil, nil, false
}

// MatchWildcard tries the precomputed catch-all matcher. A false result means
// the caller must use MatchWithParams for complete route and method semantics.
func (t *Table) MatchWildcard(method, path string, params Params) (value any, matched Params, ok bool) {
	if t == nil {
		return nil, nil, false
	}
	var tree *methodTree
	if index, found := standardMethodIndex(method); found {
		tree = t.standard[index]
	} else {
		tree = t.methods[method]
	}
	if tree == nil || !tree.hasWildcardFast {
		return nil, nil, false
	}
	return tree.matchWildcardFast(path, params[:0])
}

// MatchStatic checks only the exact static route index. It avoids request path
// parsing and parameter storage setup for the common static-route case.
func (t *Table) MatchStatic(method, path string) (value any, ok bool) {
	if t == nil {
		return nil, false
	}
	var tree *methodTree
	if index, ok := standardMethodIndex(method); ok {
		tree = t.standard[index]
	} else {
		tree = t.methods[method]
	}
	if tree == nil {
		normalized, err := normalizeMethod(method)
		if err != nil {
			return nil, false
		}
		if index, ok := standardMethodIndex(normalized); ok {
			tree = t.standard[index]
		} else {
			tree = t.methods[normalized]
		}
	}
	if tree == nil {
		return nil, false
	}
	if len(tree.exact) == 0 {
		return nil, false
	}
	if tree.exactSingle {
		if tree.exactPath == path {
			return tree.exactValue, true
		}
		return nil, false
	}
	value, ok = tree.exact[path]
	return value, ok
}

// MatchWithParams is Match with caller-provided parameter storage. The
// storage is reused when it has enough capacity, while the returned Params
// remains valid until the caller reuses that storage.
func (t *Table) MatchWithParams(method, path string, params Params) (value any, matchedParams Params, allowed []string, ok bool) {
	if t == nil {
		return nil, nil, nil, false
	}
	var requestParts [8]string
	var tree *methodTree
	if index, ok := standardMethodIndex(method); ok {
		tree = t.standard[index]
	} else {
		tree = t.methods[method]
	}
	if tree == nil {
		var err error
		method, err = normalizeMethod(method)
		if err != nil {
			tree = nil
		} else {
			if index, ok := standardMethodIndex(method); ok {
				tree = t.standard[index]
			} else {
				tree = t.methods[method]
			}
		}
	}
	if tree != nil {
		if len(tree.exact) > 0 {
			if value, found := tree.exact[path]; found {
				return value, nil, nil, true
			}
		}
		if tree.hasParamFast {
			if value, matchedParams, found := tree.matchParamFast(path, params[:0]); found {
				return value, matchedParams, nil, true
			}
		}
	}
	parts, err := parseRequestPath(path, requestParts[:0])
	if err != nil {
		return nil, nil, nil, false
	}
	if tree != nil {
		if value, matchedParams, found := tree.root.match(parts, 0, params[:0]); found {
			return value, matchedParams, nil, true
		}
	}
	for registeredMethod, tree := range t.methods {
		if registeredMethod == method {
			continue
		}
		if _, _, found := tree.root.match(parts, 0, nil); found {
			allowed = append(allowed, registeredMethod)
		}
	}
	sort.Strings(allowed)
	return nil, nil, allowed, false
}

func (t *methodTree) matchParamFast(path string, params Params) (any, Params, bool) {
	route := t.paramFast
	if !strings.HasPrefix(path, route.prefix) {
		return nil, nil, false
	}
	start := len(route.prefix)
	if route.suffix == "" {
		if len(path) <= start {
			return nil, nil, false
		}
		value := path[start:]
		if hasRouteDelimiter(value) {
			return nil, nil, false
		}
		return route.value, append(params, Param{Key: route.key, Value: value}), true
	}
	if !strings.HasSuffix(path, route.suffix) {
		return nil, nil, false
	}
	end := len(path) - len(route.suffix)
	if end <= start {
		return nil, nil, false
	}
	value := path[start:end]
	if hasRouteDelimiter(value) {
		return nil, nil, false
	}
	return route.value, append(params, Param{Key: route.key, Value: value}), true
}

func (t *methodTree) matchMultiParamFast(path string, params Params) (any, Params, bool) {
	if path == "" || path[0] != '/' {
		return nil, nil, false
	}
	position := 0
	for _, part := range t.multiFast.parts {
		if position >= len(path) || path[position] != '/' {
			return nil, nil, false
		}
		start := position + 1
		end := start
		for end < len(path) && path[end] != '/' {
			if path[end] == '?' || path[end] == '#' {
				return nil, nil, false
			}
			end++
		}
		if end == start {
			return nil, nil, false
		}
		segment := path[start:end]
		if part.param {
			params = append(params, Param{Key: part.key, Value: segment})
		} else if segment != part.static {
			return nil, nil, false
		}
		position = end
	}
	if position != len(path) {
		return nil, nil, false
	}
	return t.multiFast.value, params, true
}

func (t *methodTree) matchWildcardFast(path string, params Params) (any, Params, bool) {
	route := t.wildcardFast
	if path == "" || path[0] != '/' {
		return nil, nil, false
	}
	var remainder string
	if route.prefix == "/" {
		if path == "/" {
			remainder = ""
		} else {
			remainder = path[1:]
		}
	} else {
		if len(path) < len(route.prefix) || path[:len(route.prefix)] != route.prefix {
			return nil, nil, false
		}
		switch {
		case len(path) == len(route.prefix):
			remainder = ""
		case path[len(route.prefix)] == '/':
			remainder = path[len(route.prefix)+1:]
			if remainder == "" {
				return nil, nil, false
			}
		default:
			return nil, nil, false
		}
	}
	// parseRequestPath rejects empty segments. Preserve that behavior while
	// allowing slashes inside the catch-all value itself. Check delimiters in
	// this same pass so valid requests do not scan the remainder twice.
	for index := 0; index < len(remainder); index++ {
		switch remainder[index] {
		case '?', '#':
			return nil, nil, false
		case '/':
			if index == 0 || index == len(remainder)-1 || remainder[index-1] == '/' {
				return nil, nil, false
			}
		}
	}
	return route.value, append(params, Param{Key: route.key, Value: remainder}), true
}

func sameMultiParamShape(left, right []multiParamPart) bool {
	if len(left) != len(right) {
		return false
	}
	for index := range left {
		if left[index] != right[index] {
			return false
		}
	}
	return true
}

func hasRouteDelimiter(value string) bool {
	for index := 0; index < len(value); index++ {
		switch value[index] {
		case '/', '?', '#':
			return true
		}
	}
	return false
}

func (n *node) match(parts []string, index int, params Params) (any, Params, bool) {
	if n == nil {
		return nil, nil, false
	}
	if index == len(parts) {
		if n.set {
			return n.value, params, true
		}
		// A catch-all route may match the empty remainder after its prefix.
		if n.wildcard != nil && n.wildcard.set {
			captured := appendParams(params, Param{Key: n.wildcard.wildKey, Value: ""})
			return n.wildcard.value, captured, true
		}
		return nil, nil, false
	}

	if child := n.static[parts[index]]; child != nil {
		if value, matchedParams, found := child.match(parts, index+1, params); found {
			return value, matchedParams, true
		}
	}
	if n.param != nil {
		captured := appendParams(params, Param{Key: n.param.paramKey, Value: parts[index]})
		if value, matchedParams, found := n.param.match(parts, index+1, captured); found {
			return value, matchedParams, true
		}
	}
	if n.wildcard != nil {
		captured := appendParams(params, Param{Key: n.wildcard.wildKey, Value: strings.Join(parts[index:], "/")})
		if n.wildcard.set {
			return n.wildcard.value, captured, true
		}
		if value, matchedParams, found := n.wildcard.match(parts, len(parts), captured); found {
			return value, matchedParams, true
		}
	}
	return nil, nil, false
}

func appendParams(params Params, param Param) Params {
	return append(params, param)
}

func cloneTable(source *Table) *Table {
	result := New()
	result.hasStaticRoutes = source.hasStaticRoutes
	result.routes = append(result.routes, source.routes...)
	for method, tree := range source.methods {
		cloned := &methodTree{
			root:            cloneNode(tree.root),
			exactPath:       tree.exactPath,
			exactValue:      tree.exactValue,
			exactSingle:     tree.exactSingle,
			paramFast:       tree.paramFast,
			hasParamFast:    tree.hasParamFast,
			multiFast:       tree.multiFast,
			hasMultiFast:    tree.hasMultiFast,
			wildcardFast:    tree.wildcardFast,
			hasWildcardFast: tree.hasWildcardFast,
		}
		if len(tree.exact) > 0 {
			cloned.exact = make(map[string]any, len(tree.exact))
			for path, value := range tree.exact {
				cloned.exact[path] = value
			}
		}
		result.methods[method] = cloned
		if index, ok := standardMethodIndex(method); ok {
			result.standard[index] = cloned
		}
	}
	return result
}

func standardMethodIndex(method string) (int, bool) {
	switch method {
	case http.MethodGet:
		return 0, true
	case http.MethodPost:
		return 1, true
	case http.MethodPut:
		return 2, true
	case http.MethodPatch:
		return 3, true
	case http.MethodDelete:
		return 4, true
	case http.MethodHead:
		return 5, true
	case http.MethodOptions:
		return 6, true
	default:
		return 0, false
	}
}

func cloneNode(source *node) *node {
	if source == nil {
		return nil
	}
	result := &node{
		paramKey: source.paramKey,
		wildKey:  source.wildKey,
		value:    source.value,
		set:      source.set,
	}
	if len(source.static) > 0 {
		result.static = make(map[string]*node, len(source.static))
		for key, child := range source.static {
			result.static[key] = cloneNode(child)
		}
	}
	result.param = cloneNode(source.param)
	result.wildcard = cloneNode(source.wildcard)
	return result
}

type segmentKind uint8

const (
	segmentStatic segmentKind = iota
	segmentParam
	segmentWildcard
)

type segment struct {
	kind  segmentKind
	value string
}

func parsePattern(path string) ([]segment, error) {
	parts, err := parsePath(path)
	if err != nil {
		return nil, err
	}
	result := make([]segment, 0, len(parts))
	for index, part := range parts {
		switch {
		case strings.HasPrefix(part, ":"):
			if len(part) == 1 || strings.ContainsAny(part[1:], ":*") {
				return nil, ErrInvalidPattern
			}
			result = append(result, segment{kind: segmentParam, value: part[1:]})
		case strings.HasPrefix(part, "*"):
			if len(part) == 1 || index != len(parts)-1 || strings.ContainsAny(part[1:], ":*") {
				return nil, ErrInvalidPattern
			}
			result = append(result, segment{kind: segmentWildcard, value: part[1:]})
		default:
			if strings.ContainsAny(part, ":*") {
				return nil, ErrInvalidPattern
			}
			result = append(result, segment{kind: segmentStatic, value: part})
		}
	}
	return result, nil
}

func parseRequestPath(path string, parts []string) ([]string, error) {
	if path == "" || !strings.HasPrefix(path, "/") || strings.ContainsAny(path, "?#") {
		return nil, ErrInvalidPath
	}
	if path == "/" {
		return nil, nil
	}
	start := 1
	for index := 1; index <= len(path); index++ {
		if index != len(path) && path[index] != '/' {
			continue
		}
		if index == start {
			return nil, ErrInvalidPath
		}
		parts = append(parts, path[start:index])
		start = index + 1
	}
	return parts, nil
}

func parsePath(path string) ([]string, error) {
	if path == "" || !strings.HasPrefix(path, "/") || strings.ContainsAny(path, "?#") {
		return nil, ErrInvalidPath
	}
	if path == "/" {
		return nil, nil
	}
	trimmed := strings.TrimPrefix(path, "/")
	parts := strings.Split(trimmed, "/")
	for _, part := range parts {
		if part == "" {
			return nil, ErrInvalidPath
		}
	}
	return parts, nil
}

func normalizeMethod(method string) (string, error) {
	method = strings.ToUpper(strings.TrimSpace(method))
	if method == "" {
		return "", ErrInvalidMethod
	}
	for _, character := range method {
		if character <= 0x20 || strings.ContainsRune(`()<>@,;:\[\]{}"/=?`, character) {
			return "", ErrInvalidMethod
		}
	}
	return method, nil
}

// SupportedMethods returns the standard methods currently used by the engine.
func SupportedMethods() []string {
	return []string{
		http.MethodGet,
		http.MethodPost,
		http.MethodPut,
		http.MethodPatch,
		http.MethodDelete,
		http.MethodHead,
		http.MethodOptions,
	}
}
