// Command multitab demonstrates an agent that opens and manages multiple tabs
// concurrently within a single browser session.
//
// Usage:
//
//	ANTHROPIC_API_KEY=sk-... go run ./examples/multitab/
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"time"

	"github.com/maneeshsagar/gouse/internal/actions"
	"github.com/maneeshsagar/gouse/internal/browser"
	"github.com/maneeshsagar/gouse/internal/llm"
	"github.com/maneeshsagar/gouse/tools"
)

func main() {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	session, err := browser.Launch(ctx, browser.Config{WarmTabs: 3})
	if err != nil {
		log.Fatalf("launch browser: %v", err)
	}
	defer session.Close()

	// Register a custom tool that opens a second tab.
	registry := actions.NewRegistry()
	actions.RegisterBuiltins(registry)

	type OpenTabParams struct {
		URL string `json:"url" desc:"URL to open in a new tab"`
	}
	tools.Register(registry, "open_new_tab", "Open a URL in a new browser tab",
		func(ctx context.Context, p OpenTabParams, s *browser.BrowserSession, _ *browser.Tab) (actions.ActionResult, error) {
			tab, err := s.NewTab(ctx)
			if err != nil {
				return actions.ActionResult{Error: err}, err
			}
			if err := tab.Navigate(ctx, p.URL); err != nil {
				return actions.ActionResult{Error: err}, err
			}
			if err := browser.WaitReady(ctx, tab); err != nil {
				return actions.ActionResult{Error: err}, err
			}
			// Evaluate page title from new tab.
			raw, err := tab.Evaluate(ctx, `document.title`)
			if err != nil {
				return actions.ActionResult{}, err
			}
			var title string
			json.Unmarshal(raw, &title)
			return actions.ActionResult{Content: fmt.Sprintf("opened tab: %s (title: %q)", p.URL, title)}, nil
		},
	)

	_ = llm.NewAnthropicClient(llm.AnthropicConfig{})

	fmt.Println("Multi-tab example: custom open_new_tab tool registered.")
	fmt.Println("Schemas available:")
	for _, s := range registry.Schemas() {
		fmt.Printf("  • %s: %s\n", s.Name, s.Description)
	}
	fmt.Println("\nThis example shows the custom tools API.")
	fmt.Println("To run a full agent, wire up the LLM and call agent.Run().")
}
