// Package render provides response renderers that are independent of the web
// request context. Template sets are immutable after parsing and safe for
// concurrent execution.
package render

import (
	"bytes"
	"errors"
	"html/template"
	"net/http"
	"sync"
)

var templateBufferPool = sync.Pool{
	New: func() any {
		return new(bytes.Buffer)
	},
}

var (
	ErrNilTemplateSet   = errors.New("render: nil template set")
	ErrTemplateNotFound = errors.New("render: template not found")
)

// TemplateSet contains parsed html/template files. html/template is used so
// interpolated values are escaped for HTML contexts by default.
type TemplateSet struct {
	templates *template.Template
}

// New wraps an already parsed html/template. The template is configured to
// report missing keys during execution.
func New(templates *template.Template) (*TemplateSet, error) {
	if templates == nil {
		return nil, ErrNilTemplateSet
	}
	cloned, err := templates.Clone()
	if err != nil {
		return nil, err
	}
	return &TemplateSet{templates: cloned.Option("missingkey=error")}, nil
}

// ParseGlob parses templates matching pattern and enables missing-key errors.
// The pattern should be application configuration, never request input.
func ParseGlob(pattern string) (*TemplateSet, error) {
	templates, err := template.New("root").Option("missingkey=error").ParseGlob(pattern)
	if err != nil {
		return nil, err
	}
	return &TemplateSet{templates: templates}, nil
}

// ParseFiles parses the supplied template files and enables missing-key
// errors. Files should be loaded during application startup.
func ParseFiles(files ...string) (*TemplateSet, error) {
	templates, err := template.New("root").Option("missingkey=error").ParseFiles(files...)
	if err != nil {
		return nil, err
	}
	return &TemplateSet{templates: templates}, nil
}

// Execute renders a named template into memory before a response is committed.
func (s *TemplateSet) Execute(name string, data any) ([]byte, error) {
	if s == nil || s.templates == nil {
		return nil, ErrNilTemplateSet
	}
	if s.templates.Lookup(name) == nil {
		return nil, ErrTemplateNotFound
	}
	var body bytes.Buffer
	if err := s.templates.ExecuteTemplate(&body, name, data); err != nil {
		return nil, err
	}
	return body.Bytes(), nil
}

// Render executes a named template and writes it to a standard response
// writer. The body is fully rendered before headers are committed.
func (s *TemplateSet) Render(writer http.ResponseWriter, status int, name string, data any) error {
	if s == nil || s.templates == nil {
		return ErrNilTemplateSet
	}
	if s.templates.Lookup(name) == nil {
		return ErrTemplateNotFound
	}
	body := templateBufferPool.Get().(*bytes.Buffer)
	body.Reset()
	defer func() {
		body.Reset()
		templateBufferPool.Put(body)
	}()
	err := s.templates.ExecuteTemplate(body, name, data)
	if err != nil {
		return err
	}
	writer.Header().Set("Content-Type", "text/html; charset=utf-8")
	writer.WriteHeader(status)
	if status == http.StatusNoContent || status == http.StatusNotModified {
		return nil
	}
	_, err = writer.Write(body.Bytes())
	return err
}
