// Package openapi generates a static OpenAPI 3.0 document from registered web
// routes. It has no request-path or runtime dependencies.
package openapi

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"

	"github.com/lanwenhong/lgobase/web"
	"github.com/lanwenhong/lgobase/web/router"
)

var ErrNilEngine = errors.New("openapi: nil engine")

type Info struct {
	Title   string `json:"title"`
	Version string `json:"version"`
}

type Parameter struct {
	Name     string `json:"name"`
	In       string `json:"in"`
	Required bool   `json:"required"`
	Schema   Schema `json:"schema"`
}

type Schema struct {
	Type string `json:"type"`
}

type Response struct {
	Description string `json:"description"`
}

type Operation struct {
	OperationID string              `json:"operationId,omitempty"`
	Parameters  []Parameter         `json:"parameters,omitempty"`
	Responses   map[string]Response `json:"responses"`
}

type Document struct {
	OpenAPI string                          `json:"openapi"`
	Info    Info                            `json:"info"`
	Paths   map[string]map[string]Operation `json:"paths"`
}

// FromEngine generates a document from routes registered on engine.
func FromEngine(engine *web.Engine, title, version string) (Document, error) {
	if engine == nil {
		return Document{}, ErrNilEngine
	}
	return Generate(engine.Routes(), title, version), nil
}

// Generate converts static routes into an OpenAPI 3.0 document.
func Generate(routes []router.Route, title, version string) Document {
	document := Document{
		OpenAPI: "3.0.3",
		Info:    Info{Title: title, Version: version},
		Paths:   make(map[string]map[string]Operation),
	}
	ordered := append([]router.Route(nil), routes...)
	sort.SliceStable(ordered, func(i, j int) bool {
		if ordered[i].Path == ordered[j].Path {
			return ordered[i].Method < ordered[j].Method
		}
		return ordered[i].Path < ordered[j].Path
	})
	for _, route := range ordered {
		path := openAPIPath(route.Path)
		method := strings.ToLower(route.Method)
		if document.Paths[path] == nil {
			document.Paths[path] = make(map[string]Operation)
		}
		document.Paths[path][method] = Operation{
			OperationID: operationID(route.Method, route.Path),
			Parameters:  pathParameters(route.Path),
			Responses: map[string]Response{
				"200": {Description: "successful response"},
			},
		}
	}
	return document
}

// Marshal returns deterministic JSON for a generated document.
func Marshal(document Document) ([]byte, error) {
	return json.MarshalIndent(document, "", "  ")
}

func openAPIPath(path string) string {
	parts := strings.Split(path, "/")
	for index, part := range parts {
		if strings.HasPrefix(part, ":") || strings.HasPrefix(part, "*") {
			parts[index] = "{" + part[1:] + "}"
		}
	}
	return strings.Join(parts, "/")
}

func pathParameters(path string) []Parameter {
	parts := strings.Split(path, "/")
	parameters := make([]Parameter, 0)
	for _, part := range parts {
		if len(part) < 2 || (part[0] != ':' && part[0] != '*') {
			continue
		}
		parameters = append(parameters, Parameter{
			Name:     part[1:],
			In:       "path",
			Required: true,
			Schema:   Schema{Type: "string"},
		})
	}
	return parameters
}

func operationID(method, path string) string {
	var builder strings.Builder
	builder.WriteString(strings.ToLower(method))
	for _, part := range strings.Split(path, "/") {
		if part == "" {
			continue
		}
		builder.WriteByte('_')
		builder.WriteString(strings.TrimLeft(part, ":*"))
	}
	return builder.String()
}
