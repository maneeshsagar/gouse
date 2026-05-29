package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/maneeshsagar/gouse/internal/actions"
	"github.com/maneeshsagar/gouse/internal/browser"
	"github.com/maneeshsagar/gouse/internal/dom"
	"github.com/maneeshsagar/gouse/internal/llm"
)

// StepEvent is fired at the start of every agent step.
type StepEvent struct {
	// Step is the 1-indexed step number.
	Step int
	// Task is the agent's goal text.
	Task string
	// Screenshot is a WebP image of the current page (nil if not captured).
	Screenshot []byte
	// ElementCount is the number of interactive DOM elements visible.
	ElementCount int
}

// ToolCallEvent is fired after each tool call completes.
type ToolCallEvent struct {
	// Step is the 1-indexed step number.
	Step int
	// Name is the tool name (e.g. "click", "navigate").
	Name string
	// Input is the raw JSON input to the tool.
	Input json.RawMessage
	// Result is the text result from the tool.
	Result string
	// Err is non-nil if the tool returned an error.
	Err error
	// Done is true if this call completed the task.
	Done bool
}

// DoneEvent is fired when the agent completes (success or failure).
type DoneEvent struct {
	// Result is the final content returned by the done action.
	Result string
	// Steps is the total number of steps taken.
	Steps int
	// Err is non-nil if the agent ended with an error.
	Err error
}

// Config holds the configuration for a single agent run.
type Config struct {
	// Task is the natural-language goal for the agent.
	Task string
	// LLM is the language model client to use.
	LLM llm.LLM
	// Session is the browser session to drive.
	Session *browser.BrowserSession
	// Tools is the action registry. If nil, a default registry with all
	// built-in actions is created.
	Tools *actions.Registry
	// MaxSteps is the maximum number of LLM steps before the agent stops.
	// Default: 20.
	MaxSteps int
	// MemorySize is the rolling memory window depth. Default: 10.
	MemorySize int
	// ScreenshotMode controls screenshot attachment. Default: ScreenshotOff.
	ScreenshotMode ScreenshotMode
	// StartURL is navigated to before the first step. Optional.
	StartURL string

	// OnStep is called at the beginning of each step with a screenshot and
	// DOM element count. Use this to feed a live dashboard. Safe to leave nil.
	OnStep func(StepEvent)
	// OnToolCall is called after every tool call with name, input and result.
	// Safe to leave nil.
	OnToolCall func(ToolCallEvent)
	// OnDone is called once when the agent finishes (success or error).
	// Safe to leave nil.
	OnDone func(DoneEvent)
}

// Result is returned by Run on completion.
type Result struct {
	// FinalContent is the content returned by the "done" action.
	FinalContent string
	// Steps is the number of LLM steps taken.
	Steps int
	// Done is true when the agent called the "done" action explicitly.
	Done bool
}

// maxLLMRetries is the number of times to retry a single LLM call on 429.
const maxLLMRetries = 4

