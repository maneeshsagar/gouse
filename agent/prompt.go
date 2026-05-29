package agent

import (
	"encoding/base64"
	"strings"

	"github.com/maneeshsagar/gouse/internal/dom"
	"github.com/maneeshsagar/gouse/internal/llm"
)

// ScreenshotMode controls whether a screenshot is included in the prompt.
type ScreenshotMode int

const (
	// ScreenshotOff never attaches screenshots.
	ScreenshotOff ScreenshotMode = iota
	// ScreenshotAuto attaches screenshots on the first step and after navigation.
	ScreenshotAuto
	// ScreenshotAlways attaches a screenshot on every step.
	ScreenshotAlways
)

const systemPrompt = `You are a browser automation agent. Complete the given task by calling tools.

Rules:
- You MUST call a tool every turn. Never respond with text only.
- To finish: call "done" with the answer. Only call "done" when you have the information requested.
- Navigate to the URL first, then read elements, then act.
- Use element indices (the [N] numbers) in click and input_text calls.
- For search boxes: use input_text to type, then send_keys with keys="Enter" to submit. Do NOT click a button.
- After typing+submitting a search, call extract_content to read the results — do not scroll blindly.
- If elements look stale (same as previous step), call extract_content to get the current page text.
- Be concise in "done" results: answer exactly what was asked.`

// BuildPrompt constructs the messages slice for the LLM.
//
// Message order:
//  1. System persona (single message)
//  2. Recent structured conversation history (tool calls + tool results)
//     These give the LLM proper tool-result context for recent interactions.
//  3. Current user turn: memory summary + DOM snapshot + optional screenshot
func BuildPrompt(
	task string,
	mem *Memory,
	elements []dom.Element,
	screenshot []byte,
	tools []llm.ToolSchema,
	conversationHistory []llm.Message,
) []llm.Message {
	msgs := make([]llm.Message, 0, 3+len(conversationHistory))

	// System message.
	msgs = append(msgs, llm.Message{Role: "system", Content: systemPrompt})

	// Structured history from recent steps (tool calls + tool results).
	// These are interleaved assistant/tool messages that give the LLM proper
	// structured context instead of relying purely on compressed memory text.
	msgs = append(msgs, conversationHistory...)

	// Current user turn: memory summary + DOM snapshot + optional screenshot.
	var body strings.Builder
	body.Grow(256 + len(elements)*80)

	body.WriteString("Task: ")
	body.WriteString(task)
	body.WriteString("\n\n")

	if summary := mem.Summarize(); summary != "" {
		body.WriteString(summary)
		body.WriteByte('\n')
	}

	body.WriteString("Interactive elements on current page:\n")
	body.WriteString(dom.ToPromptString(elements))

	userMsg := llm.Message{Role: llm.RoleUser, Content: body.String()}

	if len(screenshot) > 0 {
		encoded := base64.StdEncoding.EncodeToString(screenshot)
		userMsg.Content += "\n[screenshot attached as base64 webp: " + encoded[:min(len(encoded), 100)] + "...]"
	}

	msgs = append(msgs, userMsg)
	return msgs
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
