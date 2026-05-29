// Command realworld runs gouse against real public websites and reports
// pass/fail, steps taken, and the agent's final answer for each task.
//
// Usage:
//
//	ANTHROPIC_API_KEY=sk-... go run ./examples/realworld/
package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"strings"
	"time"

	"github.com/maneeshsagar/gouse/agent"
	"github.com/maneeshsagar/gouse/internal/browser"
	"github.com/maneeshsagar/gouse/internal/llm"
)

type Task struct {
	Name string
	Desc string // what capability this tests
	Task string // instruction given to the agent
}

var tasks = []Task{
	{
		Name: "Wikipedia lookup",
		Desc: "navigate + extract structured content",
		Task: "Go to https://en.wikipedia.org/wiki/Go_(programming_language) and return: (1) the year Go was first released, (2) the names of its designers.",
	},
	{
		Name: "DuckDuckGo search",
		Desc: "type into search box + read results",
		Task: "Go to https://duckduckgo.com, search for 'golang concurrency', and return the title of the first organic result.",
	},
	{
		Name: "GitHub repo stats",
		Desc: "navigate + extract numbers from a busy page",
		Task: "Go to https://github.com/golang/go and return the number of stars and the latest release version shown on the page.",
	},
	{
		Name: "Hacker News front page",
		Desc: "extract ranked list",
		Task: "Go to https://news.ycombinator.com and return the titles of the top 3 stories.",
	},
	{
		Name: "MDN Web Docs lookup",
		Desc: "navigate deep + extract technical content",
		Task: "Go to https://developer.mozilla.org/en-US/docs/Web/JavaScript/Reference/Global_Objects/Promise and return a one-sentence description of what Promise is.",
	},
	{
		Name: "Reddit front page",
		Desc: "extract from a JS-heavy page",
		Task: "Go to https://www.reddit.com/r/golang/ and return the title of the top post.",
	},
	{
		Name: "PyPI package info",
		Desc: "navigate + extract version info",
		Task: "Go to https://pypi.org/project/requests/ and return the latest stable version number and a one-line description.",
	},
	{
		Name: "Stack Overflow question",
		Desc: "multi-level navigation — search then read",
		Task: "Go to https://stackoverflow.com/questions/tagged/go and return the title of the most recently asked question.",
	},
}

type Result struct {
	Task    Task
	Passed  bool
	Steps   int
	Answer  string
	Elapsed time.Duration
	Err     error
}

func runTask(ctx context.Context, session *browser.BrowserSession, llmClient llm.LLM, t Task) Result {
	// Each task gets its own 7-minute timeout so one slow task can't starve the rest.
	taskCtx, cancel := context.WithTimeout(ctx, 7*time.Minute)
	defer cancel()

	start := time.Now()
	r, err := agent.Run(taskCtx, agent.Config{
		Task:     t.Task,
		LLM:      llmClient,
		Session:  session,
		MaxSteps: 15,
	})
	elapsed := time.Since(start)

	if err != nil {
		return Result{Task: t, Passed: false, Elapsed: elapsed, Err: err}
	}

	// Heuristic pass: agent returned something non-trivial and called done
	passed := r.Done && len(strings.TrimSpace(r.FinalContent)) > 20
	return Result{
		Task:    t,
		Passed:  passed,
		Steps:   r.Steps,
		Answer:  r.FinalContent,
		Elapsed: elapsed,
	}
}

func main() {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()

	// One shared session, tab pool handles concurrency.
	session, err := browser.Launch(ctx, browser.Config{WarmTabs: 3})
	if err != nil {
		log.Fatalf("launch browser: %v", err)
	}
	defer session.Close()

	var llmClient llm.LLM
	var providerName string
	switch {
	case os.Getenv("OPENAI_API_KEY") != "":
		llmClient = llm.NewOpenAIClient(llm.OpenAIConfig{})
		providerName = "OpenAI gpt-4o"
	default:
		llmClient = llm.NewAnthropicClient(llm.AnthropicConfig{})
		providerName = "Anthropic claude-sonnet-4-5"
	}
	fmt.Printf("Provider: %s\n", providerName)

	fmt.Printf("Running %d real-world tasks (sequential, shared session)\n", len(tasks))
	fmt.Println(strings.Repeat("─", 70))

	results := make([]Result, len(tasks))

	// Run sequentially: one task at a time on the shared session.
	// This avoids tab contention and LLM rate-limit spikes that occur
	// when 8 agents all call the API simultaneously.
	for i, t := range tasks {
		fmt.Printf("\n  ▶ [%d/%d] %-30s  (%s)\n", i+1, len(tasks), t.Name, t.Desc)
		res := runTask(ctx, session, llmClient, t)
		results[i] = res

		status := "✓ PASS"
		if !res.Passed {
			status = "✗ FAIL"
		}
		if res.Err != nil {
			status = "✗ ERR "
		}
		fmt.Printf("  %s  %d steps  %v\n", status, res.Steps, res.Elapsed.Round(time.Millisecond))
		if res.Err == nil && res.Answer != "" {
			// Print truncated answer inline for quick feedback
			answer := strings.ReplaceAll(strings.TrimSpace(res.Answer), "\n", " ")
			if len(answer) > 120 {
				answer = answer[:117] + "..."
			}
			fmt.Printf("       → %s\n", answer)
		}
	}

	// Summary
	fmt.Println()
	fmt.Println(strings.Repeat("─", 70))
	passed, total := 0, len(results)
	totalSteps := 0
	var totalTime time.Duration
	for _, r := range results {
		if r.Passed {
			passed++
		}
		totalSteps += r.Steps
		totalTime += r.Elapsed
	}
	fmt.Printf("Result: %d/%d passed (%.0f%%)\n", passed, total, float64(passed)/float64(total)*100)
	fmt.Printf("Avg steps per task: %.1f\n", float64(totalSteps)/float64(total))
	fmt.Printf("Avg time per task:  %v\n", (totalTime / time.Duration(total)).Round(time.Millisecond))
	fmt.Println()

	// Print answers
	fmt.Println("─── Answers ───────────────────────────────────────────────────────────")
	for _, r := range results {
		status := "✓"
		if !r.Passed {
			status = "✗"
		}
		fmt.Printf("\n%s %s (%d steps, %v)\n", status, r.Task.Name, r.Steps, r.Elapsed.Round(time.Millisecond))
		if r.Err != nil {
			fmt.Printf("  ERROR: %v\n", r.Err)
		} else {
			// indent answer
			for _, line := range strings.Split(strings.TrimSpace(r.Answer), "\n") {
				fmt.Printf("  %s\n", line)
			}
		}
	}
}
