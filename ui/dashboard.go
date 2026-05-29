// Package ui provides a live web dashboard for monitoring gouse agent runs.
//
// It streams Server-Sent Events (SSE) to a browser and renders each step's
// screenshot, tool calls, and results in real time — similar to browser-use's
// built-in UI, but served from a single self-contained Go binary.
//
// Usage:
//
//	dash := ui.NewDashboard(ui.Config{Port: 7788})
//	go dash.Serve(ctx)
//
//	result, err := agent.Run(ctx, agent.Config{
//	    Task:       "...",
//	    OnStep:     dash.OnStep,
//	    OnToolCall: dash.OnToolCall,
//	    OnDone:     dash.OnDone,
//	})
package ui

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/maneeshsagar/gouse/agent"
)

// Config holds dashboard configuration.
type Config struct {
	// Port is the HTTP port to listen on. Default: 7788.
	Port int
	// Host is the address to bind. Default: "127.0.0.1".
	Host string
}

// event is an SSE payload sent to connected browsers.
type event struct {
	Type string `json:"type"`
	Data any    `json:"data"`
}

// stepPayload is the JSON body of a "step" event.
type stepPayload struct {
	Step         int    `json:"step"`
	Task         string `json:"task"`
	ScreenshotB64 string `json:"screenshot_b64,omitempty"` // base64 WebP
	ElementCount int    `json:"element_count"`
	Time         string `json:"time"`
}

// toolCallPayload is the JSON body of a "tool_call" event.
type toolCallPayload struct {
	Step   int             `json:"step"`
	Name   string          `json:"name"`
	Input  json.RawMessage `json:"input"`
	Result string          `json:"result"`
	Error  string          `json:"error,omitempty"`
	Done   bool            `json:"done"`
	Time   string          `json:"time"`
}

// donePayload is the JSON body of a "done" event.
type donePayload struct {
	Result string `json:"result"`
	Steps  int    `json:"steps"`
	Error  string `json:"error,omitempty"`
	Time   string `json:"time"`
}

// Dashboard is a live web dashboard for a gouse agent run.
// It is safe to reuse across multiple sequential agent.Run calls.
type Dashboard struct {
	cfg     Config
	mu      sync.RWMutex
	clients map[chan []byte]struct{}
}

// NewDashboard creates a dashboard. Call Serve to start the HTTP server.
func NewDashboard(cfg Config) *Dashboard {
	if cfg.Port == 0 {
		cfg.Port = 7788
	}
	if cfg.Host == "" {
		cfg.Host = "127.0.0.1"
	}
	return &Dashboard{
		cfg:     cfg,
		clients: make(map[chan []byte]struct{}),
	}
}

// Serve starts the HTTP server and blocks until ctx is cancelled.
// Call it in a goroutine: go dash.Serve(ctx)
func (d *Dashboard) Serve(ctx context.Context) error {
	mux := http.NewServeMux()
	mux.HandleFunc("/events", d.handleSSE)
	mux.HandleFunc("/", d.handleIndex)

	addr := fmt.Sprintf("%s:%d", d.cfg.Host, d.cfg.Port)
	srv := &http.Server{Addr: addr, Handler: mux}

	slog.Info("gouse dashboard", "url", "http://"+addr)

	go func() {
		<-ctx.Done()
		shutCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		srv.Shutdown(shutCtx) //nolint:errcheck
	}()

	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		return fmt.Errorf("ui: dashboard: %w", err)
	}
	return nil
}

// OnStep implements the agent.Config.OnStep hook.
func (d *Dashboard) OnStep(e agent.StepEvent) {
	var b64 string
	if len(e.Screenshot) > 0 {
		b64 = base64.StdEncoding.EncodeToString(e.Screenshot)
	}
	d.broadcast(event{
		Type: "step",
		Data: stepPayload{
			Step:          e.Step,
			Task:          e.Task,
			ScreenshotB64: b64,
			ElementCount:  e.ElementCount,
			Time:          time.Now().Format("15:04:05"),
		},
	})
}

// OnToolCall implements the agent.Config.OnToolCall hook.
func (d *Dashboard) OnToolCall(e agent.ToolCallEvent) {
	errStr := ""
	if e.Err != nil {
		errStr = e.Err.Error()
	}
	d.broadcast(event{
		Type: "tool_call",
		Data: toolCallPayload{
			Step:   e.Step,
			Name:   e.Name,
			Input:  e.Input,
			Result: e.Result,
			Error:  errStr,
			Done:   e.Done,
			Time:   time.Now().Format("15:04:05"),
		},
	})
}

// OnDone implements the agent.Config.OnDone hook.
func (d *Dashboard) OnDone(e agent.DoneEvent) {
	errStr := ""
	if e.Err != nil {
		errStr = e.Err.Error()
	}
	d.broadcast(event{
		Type: "done",
		Data: donePayload{
			Result: e.Result,
			Steps:  e.Steps,
			Error:  errStr,
			Time:   time.Now().Format("15:04:05"),
		},
	})
}

