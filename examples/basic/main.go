// Command basic demonstrates a single gouse agent completing a simple task:
// navigate to a URL, extract information, and report the result.
// It prints every step and tool call to stdout so you can watch it work.
//
// Usage:
//
//	ANTHROPIC_API_KEY=sk-ant-... go run ./examples/basic/
//	OPENAI_API_KEY=sk-proj-...   go run ./examples/basic/
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"strings"
	"time"

	"github.com/maneeshsagar/gouse/agent"
	"github.com/maneeshsagar/gouse/internal/browser"
	"github.com/maneeshsagar/gouse/internal/llm"
)

func main() {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	// ── Browser ──────────────────────────────────────────────────────────────
	session, err := browser.Launch(ctx, browser.Config{
		WarmTabs: 1,
		// Uncomment the line below to watch Chrome on screen:
		// Headless: browser.HeadlessOff(),
	})
	if err != nil {
		log.Fatalf("launch browser: %v", err)
	}
	defer session.Close()

	// ── LLM provider ─────────────────────────────────────────────────────────
	var llmClient llm.LLM
	var provider string
	switch {
	case os.Getenv("OPENAI_API_KEY") != "":
		llmClient = llm.NewOpenAIClient(llm.OpenAIConfig{})
		provider = "OpenAI gpt-4o"
	default:
		llmClient = llm.NewAnthropicClient(llm.AnthropicConfig{})
		provider = "Anthropic claude-sonnet-4-5"
	}

	task := "Go to https://news.ycombinator.com and return the titles of the top 3 stories."

	fmt.Println(strings.Repeat("─", 60))
	fmt.Printf("  Provider : %s\n", provider)
	fmt.Printf("  Task     : %s\n", task)
	fmt.Println(strings.Repeat("─", 60))

	// ── Run with live console output ──────────────────────────────────────────
	start := time.Now()
	result, err := agent.Run(ctx, agent.Config{
		Task:     task,
		LLM:      llmClient,
		Session:  session,
		MaxSteps: 10,

		// OnStep fires at the beginning of each step.
		OnStep: func(e agent.StepEvent) {
			fmt.Printf("\n[step %d]  %d elements visible\n", e.Step, e.ElementCount)
		},

		// OnToolCall fires after each action the agent takes.
		OnToolCall: func(e agent.ToolCallEvent) {
			// Pretty-print the input params.
			compact, _ := json.Marshal(e.Input)
			inputStr := string(compact)
			if len(inputStr) > 80 {
				inputStr = inputStr[:77] + "..."
			}
			status := "✓"
			detail := e.Result
			if e.Err != nil {
				status = "✗"
				detail = e.Err.Error()
			}
			if len(detail) > 100 {
				detail = detail[:97] + "..."
			}
			fmt.Printf("  %s %-18s %s\n     → %s\n", status, e.Name, inputStr, detail)
		},
	})

	elapsed := time.Since(start)

	fmt.Println()
	fmt.Println(strings.Repeat("─", 60))
	if err != nil {
		fmt.Printf("  ERROR: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("  Steps   : %d\n", result.Steps)
	fmt.Printf("  Time    : %v\n", elapsed.Round(time.Millisecond))
	fmt.Println(strings.Repeat("─", 60))
	fmt.Println()
	fmt.Println(result.FinalContent)
}
