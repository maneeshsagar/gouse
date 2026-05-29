// Package actions provides a typed action registry for browser automation.
// The LLM chooses an action name and parameters; the registry dispatches to
// the registered handler in O(1) time.
package actions

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"

	"github.com/maneeshsagar/gouse/internal/browser"
)

// ActionResult is returned by every action handler.
type ActionResult struct {
	// Content is a human-readable summary of what the action did.
	Content string
	// Done signals that the overall task is complete and the agent should stop.
	Done bool
	// Error holds any error that occurred during the action.
	Error error
}

// Handler is the function type for action implementations.
type Handler func(ctx context.Context, params json.RawMessage, s *browser.BrowserSession, tab *browser.Tab) (ActionResult, error)

// ToolSchema is the JSON schema descriptor sent to the LLM as a tool definition.
type ToolSchema struct {
	// Name is the action identifier used by the LLM.
	Name string `json:"name"`
	// Description explains what the action does.
	Description string `json:"description"`
	// InputSchema is a JSON Schema object describing the action's parameters.
	InputSchema json.RawMessage `json:"input_schema"`
}

type registered struct {
	handler Handler
	schema  ToolSchema
}

// Registry maps action names to their handlers and schemas.
// All methods are safe for concurrent use.
type Registry struct {
	mu      sync.RWMutex
	actions map[string]registered
}

// NewRegistry creates an empty Registry.
func NewRegistry() *Registry {
	return &Registry{actions: make(map[string]registered)}
}

// Register adds a named action with its handler and tool schema.
// Panics if an action with the same name is already registered.
func (r *Registry) Register(name string, schema ToolSchema, h Handler) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.actions[name]; exists {
		panic(fmt.Sprintf("actions: duplicate action name %q", name))
	}
	schema.Name = name
	r.actions[name] = registered{handler: h, schema: schema}
}

// Dispatch looks up the handler for name and calls it. Returns ErrUnknownAction
// if name is not registered.
func (r *Registry) Dispatch(ctx context.Context, name string, params json.RawMessage, s *browser.BrowserSession, tab *browser.Tab) (ActionResult, error) {
	r.mu.RLock()
	reg, ok := r.actions[name]
	r.mu.RUnlock()
	if !ok {
		return ActionResult{}, &UnknownActionError{Name: name}
	}
	return reg.handler(ctx, params, s, tab)
}

// Schemas returns the tool schemas for all registered actions, suitable for
// sending to the LLM as the tools list.
func (r *Registry) Schemas() []ToolSchema {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]ToolSchema, 0, len(r.actions))
	for _, reg := range r.actions {
		out = append(out, reg.schema)
	}
	return out
}

// UnknownActionError is returned when Dispatch is called with an unregistered name.
type UnknownActionError struct {
	Name string
}

// Error implements the error interface.
func (e *UnknownActionError) Error() string {
	return fmt.Sprintf("actions: unknown action %q", e.Name)
}