// broadcast sends an event to every connected SSE client.
func (d *Dashboard) broadcast(e event) {
	data, err := json.Marshal(e)
	if err != nil {
		return
	}
	msg := append([]byte("data: "), data...)
	msg = append(msg, '\n', '\n')

	d.mu.RLock()
	defer d.mu.RUnlock()
	for ch := range d.clients {
		select {
		case ch <- msg:
		default: // slow client — skip rather than block
		}
	}
}

// handleSSE is the GET /events endpoint (Server-Sent Events).
func (d *Dashboard) handleSSE(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("Access-Control-Allow-Origin", "*")

	ch := make(chan []byte, 32)
	d.mu.Lock()
	d.clients[ch] = struct{}{}
	d.mu.Unlock()

	defer func() {
		d.mu.Lock()
		delete(d.clients, ch)
		d.mu.Unlock()
	}()

	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming not supported", http.StatusInternalServerError)
		return
	}

	// Send a heartbeat immediately so the browser knows we're alive.
	fmt.Fprintf(w, ": heartbeat\n\n")
	flusher.Flush()

	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case msg := <-ch:
			w.Write(msg) //nolint:errcheck
			flusher.Flush()
		case <-ticker.C:
			fmt.Fprintf(w, ": heartbeat\n\n")
			flusher.Flush()
		case <-r.Context().Done():
			return
		}
	}
}

// handleIndex serves the dashboard HTML.
func (d *Dashboard) handleIndex(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Write([]byte(dashboardHTML)) //nolint:errcheck
}

