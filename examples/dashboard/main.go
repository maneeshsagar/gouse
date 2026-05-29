// Command dashboard runs a gouse agent with the live web dashboard.
//
// Open http://localhost:7788 in your browser, then run this program.
// You will see live screenshots, tool calls, and results stream in real time.
//
// Usage:
//
//	ANTHROPIC_API_KEY=sk-ant-... go run ./examples/dashboard/
//	OPENAI_API_KEY=sk-proj-...   go run ./examples/dashboard/
package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"time"

	"github.com/maneeshsagar/gouse/agent"
	"github.com/maneeshsagar/gouse/internal/browser"
	"github.com/maneeshsagar/gouse/internal/llm"
	"github.com/maneeshsagar/gouse/ui"
)

func main() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	// 1. Start the live dashboard — open http://localhost:7788 in your browser.
	dash := ui.NewDashboard(ui.Config{Port: 7788})
	go func() {
		if err := dash.Serve(ctx); err != nil {
			log.Println("dashboard:", err)
		}
	}()

	// Give the server a moment to bind.
	time.Sleep(200 * time.Millisecond)
	fmt.Println("─────────────────────────────────────────────")
	fmt.Println("  Dashboard → http://localhost:7788")
	fmt.Println("  Open it in your browser, then watch live.")
	fmt.Println("─────────────────────────────────────────────")

	// 2. Launch Chrome.
	// Set Headless: browser.HeadlessOff() to also see the Chrome window.
	session, err := browser.Launch(ctx, browser.Config{
		WarmTabs: 2,
		// Headless: browser.HeadlessOff(), // ← uncomment to see Chrome window
	})
	if err != nil {
		log.Fatal("launch browser:", err)
	}
	defer session.Close()

	// 3. Pick LLM provider.
	var llmClient llm.LLM
	switch {
	case os.Getenv("OPENAI_API_KEY") != "":
		llmClient = llm.NewOpenAIClient(llm.OpenAIConfig{})
		fmt.Println("Provider: OpenAI gpt-4o")
	default:
		llmClient = llm.NewAnthropicClient(llm.AnthropicConfig{})
		fmt.Println("Provider: Anthropic claude-sonnet-4-5")
	}

	// 4. Run the agent with live dashboard hooks.
	result, err := agent.Run(ctx, agent.Config{
		Task: "Go to https://news.ycombinator.com and return the titles " +
			"of the top 5 stories with their point counts.",
		LLM:            llmClient,
		Session:        session,
		MaxSteps:       15,
		ScreenshotMode: agent.ScreenshotAlways,

		// Wire up the dashboard.
		OnStep:     dash.OnStep,
		OnToolCall: dash.OnToolCall,
		OnDone:     dash.OnDone,
	})
	if err != nil {
		log.Fatal("agent error:", err)
	}

	fmt.Println("\n── Result ──────────────────────────────────")
	fmt.Println(result.FinalContent)
	fmt.Printf("Completed in %d steps.\n", result.Steps)

	// Keep server alive briefly so you can read the final state.
	fmt.Println("\nDashboard still live — press Ctrl+C to exit.")
	<-ctx.Done()
}
