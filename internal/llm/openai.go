package llm

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/openai/openai-go"
	"github.com/openai/openai-go/option"
)

// OpenAIClient sends requests to the OpenAI Chat Completions API.
// Default model is gpt-4o; override via Config.Model.
type OpenAIClient struct {
	client openai.Client
	model  string
}

// OpenAIConfig holds configuration for the OpenAI client.
type OpenAIConfig struct {
	// APIKey is the OpenAI API key. If empty, OPENAI_API_KEY env var is used.
	APIKey string
	// Model is the model ID (e.g. "gpt-4o"). Defaults to gpt-4o.
	Model string
	// BaseURL allows pointing at a compatible API (e.g. local LM Studio).
	BaseURL string
}

// NewOpenAIClient creates a new OpenAI LLM client.
func NewOpenAIClient(cfg OpenAIConfig) *OpenAIClient {
	opts := []option.RequestOption{}
	if cfg.APIKey != "" {
		opts = append(opts, option.WithAPIKey(cfg.APIKey))
	}
	if cfg.BaseURL != "" {
		opts = append(opts, option.WithBaseURL(cfg.BaseURL))
	}

	httpClient := &http.Client{
		Transport: &http.Transport{
			ForceAttemptHTTP2: true,
			MaxIdleConns:      20,
			IdleConnTimeout:   90 * time.Second,
		},
	}
	opts = append(opts, option.WithHTTPClient(httpClient))

	model := "gpt-4o"
	if cfg.Model != "" {
		model = cfg.Model
	}

	return &OpenAIClient{
		client: openai.NewClient(opts...),
		model:  model,
	}
}

// Complete sends messages to OpenAI and streams back Deltas.
func (c *OpenAIClient) Complete(ctx context.Context, messages []Message, tools []ToolSchema) (<-chan Delta, error) {
	return withRetry(ctx, func() (<-chan Delta, error) {
		return c.stream(ctx, messages, tools)
	})
}

func (c *OpenAIClient) stream(ctx context.Context, messages []Message, tools []ToolSchema) (<-chan Delta, error) {
	oaiMessages := convertMessagesOpenAI(messages)
	oaiTools := convertToolsOpenAI(tools)

	params := openai.ChatCompletionNewParams{
		Model:    openai.ChatModel(c.model),
		Messages: oaiMessages,
	}
	if len(oaiTools) > 0 {
		params.Tools = oaiTools
		// Force the model to always call a tool — equivalent to Anthropic's
		// tool_choice:any. Without this, gpt-4o sometimes responds with plain
		// text, burning a step uselessly.
		params.ToolChoice = openai.ChatCompletionToolChoiceOptionUnionParam{
			OfAuto: openai.String(string(openai.ChatCompletionToolChoiceOptionAutoRequired)),
		}
	}

	stream := c.client.Chat.Completions.NewStreaming(ctx, params)

	ch := make(chan Delta, 8)
	go func() {
		defer close(ch)
		defer stream.Close()

		// Accumulate tool call arguments per index.
		toolArgs := make(map[int]string)
		toolMeta := make(map[int]ToolCall)

		for stream.Next() {
			chunk := stream.Current()
			for _, choice := range chunk.Choices {
				delta := choice.Delta

				if delta.Content != "" {
					select {
					case ch <- Delta{TextChunk: delta.Content}:
					case <-ctx.Done():
						return
					}
				}

				for _, tc := range delta.ToolCalls {
					idx := int(tc.Index)
					if tc.ID != "" {
						toolMeta[idx] = ToolCall{ID: tc.ID, Name: tc.Function.Name}
					}
					toolArgs[idx] += tc.Function.Arguments
				}

				// When finish_reason is "tool_calls", emit accumulated tool calls.
				if choice.FinishReason == "tool_calls" {
					for idx, meta := range toolMeta {
						args := json.RawMessage(toolArgs[idx])
						if len(args) == 0 {
							args = json.RawMessage(`{}`)
						}
						tc := meta
						tc.Input = args
						select {
						case ch <- Delta{ToolCall: &tc}:
						case <-ctx.Done():
							return
						}
					}
					toolMeta = make(map[int]ToolCall)
					toolArgs = make(map[int]string)
				}
			}
		}

		// Emit any remaining tool calls (stream ended without tool_calls finish reason).
		for idx, meta := range toolMeta {
			args := json.RawMessage(toolArgs[idx])
			if len(args) == 0 {
				args = json.RawMessage(`{}`)
			}
			tc := meta
			tc.Input = args
			select {
			case ch <- Delta{ToolCall: &tc}:
			case <-ctx.Done():
				return
			}
		}

		// Surface any stream-level error (context too long, auth fail, etc.)
		// so the caller sees a real error instead of zero tool calls.
		if err := stream.Err(); err != nil {
			select {
			case ch <- Delta{Err: err}:
			case <-ctx.Done():
			}
		}
	}()

	return ch, nil
}

func convertMessagesOpenAI(messages []Message) []openai.ChatCompletionMessageParamUnion {
	out := make([]openai.ChatCompletionMessageParamUnion, 0, len(messages))
	for _, m := range messages {
		switch m.Role {
		case "system":
			out = append(out, openai.SystemMessage(m.Content))
		case RoleUser:
			out = append(out, openai.UserMessage(m.Content))
		case RoleAssistant:
			if len(m.ToolCalls) > 0 {
				tcs := make([]openai.ChatCompletionMessageToolCallParam, len(m.ToolCalls))
				for i, tc := range m.ToolCalls {
					tcs[i] = openai.ChatCompletionMessageToolCallParam{
						ID:   tc.ID,
						Type: "function",
						Function: openai.ChatCompletionMessageToolCallFunctionParam{
							Name:      tc.Name,
							Arguments: string(tc.Input),
						},
					}
				}
				msg := openai.AssistantMessage(m.Content)
				msg.OfAssistant.ToolCalls = tcs
				out = append(out, msg)
			} else {
				out = append(out, openai.AssistantMessage(m.Content))
			}
		case RoleTool:
			out = append(out, openai.ToolMessage(m.Content, m.ToolCallID))
		}
	}
	return out
}

func convertToolsOpenAI(tools []ToolSchema) []openai.ChatCompletionToolParam {
	out := make([]openai.ChatCompletionToolParam, 0, len(tools))
	for _, t := range tools {
		var params map[string]any
		json.Unmarshal(t.InputSchema, &params)

		out = append(out, openai.ChatCompletionToolParam{
			Type: "function",
			Function: openai.FunctionDefinitionParam{
				Name:        t.Name,
				Description: openai.String(t.Description),
				Parameters:  openai.FunctionParameters(params),
			},
		})
	}
	return out
}

