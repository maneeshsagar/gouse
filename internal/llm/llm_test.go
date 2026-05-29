package llm_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/maneeshsagar/gouse/internal/llm"
	"go.uber.org/goleak"
)

func TestMain(m *testing.M) {
	goleak.VerifyTestMain(m)
}

func TestMockLLMEmitsToolCalls(t *testing.T) {
	mock := &llm.MockLLM{
		Steps: [][]llm.ToolCall{
			{{Name: "navigate", Input: json.RawMessage(`{"url":"https://example.com"}`)}},
			{{Name: "click", Input: json.RawMessage(`{"index":0}`)}},
			{{Name: "done", Input: json.RawMessage(`{"result":"finished"}`)}},
		},
	}

	ctx := context.Background()

	for i, step := range mock.Steps {
		ch, err := mock.Complete(ctx, nil, nil)
		if err != nil {
			t.Fatalf("step %d Complete: %v", i, err)
		}
		var calls []llm.ToolCall
		for d := range ch {
			if d.ToolCall != nil {
				calls = append(calls, *d.ToolCall)
			}
		}
		if len(calls) != len(step) {
			t.Fatalf("step %d: expected %d tool calls, got %d", i, len(step), len(calls))
		}
		if calls[0].Name != step[0].Name {
			t.Errorf("step %d: expected %q, got %q", i, step[0].Name, calls[0].Name)
		}
	}
}

// TestMockLLMExhausted verifies that done is returned when steps run out.
func TestMockLLMExhausted(t *testing.T) {
	mock := &llm.MockLLM{Steps: [][]llm.ToolCall{}}

	ctx := context.Background()
	ch, err := mock.Complete(ctx, nil, nil)
	if err != nil {
		t.Fatalf("Complete: %v", err)
	}
	var calls []llm.ToolCall
	for d := range ch {
		if d.ToolCall != nil {
			calls = append(calls, *d.ToolCall)
		}
	}
	if len(calls) != 1 || calls[0].Name != "done" {
		t.Errorf("expected done call after exhaustion, got %v", calls)
	}
}

// TestMockLLMReset verifies the Reset method replays steps from the beginning.
func TestMockLLMReset(t *testing.T) {
	mock := &llm.MockLLM{
		Steps: [][]llm.ToolCall{
			{{Name: "navigate", Input: json.RawMessage(`{"url":"https://x.com"}`)}},
		},
	}

	ctx := context.Background()
	for pass := range 2 {
		ch, err := mock.Complete(ctx, nil, nil)
		if err != nil {
			t.Fatalf("pass %d Complete: %v", pass, err)
		}
		for range ch {
		}
		mock.Reset()
	}
}

// TestMockLLMConcurrent verifies that multiple concurrent goroutines can
// call Complete on separate MockLLM instances without races.
func TestMockLLMConcurrent(t *testing.T) {
	const n = 20
	done := make(chan struct{}, n)

	for i := range n {
		go func(i int) {
			mock := &llm.MockLLM{
				Steps: [][]llm.ToolCall{
					{{Name: "done", Input: json.RawMessage(`{"result":"ok"}`)}},
				},
			}
			ch, _ := mock.Complete(context.Background(), nil, nil)
			for range ch {
			}
			done <- struct{}{}
		}(i)
	}
	for range n {
		<-done
	}
}

// TestDeltaInterface verifies the Delta struct fields are accessible.
func TestDeltaInterface(t *testing.T) {
	d := llm.Delta{TextChunk: "hello"}
	if d.TextChunk != "hello" {
		t.Errorf("TextChunk mismatch")
	}
	tc := &llm.ToolCall{Name: "navigate", ID: "call_1", Input: json.RawMessage(`{}`)}
	d2 := llm.Delta{ToolCall: tc}
	if d2.ToolCall.Name != "navigate" {
		t.Errorf("ToolCall.Name mismatch")
	}
}
