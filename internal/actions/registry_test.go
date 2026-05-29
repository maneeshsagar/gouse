package actions_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/maneeshsagar/gouse/internal/actions"
	"github.com/maneeshsagar/gouse/internal/browser"
	"go.uber.org/goleak"
)

func TestMain(m *testing.M) {
	goleak.VerifyTestMain(m)
}

func noop(_ context.Context, _ json.RawMessage, _ *browser.BrowserSession, _ *browser.Tab) (actions.ActionResult, error) {
	return actions.ActionResult{Content: "noop"}, nil
}

func TestRegisterAndSchemas(t *testing.T) {
	r := actions.NewRegistry()
	r.Register("action_a", actions.ToolSchema{
		Description: "action a",
		InputSchema: json.RawMessage(`{"type":"object"}`),
	}, noop)
	r.Register("action_b", actions.ToolSchema{
		Description: "action b",
		InputSchema: json.RawMessage(`{"type":"object"}`),
	}, noop)

	schemas := r.Schemas()
	if len(schemas) != 2 {
		t.Fatalf("expected 2 schemas, got %d", len(schemas))
	}
}

func TestDispatch(t *testing.T) {
	r := actions.NewRegistry()
	r.Register("greet", actions.ToolSchema{
		Description: "greets",
		InputSchema: json.RawMessage(`{"type":"object"}`),
	}, func(_ context.Context, _ json.RawMessage, _ *browser.BrowserSession, _ *browser.Tab) (actions.ActionResult, error) {
		return actions.ActionResult{Content: "hello"}, nil
	})

	result, err := r.Dispatch(context.Background(), "greet", nil, nil, nil)
	if err != nil {
		t.Fatalf("Dispatch: %v", err)
	}
	if result.Content != "hello" {
		t.Fatalf("unexpected content: %q", result.Content)
	}
}

func TestDispatchUnknown(t *testing.T) {
	r := actions.NewRegistry()
	_, err := r.Dispatch(context.Background(), "nonexistent", nil, nil, nil)
	if err == nil {
		t.Fatal("expected error for unknown action, got nil")
	}
	var unknown *actions.UnknownActionError
	if !errors.As(err, &unknown) {
		t.Fatalf("expected *UnknownActionError, got %T: %v", err, err)
	}
	if unknown.Name != "nonexistent" {
		t.Fatalf("unexpected name: %q", unknown.Name)
	}
}

func TestRegisterDuplicate(t *testing.T) {
	r := actions.NewRegistry()
	r.Register("dupe", actions.ToolSchema{InputSchema: json.RawMessage(`{}`)}, noop)

	defer func() {
		if recover() == nil {
			t.Error("expected panic for duplicate registration, got none")
		}
	}()

	r.Register("dupe", actions.ToolSchema{InputSchema: json.RawMessage(`{}`)}, noop)
}

func TestSchemaFrom(t *testing.T) {
	type Params struct {
		URL     string `json:"url"               desc:"The URL"`
		Quality int    `json:"quality,omitempty" desc:"Quality 0-100"`
		Flag    bool   `json:"flag"              desc:"A boolean flag"`
	}

	schema := actions.SchemaFrom[Params]()
	var s map[string]any
	if err := json.Unmarshal(schema, &s); err != nil {
		t.Fatalf("unmarshal schema: %v", err)
	}

	props, ok := s["properties"].(map[string]any)
	if !ok {
		t.Fatalf("no 'properties' in schema: %s", schema)
	}
	for _, want := range []string{"url", "quality", "flag"} {
		if _, ok := props[want]; !ok {
			t.Errorf("missing property %q in schema", want)
		}
	}

	// Non-omitempty fields must be in required.
	req, _ := s["required"].([]any)
	reqSet := make(map[string]bool)
	for _, r := range req {
		if name, ok := r.(string); ok {
			reqSet[name] = true
		}
	}
	if !reqSet["url"] {
		t.Error("url should be in required (no omitempty)")
	}
	if reqSet["quality"] {
		t.Error("quality should NOT be in required (omitempty)")
	}
}

// TestDoneActionSignals verifies the built-in done action sets Done=true.
func TestDoneActionSignals(t *testing.T) {
	r := actions.NewRegistry()
	actions.RegisterBuiltins(r)

	params, _ := json.Marshal(map[string]string{"result": "task finished"})
	result, err := r.Dispatch(context.Background(), "done", params, nil, nil)
	if err != nil {
		t.Fatalf("done action: %v", err)
	}
	if !result.Done {
		t.Error("done action must set Done=true")
	}
	if result.Content != "task finished" {
		t.Errorf("unexpected content: %q", result.Content)
	}
}

// TestBuiltinsRegistered verifies all expected built-in action names are present.
func TestBuiltinsRegistered(t *testing.T) {
	r := actions.NewRegistry()
	actions.RegisterBuiltins(r)

	schemas := r.Schemas()
	names := make(map[string]bool, len(schemas))
	for _, s := range schemas {
		names[s.Name] = true
	}

	expected := []string{
		"navigate", "click", "input_text", "scroll", "extract_content",
		"screenshot", "switch_tab", "close_tab", "evaluate_js", "select_dropdown",
		"send_keys", "find_text", "go_back", "write_file", "read_file", "done",
	}
	for _, name := range expected {
		if !names[name] {
			t.Errorf("built-in action %q not registered", name)
		}
	}
}
