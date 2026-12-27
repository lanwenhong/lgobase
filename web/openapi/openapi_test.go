package openapi_test

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/lanwenhong/lgobase/web"
	"github.com/lanwenhong/lgobase/web/openapi"
)

func TestGenerateOpenAPIDocumentFromEngineRoutes(t *testing.T) {
	engine := web.New()
	if err := engine.GET("/users/:id", func(c *web.Context) {}); err != nil {
		t.Fatal(err)
	}
	if err := engine.POST("/files/*path", func(c *web.Context) {}); err != nil {
		t.Fatal(err)
	}
	document, err := openapi.FromEngine(engine, "orders", "1.0.0")
	if err != nil {
		t.Fatal(err)
	}
	if document.OpenAPI != "3.0.3" || document.Info.Title != "orders" {
		t.Fatalf("document header = %#v", document)
	}
	operation := document.Paths["/users/{id}"]["get"]
	if operation.OperationID != "get_users_id" || len(operation.Parameters) != 1 || operation.Parameters[0].Name != "id" {
		t.Fatalf("operation = %#v", operation)
	}
	encoded, err := openapi.Marshal(document)
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatal(err)
	}
}

func TestOpenAPINilEngine(t *testing.T) {
	if _, err := openapi.FromEngine(nil, "", ""); !errors.Is(err, openapi.ErrNilEngine) {
		t.Fatalf("nil engine error = %v", err)
	}
}
