package llm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/google/generative-ai-go/genai"
	"google.golang.org/api/option"
)

// GeminiClient sends requests to the Google Gemini API.
// Default model is gemini-2.0-flash; override via Config.Model.
type GeminiClient struct {
	client *genai.Client
	model  string
}

// GeminiConfig holds configuration for the Gemini client.
type GeminiConfig struct {
	// APIKey is the Google AI API key. If empty, GOOGLE_API_KEY env var is used.
	APIKey string
	// Model is the model ID. Defaults to gemini-2.0-flash.
	Model string
}

// NewGeminiClient creates a new Gemini LLM client.
// Returns an error if the genai client cannot be initialised.
func NewGeminiClient(ctx context.Context, cfg GeminiConfig) (*GeminiClient, error) {
	opts := []option.ClientOption{}
	if cfg.APIKey != "" {
		opts = append(opts, option.WithAPIKey(cfg.APIKey))
	}

	client, err := genai.NewClient(ctx, opts...)
	if err != nil {
		return nil, fmt.Errorf("gemini: create client: %w", err)
	}

	model := "gemini-2.0-flash"
	if cfg.Model != "" {
		model = cfg.Model
	}

	return &GeminiClient{client: client, model: model}, nil
}

// Complete sends messages to Gemini and streams back Deltas.
func (c *GeminiClient) Complete(ctx context.Context, messages []Message, tools []ToolSchema) (<-chan Delta, error) {
	return withRetry(ctx, func() (<-chan Delta, error) {
		return c.stream(ctx, messages, tools)
	})
}

func (c *GeminiClient) stream(ctx context.Context, messages []Message, tools []ToolSchema) (<-chan Delta, error) {
	m := c.client.GenerativeModel(c.model)
	m.Tools = convertToolsGemini(tools)

	// Force function calling so Gemini always calls a tool — equivalent to
	// Anthropic's tool_choice:any and OpenAI's tool_choice:required.
	if len(tools) > 0 {
		m.ToolConfig = &genai.ToolConfig{
			FunctionCallingConfig: &genai.FunctionCallingConfig{
				Mode: genai.FunctionCallingAny,
			},
		}
	}

	history, lastUserMsg := convertMessagesGemini(messages)
	cs := m.StartChat()
	cs.History = history

	iter := cs.SendMessageStream(ctx, genai.Text(lastUserMsg))

	ch := make(chan Delta, 8)
	go func() {
		defer close(ch)

		for {
			resp, err := iter.Next()
			if err != nil {
				if !errors.Is(err, io.EOF) {
					// Real error — surface it so the caller can retry or fail fast.
					select {
					case ch <- Delta{Err: fmt.Errorf("gemini: stream: %w", err)}:
					case <-ctx.Done():
					}
				}
				return
			}
			for _, cand := range resp.Candidates {
				if cand.Content == nil {
					continue
				}
				for _, part := range cand.Content.Parts {
					switch p := part.(type) {
					case genai.Text:
						if string(p) != "" {
							select {
							case ch <- Delta{TextChunk: string(p)}:
							case <-ctx.Done():
								return
							}
						}
					case genai.FunctionCall:
						input, _ := json.Marshal(p.Args)
						tc := &ToolCall{
							Name:  p.Name,
							Input: input,
						}
						select {
						case ch <- Delta{ToolCall: tc}:
						case <-ctx.Done():
							return
						}
					}
				}
			}
		}
	}()

	return ch, nil
}

// convertMessagesGemini splits the message list into chat history and the
// final user message, which is sent separately via SendMessageStream.
//
// Gemini's chat API requires alternating user/model turns; this function
// enforces that constraint and handles tool-result messages.
func convertMessagesGemini(messages []Message) ([]*genai.Content, string) {
	var history []*genai.Content
	var lastUserText string

	for _, m := range messages {
		switch m.Role {
		case "system":
			// Gemini has no system role; prepend as a user turn so the model
			// sees the instructions, paired with a model acknowledgement.
			history = append(history,
				&genai.Content{Role: "user", Parts: []genai.Part{genai.Text(m.Content)}},
				&genai.Content{Role: "model", Parts: []genai.Part{genai.Text("Understood.")}},
			)
		case RoleUser:
			lastUserText = m.Content
			history = append(history, &genai.Content{
				Role:  "user",
				Parts: []genai.Part{genai.Text(m.Content)},
			})
		case RoleAssistant:
			parts := make([]genai.Part, 0, len(m.ToolCalls)+1)
			if m.Content != "" {
				parts = append(parts, genai.Text(m.Content))
			}
			for _, tc := range m.ToolCalls {
				var args map[string]any
				json.Unmarshal(tc.Input, &args)
				parts = append(parts, genai.FunctionCall{Name: tc.Name, Args: args})
			}
			if len(parts) > 0 {
				history = append(history, &genai.Content{Role: "model", Parts: parts})
			}
		case RoleTool:
			var resp map[string]any
			resp = map[string]any{"result": m.Content}
			history = append(history, &genai.Content{
				Role:  "function",
				Parts: []genai.Part{genai.FunctionResponse{Name: m.ToolCallID, Response: resp}},
			})
		}
	}

	// The final user message must be sent via SendMessageStream, not in history.
	// Remove it from history to avoid duplication.
	if len(history) > 0 {
		last := history[len(history)-1]
		if last.Role == "user" {
			if len(last.Parts) > 0 {
				if t, ok := last.Parts[0].(genai.Text); ok {
					lastUserText = string(t)
					history = history[:len(history)-1]
				}
			}
		}
	}

	return history, lastUserText
}

func convertToolsGemini(tools []ToolSchema) []*genai.Tool {
	if len(tools) == 0 {
		return nil
	}
	decls := make([]*genai.FunctionDeclaration, 0, len(tools))
	for _, t := range tools {
		var schema map[string]any
		json.Unmarshal(t.InputSchema, &schema)
		decls = append(decls, &genai.FunctionDeclaration{
			Name:        t.Name,
			Description: t.Description,
			Parameters:  schemaToGemini(schema),
		})
	}
	return []*genai.Tool{{FunctionDeclarations: decls}}
}

func schemaToGemini(schema map[string]any) *genai.Schema {
	if schema == nil {
		return nil
	}
	s := &genai.Schema{Type: genai.TypeObject}
	if props, ok := schema["properties"].(map[string]any); ok {
		s.Properties = make(map[string]*genai.Schema, len(props))
		for name, v := range props {
			if prop, ok := v.(map[string]any); ok {
				ps := &genai.Schema{}
				switch prop["type"] {
				case "string":
					ps.Type = genai.TypeString
				case "integer":
					ps.Type = genai.TypeInteger
				case "number":
					ps.Type = genai.TypeNumber
				case "boolean":
					ps.Type = genai.TypeBoolean
				case "array":
					ps.Type = genai.TypeArray
					ps.Items = &genai.Schema{Type: genai.TypeString}
				default:
					ps.Type = genai.TypeString
				}
				if desc, ok := prop["description"].(string); ok {
					ps.Description = desc
				}
				s.Properties[name] = ps
			}
		}
	}
	return s
}
