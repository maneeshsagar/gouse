// Command parallel demonstrates running 10 gouse agents concurrently using
// goroutines. This is the key concurrency advantage over Python-based tools.
//
// Usage:
//
//	ANTHROPIC_API_KEY=sk-... go run ./examples/parallel/
package main

import (
	"context"
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/maneeshsagar/gouse/agent"
	"github.com/maneeshsagar/gouse/internal/browser"
	"github.com/maneeshsagar/gouse/internal/llm"
)

func main() {
	const numAgents = 10

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	// Each agent gets its own browser session.
	// In production, a shared session with a large tab pool is more efficient.
	tasks := []string{
		"Navigate to about:blank and return the page title.",
		"Navigate to about:blank and return the document ready state.",
		"Navigate to about:blank and count the number of elements in the body.",
	}

	llmClient := llm.NewAnthropicClient(llm.AnthropicConfig{})

	type result struct {
		idx     int
		content string
		err     error
	}
	results := make(chan result, numAgents)

	var wg sync.WaitGroup
	start := time.Now()

	for i := range numAgents {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()

			session, err := browser.Launch(ctx, browser.Config{WarmTabs: 1})
			if err != nil {
				results <- result{idx: idx, err: fmt.Errorf("launch: %w", err)}
				return
			}
			defer session.Close()

			task := tasks[idx%len(tasks)]
			r, err := agent.Run(ctx, agent.Config{
				Task:     task,
				LLM:      llmClient,
				Session:  session,
				MaxSteps: 5,
			})
			if err != nil {
				results <- result{idx: idx, err: err}
				return
			}
			results <- result{idx: idx, content: r.FinalContent}
		}(i)
	}

	// Close results channel when all goroutines finish.
	go func() {
		wg.Wait()
		close(results)
	}()

	var errors int
	for r := range results {
		if r.err != nil {
			fmt.Printf("agent %d: ERROR: %v\n", r.idx, r.err)
			errors++
		} else {
			fmt.Printf("agent %d: %s\n", r.idx, r.content)
		}
	}

	elapsed := time.Since(start)
	fmt.Printf("\n%d agents completed in %v (%.1f agents/sec)\n",
		numAgents, elapsed.Round(time.Millisecond),
		float64(numAgents)/elapsed.Seconds())

	if errors > 0 {
		log.Fatalf("%d agents failed", errors)
	}
}
