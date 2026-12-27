package router_test

import (
	"errors"
	"testing"

	"github.com/lanwenhong/lgobase/web/router"
)

func TestTableMatchesStaticParamAndWildcardWithPriority(t *testing.T) {
	table := router.New()
	var err error
	if table, err = table.Add("GET", "/users/:id", "param"); err != nil {
		t.Fatal(err)
	}
	if table, err = table.Add("GET", "/users/list", "static"); err != nil {
		t.Fatal(err)
	}
	if table, err = table.Add("GET", "/files/*path", "wildcard"); err != nil {
		t.Fatal(err)
	}

	value, params, allowed, ok := table.Match("GET", "/users/list")
	if !ok || value != "static" || len(params) != 0 || len(allowed) != 0 {
		t.Fatalf("static match = %#v %#v %#v %v", value, params, allowed, ok)
	}
	value, params, _, ok = table.Match("GET", "/users/42")
	if !ok || value != "param" || len(params) != 1 || params[0].Key != "id" || params[0].Value != "42" {
		t.Fatalf("param match = %#v %#v %v", value, params, ok)
	}
	value, params, _, ok = table.Match("GET", "/files/a/b.txt")
	if !ok || value != "wildcard" || len(params) != 1 || params[0].Value != "a/b.txt" {
		t.Fatalf("wildcard match = %#v %#v %v", value, params, ok)
	}
}

func TestTableReportsAllowedMethods(t *testing.T) {
	table, err := router.New().Add("POST", "/orders", "post")
	if err != nil {
		t.Fatal(err)
	}
	value, params, allowed, ok := table.Match("GET", "/orders")
	if ok || value != nil || params != nil || len(allowed) != 1 || allowed[0] != "POST" {
		t.Fatalf("method mismatch = %#v %#v %#v %v", value, params, allowed, ok)
	}
}

func TestTableRejectsConflictsAndInvalidPatterns(t *testing.T) {
	table, err := router.New().Add("GET", "/users/:id", "first")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := table.Add("GET", "/users/:name", "second"); !errors.Is(err, router.ErrRouteConflict) {
		t.Fatalf("different parameter name error = %v", err)
	}
	if _, err := table.Add("GET", "/users/:id", "duplicate"); !errors.Is(err, router.ErrRouteConflict) {
		t.Fatalf("duplicate error = %v", err)
	}
	for _, path := range []string{"users", "/files/*path/rest", "/users/:", "/users/:id/:id", "/users/*"} {
		if _, err := table.Add("GET", path, "invalid"); !errors.Is(err, router.ErrInvalidPath) && !errors.Is(err, router.ErrInvalidPattern) {
			t.Fatalf("path %q error = %v", path, err)
		}
	}
}

func TestTableSnapshotsAreIndependent(t *testing.T) {
	first, err := router.New().Add("GET", "/first", "first")
	if err != nil {
		t.Fatal(err)
	}
	second, err := first.Add("GET", "/second", "second")
	if err != nil {
		t.Fatal(err)
	}
	if value, _, _, ok := first.Match("GET", "/second"); ok || value != nil {
		t.Fatal("old snapshot changed")
	}
	if value, _, _, ok := second.Match("GET", "/second"); !ok || value != "second" {
		t.Fatalf("new snapshot = %#v %v", value, ok)
	}
}

func TestTableMatchWithParamsReusesCallerStorage(t *testing.T) {
	table, err := router.New().Add("GET", "/items/:id/:name", "matched")
	if err != nil {
		t.Fatal(err)
	}
	storage := make(router.Params, 0, 4)
	value, params, allowed, ok := table.MatchWithParams("GET", "/items/42/alice", storage)
	if !ok || value != "matched" || len(allowed) != 0 || len(params) != 2 {
		t.Fatalf("match = %#v %#v %#v %v", value, params, allowed, ok)
	}
	if &params[:1][0] != &storage[:1][0] {
		t.Fatal("route parameters did not reuse caller storage")
	}
	if params[0].Value != "42" || params[1].Value != "alice" {
		t.Fatalf("params = %#v", params)
	}
}