// dashboardHTML is the self-contained single-page dashboard.
const dashboardHTML = `<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="UTF-8">
<meta name="viewport" content="width=device-width, initial-scale=1.0">
<title>gouse — live agent dashboard</title>
<style>
  * { box-sizing: border-box; margin: 0; padding: 0; }
  body { font-family: -apple-system, BlinkMacSystemFont, "Segoe UI", sans-serif;
         background: #0f0f0f; color: #e0e0e0; height: 100vh; display: flex; flex-direction: column; }
  header { background: #1a1a1a; border-bottom: 1px solid #2a2a2a;
           padding: 12px 20px; display: flex; align-items: center; gap: 12px; }
  header h1 { font-size: 18px; font-weight: 600; color: #fff; }
  header h1 span { color: #6ee7b7; }
  #status-dot { width: 10px; height: 10px; border-radius: 50%; background: #444; flex-shrink: 0; }
  #status-dot.connected { background: #6ee7b7; box-shadow: 0 0 6px #6ee7b7; }
  #status-dot.done      { background: #60a5fa; box-shadow: 0 0 6px #60a5fa; }
  #status-dot.error     { background: #f87171; box-shadow: 0 0 6px #f87171; }
  #status-text { font-size: 13px; color: #888; }
  #step-badge { margin-left: auto; background: #2a2a2a; border: 1px solid #3a3a3a;
                border-radius: 20px; padding: 4px 12px; font-size: 13px; color: #aaa; }
  main { display: flex; flex: 1; overflow: hidden; }

  /* Left: screenshot pane */
  #screen-pane { width: 55%; border-right: 1px solid #2a2a2a;
                  display: flex; flex-direction: column; }
  #task-bar { background: #1a1a1a; padding: 10px 16px; font-size: 13px;
              color: #aaa; border-bottom: 1px solid #2a2a2a; min-height: 40px; }
  #task-bar strong { color: #e0e0e0; }
  #screenshot-wrap { flex: 1; overflow: hidden; display: flex;
                      align-items: center; justify-content: center; background: #111; }
  #screenshot { max-width: 100%; max-height: 100%; object-fit: contain;
                display: none; border-radius: 4px; }
  #no-screen { color: #444; font-size: 14px; }

  /* Right: activity log */
  #log-pane { width: 45%; display: flex; flex-direction: column; }
  #log-header { background: #1a1a1a; padding: 10px 16px; font-size: 12px;
                font-weight: 600; color: #888; letter-spacing: 0.06em;
                text-transform: uppercase; border-bottom: 1px solid #2a2a2a; }
  #log { flex: 1; overflow-y: auto; padding: 8px 0; }
  .log-item { padding: 8px 16px; border-bottom: 1px solid #1a1a1a;
              font-size: 13px; line-height: 1.5; }
  .log-item:hover { background: #181818; }
  .log-item .time { color: #555; font-size: 11px; margin-bottom: 2px; }
  .log-item .tool { font-weight: 600; }
  .tool-navigate  { color: #60a5fa; }
  .tool-click     { color: #f59e0b; }
  .tool-input_text{ color: #a78bfa; }
  .tool-extract_content { color: #34d399; }
  .tool-scroll    { color: #94a3b8; }
  .tool-screenshot{ color: #94a3b8; }
  .tool-done      { color: #6ee7b7; }
  .tool-other     { color: #e0e0e0; }
  .log-item .result { color: #aaa; margin-top: 3px; word-break: break-word; }
  .log-item .result.err { color: #f87171; }
  .log-item .input-json { color: #64748b; font-family: monospace; font-size: 11px; margin-top: 2px; }
  .step-divider { padding: 6px 16px; background: #161616; color: #555;
                  font-size: 11px; font-weight: 600; text-transform: uppercase;
                  letter-spacing: 0.08em; border-bottom: 1px solid #1a1a1a; }
  .done-banner { padding: 12px 16px; background: #052e16; color: #6ee7b7;
                 font-size: 13px; border-bottom: 1px solid #166534; }
  .error-banner { padding: 12px 16px; background: #1c0505; color: #f87171;
                  font-size: 13px; border-bottom: 1px solid #7f1d1d; }
</style>
</head>
<body>
<header>
  <div id="status-dot"></div>
  <h1>gou<span>se</span></h1>
  <span id="status-text">waiting for agent…</span>
  <div id="step-badge">step —</div>
</header>
<main>
  <div id="screen-pane">
    <div id="task-bar">Task: <strong id="task-text">—</strong></div>
    <div id="screenshot-wrap">
      <img id="screenshot" alt="browser screenshot">
      <span id="no-screen">no screenshot yet</span>
    </div>
  </div>
  <div id="log-pane">
    <div id="log-header">Activity log</div>
    <div id="log"></div>
  </div>
</main>
<script>
const dot     = document.getElementById('status-dot');
const statusT = document.getElementById('status-text');
const stepBdg = document.getElementById('step-badge');
const taskTxt = document.getElementById('task-text');
const screen  = document.getElementById('screenshot');
const noScr   = document.getElementById('no-screen');
const log     = document.getElementById('log');

let currentStep = 0;

function toolClass(name) {
  const known = ['navigate','click','input_text','extract_content','scroll','screenshot','done'];
  return known.includes(name) ? 'tool-' + name : 'tool-other';
}

function prettyInput(raw) {
  try {
    const obj = JSON.parse(raw);
    return JSON.stringify(obj);
  } catch { return raw; }
}

function addStepDivider(step, task) {
  const d = document.createElement('div');
  d.className = 'step-divider';
  d.textContent = 'Step ' + step;
  log.prepend(d);
}

function addToolCall(data) {
  const item = document.createElement('div');
  item.className = 'log-item';
  const resultClass = data.error ? 'result err' : 'result';
  const resultText  = data.error || (data.result.length > 200 ? data.result.slice(0,200)+'…' : data.result);
  item.innerHTML =
    '<div class="time">' + data.time + '</div>' +
    '<div class="tool ' + toolClass(data.name) + '">' + data.name + '</div>' +
    '<div class="input-json">' + prettyInput(JSON.stringify(data.input)) + '</div>' +
    '<div class="' + resultClass + '">' + resultText + '</div>';
  log.insertBefore(item, log.children[1] || null);
}

function addBanner(data, isError) {
  const b = document.createElement('div');
  b.className = isError ? 'error-banner' : 'done-banner';
  if (isError) {
    b.textContent = '✗ Error: ' + data.error;
  } else {
    b.textContent = '✓ Done in ' + data.steps + ' steps: ' + (data.result.slice(0,120) || '(no content)');
  }
  log.prepend(b);
}

const es = new EventSource('/events');

es.onopen = () => {
  dot.className = 'connected';
  statusT.textContent = 'connected — waiting for agent';
};

es.onerror = () => {
  dot.className = 'error';
  statusT.textContent = 'disconnected — is the server running?';
};

es.onmessage = (e) => {
  const msg = JSON.parse(e.data);

  if (msg.type === 'step') {
    const d = msg.data;
    if (d.step !== currentStep) {
      currentStep = d.step;
      addStepDivider(d.step, d.task);
    }
    taskTxt.textContent = d.task;
    stepBdg.textContent = 'step ' + d.step + ' · ' + d.element_count + ' elements';
    statusT.textContent = 'running · step ' + d.step;
    dot.className = 'connected';
    if (d.screenshot_b64) {
      screen.src = 'data:image/webp;base64,' + d.screenshot_b64;
      screen.style.display = 'block';
      noScr.style.display  = 'none';
    }
  }

  if (msg.type === 'tool_call') {
    addToolCall(msg.data);
  }

  if (msg.type === 'done') {
    const d = msg.data;
    const isError = !!d.error;
    dot.className = isError ? 'error' : 'done';
    statusT.textContent = isError ? 'finished with error' : 'task completed ✓';
    stepBdg.textContent = d.steps + ' steps total';
    addBanner(d, isError);
  }
};
</script>
</body>
</html>
`