// Run executes the agent loop: perceive → decide → act, until done or MaxSteps.
// The loop is fully context-aware; cancel ctx to abort at any step boundary.
func Run(ctx context.Context, cfg Config) (Result, error) {
	if cfg.MaxSteps <= 0 {
		cfg.MaxSteps = 20
	}
	if cfg.MemorySize <= 0 {
		cfg.MemorySize = 10
	}

	tools := cfg.Tools
	if tools == nil {
		tools = actions.NewRegistry()
		actions.RegisterBuiltins(tools)
	}

	// Convert action schemas to LLM tool schemas.
	actionSchemas := tools.Schemas()
	llmTools := make([]llm.ToolSchema, len(actionSchemas))
	for i, s := range actionSchemas {
		llmTools[i] = llm.ToolSchema{
			Name:        s.Name,
			Description: s.Description,
			InputSchema: s.InputSchema,
		}
	}

	tab, err := cfg.Session.AcquireTab(ctx)
	if err != nil {
		return Result{}, fmt.Errorf("agent: acquire tab: %w", err)
	}
	defer tab.Release(ctx)

	if cfg.StartURL != "" {
		if err := tab.Navigate(ctx, cfg.StartURL); err != nil {
			return Result{}, fmt.Errorf("agent: navigate to start URL: %w", err)
		}
	}

	mem := NewMemory(cfg.MemorySize)
	snapshotter := &dom.Snapshotter{}
	result := Result{}

	// conversationHistory maintains the last few tool-call / tool-result pairs
	// as proper messages so the LLM has structured context for recent actions.
	// Older history is compressed into the memory ring buffer.
	const maxConvHistory = 6 // keep last 3 tool call + 3 tool result messages
	var conversationHistory []llm.Message

	for step := range cfg.MaxSteps {
		stepNum := step + 1 // 1-indexed for all logs and memory
		result.Steps = stepNum

		// 1. Wait for page to be interactive.
		if err := browser.WaitReady(ctx, tab); err != nil {
			return result, fmt.Errorf("agent: step %d WaitReady: %w", stepNum, err)
		}

		// 2. Snapshot interactive elements (cached by DOM hash).
		elements, err := snapshotter.Snapshot(ctx, tab)
		if err != nil {
			return result, fmt.Errorf("agent: step %d DOM snapshot: %w", stepNum, err)
		}

		// 3. Optionally capture screenshot.
		// Always capture when OnStep is set so the dashboard gets a live image.
		var screenshot []byte
		if cfg.ScreenshotMode == ScreenshotAlways ||
			(cfg.ScreenshotMode == ScreenshotAuto && step == 0) ||
			cfg.OnStep != nil {
			screenshot, _ = tab.Screenshot(ctx, 75) // non-fatal if it fails
		}

		// Fire OnStep hook.
		if cfg.OnStep != nil {
			cfg.OnStep(StepEvent{
				Step:         stepNum,
				Task:         cfg.Task,
				Screenshot:   screenshot,
				ElementCount: len(elements),
			})
		}

		// 4. Build prompt including recent structured conversation history.
		messages := BuildPrompt(cfg.Task, mem, elements, screenshot, llmTools, conversationHistory)

		// 5. Stream LLM completion with inline retry for rate-limit errors.
		// withRetry in the provider handles pre-stream connection errors;
		// this loop handles 429s that arrive mid-stream via Delta.Err.
		var toolCalls []llm.ToolCall
		var textAcc string
		var lastRateLimitErr error
		for attempt := range maxLLMRetries {
			if attempt > 0 {
				slog.Info("agent: retrying LLM after rate limit", "step", stepNum, "attempt", attempt)
			}
			deltaCh, err := cfg.LLM.Complete(ctx, messages, llmTools)
			if err != nil {
				return result, fmt.Errorf("agent: step %d LLM.Complete: %w", stepNum, err)
			}
			var streamErr error
			toolCalls = toolCalls[:0]
			textAcc = ""
			for d := range deltaCh {
				if d.Err != nil {
					streamErr = d.Err
				} else if d.ToolCall != nil {
					toolCalls = append(toolCalls, *d.ToolCall)
				} else {
					textAcc += d.TextChunk
				}
			}
			if streamErr == nil {
				lastRateLimitErr = nil
				break
			}
			if !isRateLimitErr(streamErr) {
				return result, fmt.Errorf("agent: step %d stream error: %w", stepNum, streamErr)
			}
			// Rate-limited: sleep and retry without consuming a step.
			lastRateLimitErr = streamErr
			wait := rateLimitWait(streamErr)
			slog.Warn("agent: rate limited, backing off", "step", stepNum, "wait", wait)
			select {
			case <-time.After(wait):
			case <-ctx.Done():
				return result, ctx.Err()
			}
		}
		// All retries exhausted with a rate-limit error.
		if lastRateLimitErr != nil {
			return result, fmt.Errorf("agent: step %d rate limit retries exhausted: %w", stepNum, lastRateLimitErr)
		}

		if len(toolCalls) == 0 {
			// No tool call: model returned text only.
			// If the text is substantial it's likely the final answer — treat it as done.
			// (Anthropic enforces tool_choice:any so this path is mainly for OpenAI/Gemini.)
			trimmed := strings.TrimSpace(textAcc)
			// Some models echo the done tool call as plain-text JSON; unwrap it.
			trimmed = extractDoneResult(trimmed)
			if len(trimmed) > 40 {
				slog.Info("agent: text-only response treated as done", "step", stepNum)
				result.FinalContent = trimmed
				result.Done = true
				return result, nil
			}
			slog.Info("agent: no tool call in step", "step", stepNum, "text", truncate(textAcc, 200))
			mem.Add(fmt.Sprintf("step %d: model produced text (no action): %s", stepNum, truncate(textAcc, 100)))
			continue
		}

		// 6. Execute actions.
		// Multiple independent tool calls run concurrently via errgroup.
		type actionResult struct {
			call   llm.ToolCall
			result actions.ActionResult
		}

		actionResults := make([]actionResult, len(toolCalls))
		if len(toolCalls) == 1 {
			// Fast path: no goroutine overhead for a single action.
			tc := toolCalls[0]
			ar, err := tools.Dispatch(ctx, tc.Name, tc.Input, cfg.Session, tab)
			if err != nil {
				slog.Error("agent: action failed", "step", stepNum, "action", tc.Name, "err", err)
				ar.Error = err
			}
			snapshotter.Invalidate()
			actionResults[0] = actionResult{call: tc, result: ar}
		} else {
			eg, egCtx := errgroup.WithContext(ctx)
			for i, tc := range toolCalls {
				i, tc := i, tc
				eg.Go(func() error {
					ar, err := tools.Dispatch(egCtx, tc.Name, tc.Input, cfg.Session, tab)
					if err != nil {
						slog.Error("agent: action failed", "step", stepNum, "action", tc.Name, "err", err)
						ar.Error = err
					}
					actionResults[i] = actionResult{call: tc, result: ar}
					return nil // don't abort sibling actions on error
				})
			}
			if err := eg.Wait(); err != nil {
				return result, err
			}
			snapshotter.Invalidate()
		}

		// 6b. Fire OnToolCall hooks.
		if cfg.OnToolCall != nil {
			for _, ar := range actionResults {
				cfg.OnToolCall(ToolCallEvent{
					Step:   stepNum,
					Name:   ar.call.Name,
					Input:  ar.call.Input,
					Result: ar.result.Content,
					Err:    ar.result.Error,
					Done:   ar.result.Done,
				})
			}
		}

		// 7. Append tool calls and results to conversation history.
		// This gives the LLM structured context for the most recent interactions
		// rather than relying solely on compressed memory text.
		for _, ar := range actionResults {
			// Assistant message: the tool call it made.
			conversationHistory = append(conversationHistory, llm.Message{
				Role:      llm.RoleAssistant,
				ToolCalls: []llm.ToolCall{ar.call},
			})
			// Tool result message.
			content := ar.result.Content
			if ar.result.Error != nil {
				content = "error: " + ar.result.Error.Error()
			}
			conversationHistory = append(conversationHistory, llm.Message{
				Role:       llm.RoleTool,
				Content:    content,
				ToolCallID: ar.call.ID,
			})
		}
		// Trim conversation history to maxConvHistory entries.
		if len(conversationHistory) > maxConvHistory {
			conversationHistory = conversationHistory[len(conversationHistory)-maxConvHistory:]
		}

		// 8. Record results in compressed memory and check for completion.
		for _, ar := range actionResults {
			summary := fmt.Sprintf("step %d: %s → %s", stepNum, ar.call.Name, truncate(ar.result.Content, 400))
			if ar.result.Error != nil {
				summary += " (error: " + ar.result.Error.Error() + ")"
			}
			mem.Add(summary)

			if ar.result.Done {
				result.FinalContent = ar.result.Content
				result.Done = true
				if cfg.OnDone != nil {
					cfg.OnDone(DoneEvent{Result: result.FinalContent, Steps: result.Steps})
				}
				return result, nil
			}
		}

		// Check context after each step.
		if err := ctx.Err(); err != nil {
			return result, err
		}
	}

	maxErr := fmt.Errorf("agent: reached MaxSteps (%d) without completing task", cfg.MaxSteps)
	if cfg.OnDone != nil {
		cfg.OnDone(DoneEvent{Steps: result.Steps, Err: maxErr})
	}
	return result, maxErr
}