func TestTableFastSingleParamPreservesPathBoundaries(t *testing.T) {
	table, err := router.New().Add("GET", "/users/:id/profile", "profile")
	if err != nil {
		t.Fatal(err)
	}
	value, params, _, ok := table.Match("GET", "/users/42/profile")
	if !ok || value != "profile" || len(params) != 1 || params[0].Value != "42" {
		t.Fatalf("fast param match = %#v %#v %v", value, params, ok)
	}
	for _, path := range []string{"/users//profile", "/users/42/extra/profile", "/users/42?x=1/profile", "/users/42#fragment/profile"} {
		if value, _, _, ok := table.Match("GET", path); ok || value != nil {
			t.Fatalf("invalid fast param path %q matched %#v", path, value)
		}
	}
}

func TestTableFastMultiParamPreservesSegments(t *testing.T) {
	table, err := router.New().Add("GET", "/items/:category/detail/:id", "multi")
	if err != nil {
		t.Fatal(err)
	}
	storage := make(router.Params, 0, 2)
	value, params, ok := table.MatchMultiParam("GET", "/items/books/detail/42", storage)
	if !ok || value != "multi" || len(params) != 2 || params[0].Value != "books" || params[1].Value != "42" {
		t.Fatalf("fast multi match = %#v %#v %v", value, params, ok)
	}
	if &params[:1][0] != &storage[:1][0] {
		t.Fatal("fast multi matcher did not reuse caller storage")
	}
	for _, path := range []string{"/items//detail/42", "/items/books/detail/", "/items/books/detail/42?x=1", "/items/books/other/42"} {
		if value, _, ok := table.MatchMultiParam("GET", path, storage[:0]); ok || value != nil {
			t.Fatalf("invalid fast multi path %q matched %#v", path, value)
		}
	}
}

func TestTableFastWildcardPreservesCatchAllSemantics(t *testing.T) {
	table, err := router.New().Add("GET", "/files/*path", "wildcard")
	if err != nil {
		t.Fatal(err)
	}
	storage := make(router.Params, 0, 1)
	value, params, ok := table.MatchWildcard("GET", "/files/a/b.txt", storage)
	if !ok || value != "wildcard" || len(params) != 1 || params[0].Key != "path" || params[0].Value != "a/b.txt" {
		t.Fatalf("fast wildcard match = %#v %#v %v", value, params, ok)
	}
	if &params[:1][0] != &storage[:1][0] {
		t.Fatal("fast wildcard matcher did not reuse caller storage")
	}
	value, params, ok = table.MatchWildcard("GET", "/files", storage[:0])
	if !ok || value != "wildcard" || len(params) != 1 || params[0].Value != "" {
		t.Fatalf("empty wildcard remainder = %#v %#v %v", value, params, ok)
	}
	for _, path := range []string{"/files/", "/files//a", "/files/a/", "/files/a//b", "/files/a?x=1", "/files/a#fragment"} {
		if value, _, ok := table.MatchWildcard("GET", path, storage[:0]); ok || value != nil {
			t.Fatalf("invalid fast wildcard path %q matched %#v", path, value)
		}
	}
}

func TestTableFastWildcardRootRoute(t *testing.T) {
	table, err := router.New().Add("GET", "/*path", "root-wildcard")
	if err != nil {
		t.Fatal(err)
	}
	for path, expected := range map[string]string{"/": "", "/a/b": "a/b"} {
		value, params, ok := table.MatchWildcard("GET", path, nil)
		if !ok || value != "root-wildcard" || len(params) != 1 || params[0].Value != expected {
			t.Fatalf("root wildcard %q = %#v %#v %v", path, value, params, ok)
		}
	}
}

func TestTableMatchFastPreservesParameterPriority(t *testing.T) {
	table, err := router.New().Add("GET", "/files/:id", "param")
	if err != nil {
		t.Fatal(err)
	}
	if table, err = table.Add("GET", "/files/*path", "wildcard"); err != nil {
		t.Fatal(err)
	}
	value, params, ok := table.MatchFast("GET", "/files/a", nil)
	if !ok || value != "param" || len(params) != 1 || params[0].Value != "a" {
		t.Fatalf("parameter priority = %#v %#v %v", value, params, ok)
	}
	value, params, ok = table.MatchFast("GET", "/files/a/b", nil)
	if !ok || value != "wildcard" || len(params) != 1 || params[0].Value != "a/b" {
		t.Fatalf("wildcard fallback = %#v %#v %v", value, params, ok)
	}
}
