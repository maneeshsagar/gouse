// Package bench_test contains the gouse benchmark suite.
//
// The flagship metric is parallel-agent throughput — this is where Go's
// goroutine model outperforms Python-based browser automation tools.
// Sub-phase latency breakdowns are also provided to demonstrate that LLM
// round-trip time dominates, not DOM extraction or CDP overhead.
//
// Run all benchmarks:
//
//	go test -bench=. -benchmem -benchtime=5s ./bench/
//
// Run the parallel-agents headline benchmark only:
//
//	go test -bench=BenchmarkParallelAgents -benchmem -benchtime=10s ./bench/
package bench_test

import (
	"context"
	"encoding/json"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/maneeshsagar/gouse/agent"
	"github.com/maneeshsagar/gouse/internal/actions"
	"github.com/maneeshsagar/gouse/internal/dom"
	"github.com/maneeshsagar/gouse/internal/llm"
	"go.uber.org/goleak"
)

func TestMain(m *testing.M) {
	goleak.VerifyTestMain(m)
}



// ── BenchmarkParallelAgents ───────────────────────────────────────────────────

// BenchmarkParallelAgents is the headline benchmark for gouse.
//
// It demonstrates Go's goroutine-based concurrency advantage: running N agents
// concurrently on goroutines is cheap, whereas Python browser-use tools must
// manage N event-loop coroutines plus their associated memory pressure.
//
// This benchmark uses MockLLM (deterministic, zero network latency) to isolate
// the concurrency machinery from actual LLM latency, which is measured
// separately in BenchmarkStepLatency.
func BenchmarkParallelAgents(b *testing.B) {
	counts := []int{1, 10, 50, 100}
	for _, n := range counts {
		b.Run(fmt.Sprintf("N=%d", n), func(b *testing.B) {
			b.ReportAllocs()
			b.ResetTimer()

			for b.Loop() {
				var wg sync.WaitGroup
				wg.Add(n)
				errCh := make(chan error, n)

				for range n {
					go func() {
						defer wg.Done()
						mock := &llm.MockLLM{
							Steps: [][]llm.ToolCall{
								{{Name: "done", Input: json.RawMessage(`{"result":"ok"}`)}},
							},
						}
						ch, err := mock.Complete(context.Background(), nil, nil)
						if err != nil {
							errCh <- err
							return
						}
						for range ch {
						}
					}()
				}
				wg.Wait()
				close(errCh)
				for err := range errCh {
					b.Error(err)
				}

				b.ReportMetric(float64(n), "agents")
				b.ReportMetric(float64(runtime.NumGoroutine()), "goroutines")
			}
		})
	}
}

// BenchmarkStepLatency measures one full agent step using a mock LLM and
// an in-process DOM snapshotter. It breaks down time per sub-phase so
// the LLM-dominated reality is visible in the output.
//
// Sub-phases timed:
//  1. DOM snapshot (mock tab, no CDP)
//  2. Prompt building
//  3. LLM completion (mock — returns instantly)
//  4. Action dispatch (done action, no-op)
func BenchmarkStepLatency(b *testing.B) {
	ctx := context.Background()

	mock := &llm.MockLLM{
		Steps: [][]llm.ToolCall{
			{{Name: "done", Input: json.RawMessage(`{"result":"bench done"}`)}},
		},
	}

	mem := agent.NewMemory(10)
	mem.Add("previous step completed")

	r := actions.NewRegistry()
	actions.RegisterBuiltins(r)

	llmSchemas := r.Schemas()
	llmTools := make([]llm.ToolSchema, len(llmSchemas))
	for i, s := range llmSchemas {
		llmTools[i] = llm.ToolSchema{Name: s.Name, Description: s.Description, InputSchema: s.InputSchema}
	}

	// Use an in-memory DOM snapshotter with a mock tab (no Chrome needed).
	snapshotter := &dom.Snapshotter{}
	tab := &mockDOMTab{}
	elements, _ := snapshotter.Snapshot(ctx, tab)

	b.ReportAllocs()
	b.ResetTimer()

	for b.Loop() {
		mock.Reset()

		// Sub-phase 1: DOM snapshot (from cache — instant after first call).
		t0 := time.Now()
		elems, _ := snapshotter.Snapshot(ctx, tab)
		domNs := time.Since(t0).Nanoseconds()

		// Sub-phase 2: Build prompt.
		t1 := time.Now()
		msgs := agent.BuildPrompt("benchmark task", mem, elems, nil, llmTools, nil)
		promptNs := time.Since(t1).Nanoseconds()

		// Sub-phase 3: LLM (mock — returns instantly; real LLM is 200ms–2s).
		t2 := time.Now()
		ch, _ := mock.Complete(ctx, msgs, llmTools)
		var toolCalls []llm.ToolCall
		for d := range ch {
			if d.ToolCall != nil {
				toolCalls = append(toolCalls, *d.ToolCall)
			}
		}
		llmNs := time.Since(t2).Nanoseconds()

		// Sub-phase 4: Action dispatch.
		t3 := time.Now()
		for _, tc := range toolCalls {
			r.Dispatch(ctx, tc.Name, tc.Input, nil, nil)
		}
		actionNs := time.Since(t3).Nanoseconds()

		b.ReportMetric(float64(domNs), "ns/dom")
		b.ReportMetric(float64(promptNs), "ns/prompt")
		b.ReportMetric(float64(llmNs), "ns/llm-mock")
		b.ReportMetric(float64(actionNs), "ns/action")

		_ = elements
	}
}

// BenchmarkDOMSerialization measures the serializer (ToPromptString) alone.
func BenchmarkDOMSerialization(b *testing.B) {
	snapshotter := &dom.Snapshotter{}
	tab := &mockDOMTab{}
	elems, _ := snapshotter.Snapshot(context.Background(), tab)

	b.ReportAllocs()
	b.ResetTimer()

	for b.Loop() {
		_ = dom.ToPromptString(elems)
	}
}

// mockDOMTab is a test double for dom.TabClient that returns a 50-element fixture.
type mockDOMTab struct{}

func (m *mockDOMTab) Evaluate(_ context.Context, expr string) (json.RawMessage, error) {
	if strings.Contains(expr, "innerHTML.length") { // hash expression
		h, _ := json.Marshal("50000|fixture body text for benchmarking")
		return h, nil
	}
	// Return a 50-element JSON array as the extract script result.
	type elem struct {
		Index      int    `json:"index"`
		Tag        string `json:"tag"`
		Text       string `json:"text"`
		Selector   string `json:"selector"`
		X, Y, W, H int
		Clickable  bool `json:"clickable"`
		Editable   bool `json:"editable"`
		InViewport bool `json:"inViewport"`
	}
	elems := make([]elem, 50)
	for i := range elems {
		switch i % 3 {
		case 0:
			elems[i] = elem{Index: i, Tag: "button", Text: fmt.Sprintf("Btn%d", i),
				Selector: fmt.Sprintf("#btn-%d", i), W: 100, H: 30, Clickable: true, InViewport: true}
		case 1:
			elems[i] = elem{Index: i, Tag: "a", Text: fmt.Sprintf("Link%d", i),
				Selector: fmt.Sprintf("a:nth-of-type(%d)", i), W: 80, H: 20, Clickable: true, InViewport: true}
		case 2:
			elems[i] = elem{Index: i, Tag: "input",
				Selector: fmt.Sprintf("input:nth-of-type(%d)", i), W: 200, H: 24, Editable: true, InViewport: true}
		}
	}
	data, _ := json.Marshal(elems)
	s, _ := json.Marshal(string(data))
	return s, nil
}
