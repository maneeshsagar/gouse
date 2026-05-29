package llm

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/anthropics/anthropic-sdk-go"
	"github.com/anthropics/anthropic-sdk-go/option"
)

// AnthropicClient sends requests to the Anthropic Messages API.
// Default model is claude-sonnet-4-5; override via AnthropicConfig.Model.
type AnthropicClient struct {
	client anthropic.Client
	model  string
}

// AnthropicConfig holds configuration for the Anthropic client.
type AnthropicConfig struct {
	// APIKey is the Anthropic API key. Defaults to ANTHROPIC_API_KEY env var.
	APIKey string
	// Model is the model ID (e.g. "claude-sonnet-4-5"). Defaults to claude-sonnet-4-5.
	Model string
}

// NewAnthropicClient creates a new Anthropic LLM client.
func NewAnthropicClient(cfg AnthropicConfig) *AnthropicClient {
	opts := []option.RequestOption{
		option.WithHTTPClient(&http.Client{
			Transport: &http.Transport{
				ForceAttemptHTTP2: true,
				MaxIdleConns:      20,
				IdleConnTimeout:   90 * time.Second,
			},
		}),
	}
	if cfg.APIKey != "" {
		opts = append(opts, option.WithAPIKey(cfg.APIKey))
	}

	model := anthropic.ModelClaudeSonnet4_5
	if cfg.Model != "" {
		model = cfg.Model
	}

	return &AnthropicClient{
		client: anthropic.NewClient(opts...),
		model:  model,
	}
}

// Complete sends messages to Anthropic and streams back Deltas.
func (c *AnthropicClient) Complete(ctx context.Context, messages []Message, tools []ToolSchema) (<-chan Delta, error) {
	return withRetry(ctx, func() (<-chan Delta, error) {
		return c.stream(ctx, messages, tools)
	})
}

func (c *AnthropicClient) stream(ctx context.Context, messages []Message, tools []ToolSchema) (<-chan Delta, error) {
	anthropicMsgs, sysBlocks := convertMessagesAnthropic(messages)

	params := anthropic.MessageNewParams{
		Model:     c.model,
		MaxTokens: 4096,
		Messages:  anthropicMsgs,
	}
	if len(sysBlocks) > 0 {
		params.System = sysBlocks
	}
	if len(tools) > 0 {
		params.Tools = convertToolsAnthropic(tools)
		// Force the model to always call a tool. Without this, the model sometimes
		// responds with plain text instead of a tool call, burning a step uselessly.
		params.ToolChoice = anthropic.ToolChoiceUnionParam{
			OfAny: &anthropic.ToolChoiceAnyParam{},
		}
	}

	stream := c.client.Messages.NewStreaming(ctx, params)

	ch := make(chan Delta, 8)
	go func() {
		defer close(ch)
		defer stream.Close()

		// Track accumulating tool input JSON per content block index.
		toolInputs := make(map[int64]string)
		toolMeta := make(map[int64]ToolCall)

		for stream.Next() {
			event := stream.Current()

			switch e := event.AsAny().(type) {
			case anthropic.ContentBlockStartEvent:
				if tb, ok := e.ContentBlock.AsAny().(anthropic.ToolUseBlock); ok {
					toolMeta[e.Index] = ToolCall{ID: tb.ID, Name: tb.Name}
				}

			case anthropic.ContentBlockDeltaEvent:
				switch d := e.Delta.AsAny().(type) {
				case anthropic.TextDelta:
					if d.Text != "" {
						select {
						case ch <- Delta{TextChunk: d.Text}:
						case <-ctx.Done():
							return
						}
					}
				case anthropic.InputJSONDelta:
					toolInputs[e.Index] += d.PartialJSON
				}

			case anthropic.ContentBlockStopEvent:
				if meta, ok := toolMeta[e.Index]; ok {
					input := json.RawMessage(`{}`)
					if raw := toolInputs[e.Index]; raw != "" {
						input = json.RawMessage(raw)
					}
					tc := meta
					tc.Input = input
					select {
					case ch <- Delta{ToolCall: &tc}:
					case <-ctx.Done():
						return
					}
					delete(toolMeta, e.Index)
					delete(toolInputs, e.Index)
				}
			}
		}

		// If the stream ended with an error, send it as a special delta so the
		// caller can surface it rather than silently seeing zero tool calls.
		if err := stream.Err(); err != nil {
			select {
			case ch <- Delta{Err: err}:
			case <-ctx.Done():
			}
		}
	}()

	return ch, nil
}

func convertMessagesAnthropic(messages []Message) ([]anthropic.MessageParam, []anthropic.TextBlockParam) {
	var sysBlocks []anthropic.TextBlockParam
	var out []anthropic.MessageParam

	for _, m := range messages {
		switch m.Role {
		case "system":
			sysBlocks = append(sysBlocks, anthropic.TextBlockParam{Text: m.Content})
		case RoleUser:
			out = append(out, anthropic.NewUserMessage(anthropic.NewTextBlock(m.Content)))
		case RoleAssistant:
			if len(m.ToolCalls) > 0 {
				blocks := make([]anthropic.ContentBlockParamUnion, 0, len(m.ToolCalls)+1)
				if m.Content != "" {
					blocks = append(blocks, anthropic.NewTextBlock(m.Content))
				}
				for _, tc := range m.ToolCalls {
					var input any
					json.Unmarshal(tc.Input, &input)
					blocks = append(blocks, anthropic.NewToolUseBlock(tc.ID, input, tc.Name))
				}
				out = append(out, anthropic.NewAssistantMessage(blocks...))
			} else {
				out = append(out, anthropic.NewAssistantMessage(anthropic.NewTextBlock(m.Content)))
			}
		case RoleTool:
			out = append(out, anthropic.NewUserMessage(
				anthropic.NewToolResultBlock(m.ToolCallID, m.Content, false),
			))
		}
	}
	return out, sysBlocks
}

func convertToolsAnthropic(tools []ToolSchema) []anthropic.ToolUnionParam {
	out := make([]anthropic.ToolUnionParam, 0, len(tools))
	for _, t := range tools {
		var schema map[string]any
		json.Unmarshal(t.InputSchema, &schema)

		props := schema["properties"]
		var required []string
		if req, ok := schema["required"].([]any); ok {
			for _, r := range req {
				if s, ok := r.(string); ok {
					required = append(required, s)
				}
			}
		}

		tool := anthropic.ToolParam{
			Name:        t.Name,
			Description: anthropic.String(t.Description),
			InputSchema: anthropic.ToolInputSchemaParam{
				Properties: props,
				Required:   required,
			},
		}
		out = append(out, anthropic.ToolUnionParam{OfTool: &tool})
	}
	return out
}

