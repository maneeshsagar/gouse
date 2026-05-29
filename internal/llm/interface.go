// Package llm provides a unified streaming LLM interface and implementations
// for Anthropic, OpenAI, and Google Gemini.
package llm

import (
	"context"
	"encoding/json"
)

// Role constants for Message.Role.
const (
	RoleUser      = "user"
	RoleAssistant = "assistant"
	RoleTool      = "tool"
)

// Message is a single entry in the conversation history.
type Message struct {
	// Role is one of RoleUser, RoleAssistant, or RoleTool.
	Role string
	// Content is the text content of the message.
	Content string
	// ToolCallID is set on tool-result messages (RoleTool) to tie them back to
	// the originating tool call.
	ToolCallID string
	// ToolCalls holds tool calls made by the assistant in this message.
	// Populated when Role == RoleAssistant.
	ToolCalls []ToolCall
}

// ToolCall represents a single tool call requested by the LLM.
type ToolCall struct {
	// ID is the provider-assigned identifier for this call.
	ID string
	// Name is the action name (matches a registered action in the Registry).
	Name string
	// Input is the raw JSON parameters chosen by the LLM.
	Input json.RawMessage
}

// Delta is a streaming chunk emitted by LLM.Complete.
// At most one of TextChunk, ToolCall, and Err will be set per Delta.
type Delta struct {
	// TextChunk is a partial text token from the LLM's response.
	TextChunk string
	// ToolCall is non-nil when a complete tool call has been parsed.
	// The channel emits it as soon as all parameters have been received.
	ToolCall *ToolCall
	// Err is non-nil if the stream terminated with an error.
	// It is always the last delta emitted before the channel closes.
	Err error
}

// ToolSchema describes a tool (action) for the LLM.
// This mirrors actions.ToolSchema but lives here to break the import cycle.
type ToolSchema struct {
	// Name is the action identifier.
	Name string `json:"name"`
	// Description explains what the tool does.
	Description string `json:"description"`
	// InputSchema is a JSON Schema object.
	InputSchema json.RawMessage `json:"input_schema"`
}

// LLM is the interface implemented by all provider clients.
// Complete sends the conversation and tools to the provider and returns a
// channel of streaming deltas. The channel is closed when the stream ends.
// The caller must drain the channel to avoid goroutine leaks.
type LLM interface {
	Complete(ctx context.Context, messages []Message, tools []ToolSchema) (<-chan Delta, error)
}
