package tools_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/maneeshsagar/gouse/internal/actions"
	"github.com/maneeshsagar/gouse/internal/browser"
	"github.com/maneeshsagar/gouse/tools"
	"go.uber.org/goleak"
)

func TestMain(m *testing.M) {
	goleak.VerifyTestMain(m)
}

type SearchParams struct {
	Query      string `json:"query"               desc:"search query"`
	MaxResults int    `json:"max_results,omitempty" desc:"max results (default 10)"`
}

func TestRegisterAndDispatch(t *testing.T) {
	r := actions.NewRegistry()

	called := false
	var gotParams SearchParams

	tools.Register(r, "search", "Search the web",
		func(_ context.Context, p SearchParams, _ *browser.BrowserSession, _ *browser.Tab) (actions.ActionResult, error) {
			called = true
			gotParams = p
			return actions.ActionResult{Content: "results for: " + p.Query}, nil
		},
	)

	params, _ := json.Marshal(SearchParams{Query: "golang", MaxResults: 5})
	result, err := r.Dispatch(context.Background(), "search", params, nil, nil)
	if err != nil {
		t.Fatalf("Dispatch: %v", err)
	}
	if !called {
		t.Error("handler was not called")
	}
	if gotParams.Query != "golang" {
		t.Errorf("expected query='golang', got %q", gotParams.Query)
	}
	if result.Content != "results for: golang" {
		t.Errorf("unexpected content: %q", result.Content)
	}
}

// TestRegisterSchemaGeneration verifies that SchemaFrom generates correct JSON.
func TestRegisterSchemaGeneration(t *testing.T) {
	r := actions.NewRegistry()

	tools.Register(r, "typed_tool", "test tool",
		func(_ context.Context, _ SearchParams, _ *browser.BrowserSession, _ *browser.Tab) (actions.ActionResult, error) {
			return actions.ActionResult{}, nil
		},
	)

	schemas := r.Schemas()
	if len(schemas) != 1 {
		t.Fatalf("expected 1 schema, got %d", len(schemas))
	}

	s := schemas[0]
	if s.Name != "typed_tool" {
		t.Errorf("schema name mismatch: %q", s.Name)
	}

	var schema map[string]any
	if err := json.Unmarshal(s.InputSchema, &schema); err != nil {
		t.Fatalf("parse schema: %v", err)
	}
	props, ok := schema["properties"].(map[string]any)
	if !ok {
		t.Fatalf("no properties in schema: %s", s.InputSchema)
	}
	if _, ok := props["query"]; !ok {
		t.Error("missing 'query' in schema properties")
	}
}

// TestDomainNotAllowedError verifies error type and message.
func TestDomainNotAllowedError(t *testing.T) {
	err := &tools.DomainNotAllowedError{Name: "search", Domains: []string{"example.com"}}
	if err.Error() == "" {
		t.Error("error message should not be empty")
	}
	var target *tools.DomainNotAllowedError
	if !errors.As(err, &target) {
		t.Error("errors.As should find DomainNotAllowedError")
	}
}
