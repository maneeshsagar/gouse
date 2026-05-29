package llm

import (
	"context"
)

// MockLLM is a deterministic LLM implementation for tests and benchmarks.
// It replays a fixed sequence of tool calls, one step at a time.
// When steps are exhausted, it emits a "done" tool call.
type MockLLM struct {
	// Steps is a list of tool calls to return, one per Complete call.
	// Each element is a slice of tool calls emitted in that step.
	Steps [][]ToolCall
	call  int
}

// Complete returns the next step's tool calls as a closed channel.
// It is safe for concurrent use across multiple goroutines.
func (m *MockLLM) Complete(_ context.Context, _ []Message, _ []ToolSchema) (<-chan Delta, error) {
	ch := make(chan Delta, 8)

	var step []ToolCall
	if m.call < len(m.Steps) {
		step = m.Steps[m.call]
	} else {
		step = []ToolCall{{Name: "done", Input: []byte(`{"result":"mock task complete"}`)}}
	}
	m.call++

	go func() {
		defer close(ch)
		for i := range step {
			tc := step[i]
			ch <- Delta{ToolCall: &tc}
		}
	}()

	return ch, nil
}

// Reset resets the mock call counter so it can be reused.
func (m *MockLLM) Reset() {
	m.call = 0
}