// truncate returns s capped at n characters.
func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

// ToolCallSummary is a helper for creating readable step summaries in tests.
func ToolCallSummary(tc llm.ToolCall) string {
	input, _ := json.Marshal(tc.Input)
	return tc.Name + "(" + string(input) + ")"
}

// extractDoneResult unwraps the result field when a model echoes the done tool
// call as a plain-text JSON blob instead of an actual tool use.
func extractDoneResult(s string) string {
	if !strings.Contains(s, `"result"`) {
		return s
	}
	var wrapper struct {
		Parameters struct {
			Result string `json:"result"`
		} `json:"parameters"`
	}
	if err := json.Unmarshal([]byte(s), &wrapper); err == nil && wrapper.Parameters.Result != "" {
		return wrapper.Parameters.Result
	}
	var flat struct {
		Result string `json:"result"`
	}
	if err := json.Unmarshal([]byte(s), &flat); err == nil && flat.Result != "" {
		return flat.Result
	}
	return s
}

// isRateLimitErr returns true when the error is an HTTP 429.
func isRateLimitErr(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	return strings.Contains(msg, "429") ||
		strings.Contains(msg, "Too Many Requests") ||
		strings.Contains(msg, "rate_limit")
}

// rateLimitWait extracts the suggested retry delay from a rate-limit error.
// Falls back to 5 seconds if no explicit delay is found.
func rateLimitWait(err error) time.Duration {
	if err == nil {
		return 5 * time.Second
	}
	msg := err.Error()
	idx := strings.Index(msg, "try again in ")
	if idx >= 0 {
		rest := msg[idx+len("try again in "):]
		var secs float64
		if _, e := fmt.Sscanf(rest, "%fs", &secs); e == nil && secs > 0 {
			return time.Duration(secs*1000)*time.Millisecond + 500*time.Millisecond
		}
	}
	return 5 * time.Second
}
