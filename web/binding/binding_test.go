package binding_test

import (
	"bytes"
	"errors"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/lanwenhong/lgobase/web/binding"
)

func TestBindJSONPathAndValidation(t *testing.T) {
	type request struct {
		ID   int64  `path:"id" validate:"gt=0"`
		Name string `json:"name" validate:"required"`
		Age  int    `json:"age" validate:"gte=18"`
	}
	req := httptest.NewRequest(http.MethodPost, "/users/7", strings.NewReader(`{"name":"alice","age":20}`))
	req.Header.Set("Content-Type", "application/json")
	var destination request
	if err := binding.Bind(req, map[string]string{"id": "7"}, &destination, binding.DefaultConfig()); err != nil {
		t.Fatal(err)
	}
	if destination.ID != 7 || destination.Name != "alice" || destination.Age != 20 {
		t.Fatalf("destination = %#v", destination)
	}
}

func TestBindRejectsUnknownJSONByDefaultAndCanAllowIt(t *testing.T) {
	type request struct {
		Name string `json:"name"`
	}
	body := `{"name":"alice","unexpected":"value"}`
	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	var destination request
	if err := binding.Bind(req, nil, &destination, binding.Config{}); !errors.Is(err, binding.ErrUnknownField) {
		t.Fatalf("unknown field error = %v", err)
	}
	req = httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if err := binding.Bind(req, nil, &destination, binding.Config{MaxBodyBytes: 1024}); err != nil {
		t.Fatal(err)
	}
}

func TestBindQueryHeaderCookieAndSlices(t *testing.T) {
	type request struct {
		ID    int64     `query:"id" validate:"required,gt=0"`
		Tags  []string  `query:"tag" validate:"min=1"`
		When  time.Time `query:"when"`
		Token string    `header:"X-Token"`
		User  string    `cookie:"user"`
	}
	req := httptest.NewRequest(http.MethodGet, "/?id=8&tag=a&tag=b&when=2026-12-25T10:00:00Z", nil)
	req.Header.Set("X-Token", "token-1")
	req.AddCookie(&http.Cookie{Name: "user", Value: "wen"})
	var destination request
	if err := binding.Bind(req, nil, &destination, binding.DefaultConfig()); err != nil {
		t.Fatal(err)
	}
	if destination.ID != 8 || len(destination.Tags) != 2 || destination.Token != "token-1" || destination.User != "wen" || destination.When.IsZero() {
		t.Fatalf("destination = %#v", destination)
	}

	req = httptest.NewRequest(http.MethodGet, "/", nil)
	req.AddCookie(&http.Cookie{Name: "tag", Value: "a"})
	req.AddCookie(&http.Cookie{Name: "tag", Value: "b"})
	var repeated struct {
		Tags []string `cookie:"tag"`
	}
	if err := binding.Bind(req, nil, &repeated, binding.DefaultConfig()); err != nil {
		t.Fatal(err)
	}
	if len(repeated.Tags) != 2 || repeated.Tags[0] != "a" || repeated.Tags[1] != "b" {
		t.Fatalf("repeated cookies = %#v", repeated.Tags)
	}
}

func TestBindAllocatesNestedPointers(t *testing.T) {
	type address struct {
		City string `query:"city"`
	}
	type request struct {
		Address *address `validate:"required"`
		IDs     []int    `query:"id"`
	}
	req := httptest.NewRequest(http.MethodGet, "/?city=shanghai&id=1&id=2", nil)
	var destination request
	if err := binding.Bind(req, nil, &destination, binding.DefaultConfig()); err != nil {
		t.Fatal(err)
	}
	if destination.Address == nil || destination.Address.City != "shanghai" || len(destination.IDs) != 2 {
		t.Fatalf("destination = %#v", destination)
	}
}

func TestBindFormMultipartAndBodyLimit(t *testing.T) {
	type formRequest struct {
		Name  string `form:"name" validate:"required"`
		Count int    `form:"count" validate:"gte=1"`
	}
	form := url.Values{"name": {"alice"}, "count": {"2"}}
	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	var destination formRequest
	if err := binding.Bind(req, nil, &destination, binding.DefaultConfig()); err != nil {
		t.Fatal(err)
	}
	if destination.Name != "alice" || destination.Count != 2 {
		t.Fatalf("form destination = %#v", destination)
	}

	var body bytes.Buffer
	multipartWriter := multipart.NewWriter(&body)
	if err := multipartWriter.WriteField("name", "bob"); err != nil {
		t.Fatal(err)
	}
	if err := multipartWriter.Close(); err != nil {
		t.Fatal(err)
	}
	req = httptest.NewRequest(http.MethodPost, "/", &body)
	req.Header.Set("Content-Type", multipartWriter.FormDataContentType())
	destination = formRequest{}
	if err := binding.Bind(req, nil, &destination, binding.DefaultConfig()); err != nil {
		t.Fatal(err)
	}
	if destination.Name != "bob" {
		t.Fatalf("multipart destination = %#v", destination)
	}

	req = httptest.NewRequest(http.MethodPost, "/", strings.NewReader(strings.Repeat("x", 32)))
	req.Header.Set("Content-Type", "application/json")
	if err := binding.Bind(req, nil, &destination, binding.Config{MaxBodyBytes: 8}); !errors.Is(err, binding.ErrBodyTooLarge) {
		t.Fatalf("body limit error = %v", err)
	}

	// Chunked or otherwise unknown-length requests use the streaming limiter.
	req = httptest.NewRequest(http.MethodPost, "/", strings.NewReader(strings.Repeat("x", 32)))
	req.ContentLength = -1
	req.Header.Set("Content-Type", "application/json")
	if err := binding.Bind(req, nil, &destination, binding.Config{MaxBodyBytes: 8}); !errors.Is(err, binding.ErrBodyTooLarge) {
		t.Fatalf("unknown-length body limit error = %v", err)
	}
}

func TestBindJSONRejectsTrailingValueWithUnknownLength(t *testing.T) {
	for _, contentLength := range []int64{-1, int64(len(`{"name":"alice"}{"name":"bob"}`))} {
		req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"name":"alice"}{"name":"bob"}`))
		req.ContentLength = contentLength
		req.Header.Set("Content-Type", "application/json")
		var destination struct {
			Name string `json:"name"`
		}
		if err := binding.BindJSON(req, &destination, binding.DefaultConfig()); !errors.Is(err, binding.ErrInvalidJSON) {
			t.Fatalf("content length %d trailing JSON error = %v", contentLength, err)
		}
	}
}

func TestBindErrorsDoNotEchoSubmittedValues(t *testing.T) {
	type request struct {
		Count int `query:"count"`
	}
	req := httptest.NewRequest(http.MethodGet, "/?count=secret-value", nil)
	var destination request
	err := binding.Bind(req, nil, &destination, binding.DefaultConfig())
	if err == nil || strings.Contains(err.Error(), "secret-value") {
		t.Fatalf("unsafe binding error = %v", err)
	}
}

func TestBindUsesCustomValidator(t *testing.T) {
	called := false
	config := binding.DefaultConfig()
	config.Validator = binding.ValidatorFunc(func(value any) error {
		called = true
		return errors.New("custom validation failed")
	})
	req := httptest.NewRequest(http.MethodGet, "/?name=alice", nil)
	var destination struct {
		Name string `query:"name"`
	}
	err := binding.Bind(req, nil, &destination, config)
	if !called || err == nil || err.Error() != "custom validation failed" {
		t.Fatalf("custom validator called=%v error=%v", called, err)
	}
}
