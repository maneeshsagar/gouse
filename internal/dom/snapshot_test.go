package dom_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/maneeshsagar/gouse/internal/dom"
	"go.uber.org/goleak"
)

func TestMain(m *testing.M) {
	goleak.VerifyTestMain(m)
}

// mockTab is a fake tabClient that returns scripted responses.
type mockTab struct {
	// responses maps expression prefixes to return values.
	responses map[string]json.RawMessage
	calls     int
}

func (m *mockTab) Evaluate(_ context.Context, expr string) (json.RawMessage, error) {
	m.calls++
	for prefix, val := range m.responses {
		if strings.Contains(expr, prefix) {
			return val, nil
		}
	}
	return nil, fmt.Errorf("mockTab: unhandled expression: %.60s", expr)
}

// fixtureElements generates a JSON-encoded element array of the given size.
func fixtureElements(n int) string {
	type elem struct {
		Index       int    `json:"index"`
		Tag         string `json:"tag"`
		Role        string `json:"role"`
		Text        string `json:"text"`
		Selector    string `json:"selector"`
		X           int    `json:"x"`
		Y           int    `json:"y"`
		W           int    `json:"w"`
		H           int    `json:"h"`
		Clickable   bool   `json:"clickable"`
		Editable    bool   `json:"editable"`
		InViewport  bool   `json:"inViewport"`
		Placeholder string `json:"placeholder"`
		Href        string `json:"href"`
		Value       string `json:"value"`
	}
	elems := make([]elem, n)
	for i := range elems {
		switch i % 3 {
		case 0:
			elems[i] = elem{Index: i, Tag: "button", Text: fmt.Sprintf("Button %d", i),
				Selector: fmt.Sprintf("#btn-%d", i), X: i * 10, Y: i * 5, W: 100, H: 30,
				Clickable: true, InViewport: true}
		case 1:
			elems[i] = elem{Index: i, Tag: "input", Placeholder: fmt.Sprintf("Enter value %d", i),
				Selector: fmt.Sprintf("input:nth-of-type(%d)", i), X: i * 10, Y: i*5 + 40,
				W: 200, H: 24, Editable: true, InViewport: true}
		case 2:
			elems[i] = elem{Index: i, Tag: "a", Text: fmt.Sprintf("Link %d", i),
				Href:     fmt.Sprintf("/page/%d", i),
				Selector: fmt.Sprintf("a:nth-of-type(%d)", i), X: i * 10, Y: i*5 + 80,
				W: 120, H: 20, Clickable: true, InViewport: i%2 == 0}
		}
	}
	data, _ := json.Marshal(elems)
	// The JS returns JSON.stringify, so wrap in a JSON string.
	s, _ := json.Marshal(string(data))
	return string(s)
}

func makeTab(n int) *mockTab {
	hashResp, _ := json.Marshal(fmt.Sprintf("%d|fixture content", n*1000))
	elemResp := json.RawMessage(fixtureElements(n))
	return &mockTab{
		responses: map[string]json.RawMessage{
			"document.documentElement.innerHTML.length": hashResp,
			"(function()":                               elemResp,
		},
	}
}

func TestSnapshotBasic(t *testing.T) {
	tab := makeTab(5)
	s := &dom.Snapshotter{}

	elems, err := s.Snapshot(context.Background(), tab)
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(elems) != 5 {
		t.Fatalf("expected 5 elements, got %d", len(elems))
	}
	// Indices must be sequential.
	for i, e := range elems {
		if e.Index != i {
			t.Errorf("element %d has index %d", i, e.Index)
		}
	}
}

func TestSnapshotCache(t *testing.T) {
	tab := makeTab(10)
	s := &dom.Snapshotter{}

	first, err := s.Snapshot(context.Background(), tab)
	if err != nil {
		t.Fatalf("first Snapshot: %v", err)
	}

	callsAfterFirst := tab.calls

	// Second call with same tab state should hit cache.
	second, err := s.Snapshot(context.Background(), tab)
	if err != nil {
		t.Fatalf("second Snapshot: %v", err)
	}

	if tab.calls != callsAfterFirst+1 {
		// Only the hash call should fire, not the full extract.
		t.Errorf("expected 1 extra call (hash only) on cache hit, got %d extra", tab.calls-callsAfterFirst)
	}

	if len(first) != len(second) {
		t.Errorf("cached result length mismatch: %d vs %d", len(first), len(second))
	}
}

func TestSnapshotInvalidate(t *testing.T) {
	tab := makeTab(10)
	s := &dom.Snapshotter{}

	if _, err := s.Snapshot(context.Background(), tab); err != nil {
		t.Fatalf("first Snapshot: %v", err)
	}
	callsBefore := tab.calls

	s.Invalidate()

	if _, err := s.Snapshot(context.Background(), tab); err != nil {
		t.Fatalf("second Snapshot after Invalidate: %v", err)
	}

	if tab.calls <= callsBefore {
		t.Error("expected extra calls after Invalidate, cache was not cleared")
	}
}

func TestToPromptString(t *testing.T) {
	elems := []dom.Element{
		{Index: 0, Tag: "button", Text: "Sign in", Clickable: true},
		{Index: 1, Tag: "input", Placeholder: "Email", Editable: true},
		{Index: 2, Tag: "a", Text: "Home", Href: "/", Clickable: true},
	}
	out := dom.ToPromptString(elems)
	if !strings.Contains(out, `[0] <button> "Sign in"`) {
		t.Errorf("missing button line in: %s", out)
	}
	if !strings.Contains(out, `placeholder="Email"`) {
		t.Errorf("missing placeholder in: %s", out)
	}
	if !strings.Contains(out, `href=/`) {
		t.Errorf("missing href in: %s", out)
	}
}

func TestToPromptStringEmpty(t *testing.T) {
	out := dom.ToPromptString(nil)
	if out == "" {
		t.Error("expected non-empty output for nil slice")
	}
}

// BenchmarkDOMExtraction measures snapshot + serialise throughput for a
// 500-element page. Target: < 2 allocs per element.
func BenchmarkDOMExtraction(b *testing.B) {
	tab := makeTab(500)
	s := &dom.Snapshotter{}
	ctx := context.Background()

	// Prime the snapshotter once outside the loop.
	elems, err := s.Snapshot(ctx, tab)
	if err != nil {
		b.Fatalf("Snapshot: %v", err)
	}
	_ = dom.ToPromptString(elems)

	b.ReportAllocs()
	b.ResetTimer()

	for b.Loop() {
		// Invalidate to force a fresh extraction each iteration.
		s.Invalidate()
		elems, err := s.Snapshot(ctx, tab)
		if err != nil {
			b.Fatalf("Snapshot: %v", err)
		}
		_ = dom.ToPromptString(elems)
	}
}

// BenchmarkSerialize measures serialisation alone.
func BenchmarkSerialize(b *testing.B) {
	tab := makeTab(500)
	s := &dom.Snapshotter{}
	elems, _ := s.Snapshot(context.Background(), tab)

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		_ = dom.ToPromptString(elems)
	}
}
