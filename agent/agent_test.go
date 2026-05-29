package agent_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/maneeshsagar/gouse/agent"
	"github.com/maneeshsagar/gouse/internal/llm"
	"go.uber.org/goleak"
)

func TestMain(m *testing.M) {
	goleak.VerifyTestMain(m)
}

// TestMemoryRingBuffer verifies the ring buffer semantics.
func TestMemoryRingBuffer(t *testing.T) {
	mem := agent.NewMemory(3)

	if mem.Len() != 0 {
		t.Fatalf("expected 0, got %d", mem.Len())
	}

	mem.Add("step 0")
	mem.Add("step 1")
	mem.Add("step 2")
	mem.Add("step 3") // overwrites step 0

	if mem.Len() != 3 {
		t.Fatalf("expected 3, got %d", mem.Len())
	}

	entries := mem.Entries()
	if entries[0] != "step 1" {
		t.Errorf("expected 'step 1', got %q", entries[0])
	}
	if entries[2] != "step 3" {
		t.Errorf("expected 'step 3', got %q", entries[2])
	}
}

func TestMemorySummarize(t *testing.T) {
	mem := agent.NewMemory(5)
	mem.Add("navigated to example.com")
	mem.Add("clicked sign in")

	s := mem.Summarize()
	if s == "" {
		t.Fatal("expected non-empty summary")
	}
	if len(s) == 0 {
		t.Error("summary should contain entries")
	}
}

func TestMemoryEmpty(t *testing.T) {
	mem := agent.NewMemory(5)
	if mem.Summarize() != "" {
		t.Error("empty memory should summarize to empty string")
	}
	if mem.Entries() != nil {
		t.Error("empty memory entries should be nil")
	}
}

// TestMockLLMToolCall verifies the MockLLM emits the right tool calls.
func TestMockLLMToolCall(t *testing.T) {
	mock := &llm.MockLLM{
		Steps: [][]llm.ToolCall{
			{{Name: "navigate", Input: json.RawMessage(`{"url":"https://example.com"}`)}},
			{{Name: "done", Input: json.RawMessage(`{"result":"done"}`)}},
		},
	}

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
	if len(calls) != 1 || calls[0].Name != "navigate" {
		t.Errorf("unexpected calls: %v", calls)
	}
}

// TestBuildPrompt verifies the prompt builder produces a valid messages slice.
func TestBuildPrompt(t *testing.T) {
	mem := agent.NewMemory(5)
	mem.Add("navigated to example.com")

	msgs := agent.BuildPrompt("Find the price", mem, nil, nil, nil, nil)

	if len(msgs) < 2 {
		t.Fatalf("expected at least 2 messages (system + user), got %d", len(msgs))
	}
	if msgs[0].Role != "system" {
		t.Errorf("first message should be system, got %q", msgs[0].Role)
	}
	last := msgs[len(msgs)-1]
	if last.Role != "user" {
		t.Errorf("last message should be user, got %q", last.Role)
	}
	if last.Content == "" {
		t.Error("user message content should not be empty")
	}
}

// TestBuildPromptWithHistory verifies that conversation history is inserted
// between the system message and the current user turn.
func TestBuildPromptWithHistory(t *testing.T) {
	mem := agent.NewMemory(5)
	history := []llm.Message{
		{Role: llm.RoleAssistant, ToolCalls: []llm.ToolCall{{Name: "navigate", Input: json.RawMessage(`{"url":"https://example.com"}`)}}},
		{Role: llm.RoleTool, Content: "navigated to https://example.com", ToolCallID: "tc_1"},
	}

	msgs := agent.BuildPrompt("Find the price", mem, nil, nil, nil, history)

	// Expected: [system, assistant (tool call), tool result, user]
	if len(msgs) != 4 {
		t.Fatalf("expected 4 messages, got %d", len(msgs))
	}
	if msgs[0].Role != "system" {
		t.Errorf("msg[0] should be system, got %q", msgs[0].Role)
	}
	if msgs[1].Role != llm.RoleAssistant {
		t.Errorf("msg[1] should be assistant, got %q", msgs[1].Role)
	}
	if msgs[2].Role != llm.RoleTool {
		t.Errorf("msg[2] should be tool, got %q", msgs[2].Role)
	}
	if msgs[3].Role != llm.RoleUser {
		t.Errorf("msg[3] should be user, got %q", msgs[3].Role)
	}
}
