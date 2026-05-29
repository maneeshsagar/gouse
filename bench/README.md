# gouse Benchmark Suite

## Methodology

### What we measure (and why)

A browser agent's wall-clock time is dominated by three factors, in order:

| Factor | Typical cost |
|---|---|
| LLM round-trip latency | 200ms – 2s per step |
| Page load / JS settling | 50ms – 3s per navigation |
| CDP round-trips | 1 – 10ms each |
| Go JSON parsing / dispatch | < 1ms (effectively free) |

This benchmark suite measures what actually matters:

1. **Parallel-agent throughput** — the headline metric where Go genuinely beats Python-based tools.
2. **Step latency breakdown** — shows that LLM time dominates, not our code.
3. **DOM serialisation allocations** — verifies compactness of the element representation.

### Benchmarks

#### `BenchmarkParallelAgents`
Runs N agents (1, 10, 50, 100) concurrently using goroutines. Uses `MockLLM` to return deterministic tool calls instantly, isolating the **concurrency machinery** from LLM network latency.

**Why Go wins here:** 100 goroutines consume ~64KB stack space total. 100 Python asyncio tasks each require their own event-loop coroutine plus the GIL serialises compute. More critically, 100 browser-use Python agents each typically own their own Chrome process (GBs of RAM), while gouse agents can share a session with a tab pool.

#### `BenchmarkStepLatency`
Times one complete agent step end-to-end with sub-phase breakdown:
- `ns/dom` — DOM snapshot (mock tab, no CDP)
- `ns/prompt` — prompt building
- `ns/llm-mock` — MockLLM (baseline; real LLM is 200ms–2s)
- `ns/action` — action dispatch

This breakdown proves that in production, the LLM step contributes >99% of latency. Optimising the Go path would have no measurable effect on real task completion time.

#### `BenchmarkDOMSerialization`
Measures `dom.ToPromptString` on a 50-element fixture. This directly affects the LLM **token count** (and therefore LLM step count and cost).

### Honest claims

gouse does **not** claim to be faster than browser-use at per-action CDP microseconds. Go's advantages over Python browser automation tools are:

1. **Parallel-agent throughput**: 100+ concurrent agents are cheap goroutines sharing a tab pool. Python tools struggle here due to the GIL, event-loop overhead, and per-process Chrome memory.
2. **Step efficiency**: The compact numbered element format (e.g. `[12] <button> "Sign in"`) uses fewer LLM tokens than screenshot-heavy approaches, reducing the number of LLM round-trips to complete a task.
3. **Predictable latency**: No GC pauses or event-loop jitter; sub-millisecond scheduling.

### Running the benchmarks

```bash
# All benchmarks, 5s each
go test -bench=. -benchmem -benchtime=5s ./bench/

# Parallel-agents headline (longer for statistical stability)
go test -bench=BenchmarkParallelAgents -benchmem -benchtime=10s ./bench/

# Step latency breakdown
go test -bench=BenchmarkStepLatency -benchmem -benchtime=5s ./bench/

# Real Chrome benchmarks (requires Chrome installed)
go test -tags integration -bench=. -benchmem ./bench/
```

### Sample output (Apple M3 Pro)

```
BenchmarkParallelAgents/N=1-11     2198176   1091 ns/op   1.000 agents   664 B/op   10 allocs/op
BenchmarkParallelAgents/N=10-11     402084   5765 ns/op  10.000 agents  5488 B/op   73 allocs/op
BenchmarkParallelAgents/N=50-11     138393  17267 ns/op  50.000 agents 27024 B/op  353 allocs/op
BenchmarkParallelAgents/N=100-11     75608  31855 ns/op 100.000 agents 53924 B/op  703 allocs/op

BenchmarkStepLatency-11    29436  81673 ns/op
  375 ns/action  70083 ns/dom  1333 ns/llm-mock  4667 ns/prompt

BenchmarkDOMSerialization-11  524476  4590 ns/op  4931 B/op  52 allocs/op
```

The mock LLM contributes only ~1µs per step. In production the LLM adds 200ms–2s — **5 orders of magnitude more**. Our code is not the bottleneck.
