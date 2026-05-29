# gouse

An AI browser automation agent library in Go — functionally equivalent to [browser-use](https://github.com/browser-use/browser-use) (Python), built for Go's concurrency model.

gouse drives a real Chromium browser over the Chrome DevTools Protocol (CDP), extracts interactive elements, feeds page state to an LLM, and executes the chosen actions in a loop until the task completes.

## Performance claims (honest)

gouse's real advantages over Python browser automation tools are:

1. **Parallel-agent throughput.** Running 100 concurrent agents is 100 goroutines sharing a tab pool — cheap. Python tools typically need 100 OS threads or asyncio coroutines plus separate Chrome processes, each consuming hundreds of MB of RAM.

2. **Step efficiency.** The compact numbered element format fed to the LLM (`[12] <button> "Sign in"`) uses fewer tokens than screenshot-heavy approaches, reducing the number of LLM round-trips to complete a task. Fewer steps = lower latency and lower API cost.

gouse does **not** claim per-action microsecond wins over Python. CDP round-trips are 1–10ms; LLM round-trips are 200ms–2s. Optimising the Go path would have no measurable effect on real task completion time. See [bench/README.md](bench/README.md) for honest benchmarks.

## Installation

```bash
go get github.com/maneeshsagar/gouse
```

Requires Chrome or Chromium installed on the system.

## Quick start

```go
package main

import (
    "context"
    "fmt"
    "log"
    "time"

    "github.com/maneeshsagar/gouse/agent"
    "github.com/maneeshsagar/gouse/internal/browser"
    "github.com/maneeshsagar/gouse/internal/llm"
)

func main() {
    ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
    defer cancel()

    session, err := browser.Launch(ctx, browser.Config{WarmTabs: 2})
    if err != nil {
        log.Fatal(err)
    }
    defer session.Close()

    result, err := agent.Run(ctx, agent.Config{
        Task:    "Go to https://example.com and return the page title.",
        LLM:     llm.NewAnthropicClient(llm.AnthropicConfig{}),
        Session: session,
        MaxSteps: 10,
    })
    if err != nil {
        log.Fatal(err)
    }
    fmt.Println(result.FinalContent)
}
```

Set `ANTHROPIC_API_KEY` (or `OPENAI_API_KEY` / `GOOGLE_API_KEY`) before running.

## Supported LLM providers

| Provider | Constructor | Default model |
|---|---|---|
| Anthropic | `llm.NewAnthropicClient(cfg)` | `claude-sonnet-4-5` |
| OpenAI | `llm.NewOpenAIClient(cfg)` | `gpt-4o` |
| Google Gemini | `llm.NewGeminiClient(ctx, cfg)` | `gemini-2.0-flash` |

All providers stream tool calls so action execution begins before the full response arrives.

## Running agents in parallel

```go
var wg sync.WaitGroup
for i := range 10 {
    wg.Add(1)
    go func() {
        defer wg.Done()
        // Each goroutine acquires a tab from the shared pool.
        result, err := agent.Run(ctx, agent.Config{
            Task:    "...",
            LLM:     llmClient,
            Session: session, // shared session, tab pool handles concurrency
        })
        // handle result
    }()
}
wg.Wait()
```

## Custom tools

```go
import "github.com/maneeshsagar/gouse/tools"

type SearchParams struct {
    Query string `json:"query" desc:"search query"`
}

tools.Register(registry, "web_search", "Search the web",
    func(ctx context.Context, p SearchParams, s *browser.BrowserSession, tab *browser.Tab) (actions.ActionResult, error) {
        // call your search API
        return actions.ActionResult{Content: results}, nil
    },
    tools.WithAllowedDomains("example.com"), // optional domain restriction
)
```

## Built-in actions

`navigate`, `click`, `input_text`, `scroll`, `extract_content`, `screenshot`, `switch_tab`, `close_tab`, `evaluate_js`, `select_dropdown`, `send_keys`, `find_text`, `go_back`, `write_file`, `read_file`, `done`

## Architecture

```
agent/          — Run loop, Memory ring buffer, prompt builder
internal/
  cdp/          — WebSocket CDP client (single-writer goroutine, typed errors)
  browser/      — Chrome launch, BrowserSession, TabPool, WaitReady
  dom/          — JS element extraction (1 CDP round-trip), snapshot cache, serializer
  actions/      — Typed registry (O(1) dispatch), JSON schema generation
  llm/          — Streaming LLM interface + Anthropic / OpenAI / Gemini
tools/          — Generic Register[P any] API for custom tools
bench/          — Benchmark suite (see bench/README.md)
examples/       — basic, parallel, multitab
```

## Configuration

### `browser.Config`

| Field | Default | Description |
|---|---|---|
| `ChromePath` | auto-detected | Path to Chrome/Chromium binary |
| `WarmTabs` | 2 | Number of pre-warmed tabs in the pool |
| `ExtraFlags` | nil | Additional Chrome launch flags |

### `agent.Config`

| Field | Default | Description |
|---|---|---|
| `Task` | required | Natural-language goal |
| `LLM` | required | LLM client |
| `Session` | required | Browser session |
| `Tools` | built-ins | Custom action registry |
| `MaxSteps` | 20 | Hard limit on LLM iterations |
| `MemorySize` | 10 | Rolling step history window |
| `ScreenshotMode` | Off | `ScreenshotOff / Auto / Always` |
| `StartURL` | — | Navigate here before the first step |

## Testing

```bash
# Unit tests (no Chrome required)
go test -race ./...

# Integration tests (Chrome required)
go test -tags integration -race ./...

# Benchmarks
go test -bench=. -benchmem ./bench/
```

## License

MIT
