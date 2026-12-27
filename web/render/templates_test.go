package render_test

import (
	"html/template"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lanwenhong/lgobase/web/render"
)

func TestTemplateSetEscapesHTMLAndReportsMissingKeys(t *testing.T) {
	directory := t.TempDir()
	file := filepath.Join(directory, "index.html")
	if err := os.WriteFile(file, []byte(`<h1>{{.Title}}</h1>`), 0o600); err != nil {
		t.Fatal(err)
	}
	set, err := render.ParseFiles(file)
	if err != nil {
		t.Fatal(err)
	}
	body, err := set.Execute("index.html", map[string]string{"Title": `<script>alert(1)</script>`})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(body), "<script>") || !strings.Contains(string(body), "&lt;script&gt;") {
		t.Fatalf("escaped body = %q", body)
	}
	if _, err := set.Execute("index.html", struct{}{}); err == nil {
		t.Fatal("missing template key did not return an error")
	}
}

func TestTemplateSetRenderCommitsResponseAfterExecution(t *testing.T) {
	set, err := render.New(template.Must(template.New("index.html").Parse("hello {{.Name}}")))
	if err != nil {
		t.Fatal(err)
	}
	recorder := httptest.NewRecorder()
	if err := set.Render(recorder, http.StatusCreated, "index.html", map[string]string{"Name": "world"}); err != nil {
		t.Fatal(err)
	}
	if recorder.Code != http.StatusCreated || recorder.Body.String() != "hello world" {
		t.Fatalf("response = %d %q", recorder.Code, recorder.Body.String())
	}
}

func TestTemplateSetRenderDoesNotCommitTemplateErrors(t *testing.T) {
	set, err := render.New(template.Must(template.New("index.html").Parse("hello {{.Name}}")))
	if err != nil {
		t.Fatal(err)
	}
	recorder := httptest.NewRecorder()
	if err := set.Render(recorder, http.StatusCreated, "index.html", struct{}{}); err == nil {
		t.Fatal("missing template key did not return an error")
	}
	if recorder.Code != http.StatusOK || recorder.Body.Len() != 0 {
		t.Fatalf("template error committed response = %d %q", recorder.Code, recorder.Body.String())
	}
}
