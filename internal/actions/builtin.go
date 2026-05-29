package actions

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/maneeshsagar/gouse/internal/browser"
)

// RegisterBuiltins registers all built-in actions into r.
func RegisterBuiltins(r *Registry) {
	registerNavigate(r)
	registerClick(r)
	registerInputText(r)
	registerScroll(r)
	registerExtractContent(r)
	registerScreenshot(r)
	registerSwitchTab(r)
	registerCloseTab(r)
	registerEvaluateJS(r)
	registerSelectDropdown(r)
	registerSendKeys(r)
	registerFindText(r)
	registerGoBack(r)
	registerUploadFile(r)
	registerWriteFile(r)
	registerReadFile(r)
	registerDone(r)
}

// ── navigate ─────────────────────────────────────────────────────────────────

type NavigateParams struct {
	URL string `json:"url" desc:"The URL to navigate to"`
}

func registerNavigate(r *Registry) {
	r.Register("navigate", ToolSchema{
		Description: "Navigate the current tab to a URL",
		InputSchema: SchemaFrom[NavigateParams](),
	}, func(ctx context.Context, raw json.RawMessage, s *browser.BrowserSession, tab *browser.Tab) (ActionResult, error) {
		var p NavigateParams
		if err := json.Unmarshal(raw, &p); err != nil {
			return ActionResult{}, err
		}
		if err := tab.Navigate(ctx, p.URL); err != nil {
			return ActionResult{Error: err}, err
		}
		if err := browser.WaitReady(ctx, tab); err != nil {
			return ActionResult{Error: err}, err
		}
		return ActionResult{Content: "navigated to " + p.URL}, nil
	})
}

// ── click ─────────────────────────────────────────────────────────────────────

type ClickParams struct {
	Selector string `json:"selector,omitempty" desc:"CSS selector of the element to click"`
	Index    int    `json:"index,omitempty"    desc:"Element index from the DOM snapshot"`
}

func registerClick(r *Registry) {
	r.Register("click", ToolSchema{
		Description: "Click an element identified by its CSS selector or snapshot index",
		InputSchema: SchemaFrom[ClickParams](),
	}, func(ctx context.Context, raw json.RawMessage, s *browser.BrowserSession, tab *browser.Tab) (ActionResult, error) {
		var p ClickParams
		if err := json.Unmarshal(raw, &p); err != nil {
			return ActionResult{}, err
		}
		sel := p.Selector
		if sel == "" {
			sel = fmt.Sprintf("[data-gouse-index='%d']", p.Index)
		}
		script := fmt.Sprintf(`
			var el = document.querySelector(%q);
			if (!el) throw new Error("element not found: " + %q);
			el.click();
			true
		`, sel, sel)
		if _, err := tab.Evaluate(ctx, script); err != nil {
			return ActionResult{Error: err}, err
		}
		return ActionResult{Content: "clicked " + sel}, nil
	})
}

// ── input_text ────────────────────────────────────────────────────────────────

type InputTextParams struct {
	Selector string `json:"selector,omitempty" desc:"CSS selector of the input element"`
	Index    int    `json:"index,omitempty"    desc:"Element index from the DOM snapshot"`
	Text     string `json:"text"               desc:"Text to type into the element"`
}

func registerInputText(r *Registry) {
	r.Register("input_text", ToolSchema{
		Description: "Type text into an input, textarea, or contenteditable element",
		InputSchema: SchemaFrom[InputTextParams](),
	}, func(ctx context.Context, raw json.RawMessage, s *browser.BrowserSession, tab *browser.Tab) (ActionResult, error) {
		var p InputTextParams
		if err := json.Unmarshal(raw, &p); err != nil {
			return ActionResult{}, err
		}
		sel := p.Selector
		if sel == "" {
			sel = fmt.Sprintf("[data-gouse-index='%d']", p.Index)
		}
		textJSON, _ := json.Marshal(p.Text)
		script := fmt.Sprintf(`
			var el = document.querySelector(%q);
			if (!el) throw new Error("element not found: " + %q);
			el.focus();
			el.value = %s;
			el.dispatchEvent(new Event('input', {bubbles:true}));
			el.dispatchEvent(new Event('change', {bubbles:true}));
			true
		`, sel, sel, textJSON)
		if _, err := tab.Evaluate(ctx, script); err != nil {
			return ActionResult{Error: err}, err
		}
		return ActionResult{Content: fmt.Sprintf("typed %q into %s", p.Text, sel)}, nil
	})
}

// ── scroll ────────────────────────────────────────────────────────────────────

type ScrollParams struct {
	Direction string `json:"direction" desc:"Scroll direction: up, down, left, right"`
	Amount    int    `json:"amount,omitempty" desc:"Pixels to scroll (default 300)"`
}

func registerScroll(r *Registry) {
	r.Register("scroll", ToolSchema{
		Description: "Scroll the page in the given direction",
		InputSchema: SchemaFrom[ScrollParams](),
	}, func(ctx context.Context, raw json.RawMessage, s *browser.BrowserSession, tab *browser.Tab) (ActionResult, error) {
		var p ScrollParams
		if err := json.Unmarshal(raw, &p); err != nil {
			return ActionResult{}, err
		}
		amount := p.Amount
		if amount == 0 {
			amount = 300
		}
		var dx, dy int
		switch strings.ToLower(p.Direction) {
		case "down":
			dy = amount
		case "up":
			dy = -amount
		case "right":
			dx = amount
		case "left":
			dx = -amount
		default:
			return ActionResult{}, fmt.Errorf("actions: unknown scroll direction %q", p.Direction)
		}
		script := fmt.Sprintf(`window.scrollBy(%d, %d); true`, dx, dy)
		if _, err := tab.Evaluate(ctx, script); err != nil {
			return ActionResult{Error: err}, err
		}
		return ActionResult{Content: fmt.Sprintf("scrolled %s by %dpx", p.Direction, amount)}, nil
	})
}

// ── extract_content ───────────────────────────────────────────────────────────

// extractContentChunk is the number of characters returned per page.
// Long pages are split into chunks; use the offset param to read further.
const extractContentChunk = 6000

type ExtractContentParams struct {
	Selector string `json:"selector,omitempty" desc:"CSS selector to extract from (default: body)"`
	Offset   int    `json:"offset,omitempty"   desc:"Character offset to start reading from (default 0). Use to read beyond the first 6000 chars of a long page."`
}

func registerExtractContent(r *Registry) {
	r.Register("extract_content", ToolSchema{
		Description: "Extract visible text from the page or a CSS-selected element. Returns up to 6000 chars starting at offset. Use offset to paginate long pages.",
		InputSchema: SchemaFrom[ExtractContentParams](),
	}, func(ctx context.Context, raw json.RawMessage, s *browser.BrowserSession, tab *browser.Tab) (ActionResult, error) {
		var p ExtractContentParams
		if err := json.Unmarshal(raw, &p); err != nil {
			return ActionResult{}, err
		}
		sel := "body"
		if p.Selector != "" {
			sel = p.Selector
		}
		script := fmt.Sprintf(`
			(function() {
				var el = document.querySelector(%q);
				if (!el) return "element not found: " + %q;
				var text = el.innerText;
				var total = text.length;
				var chunk = text.slice(%d, %d);
				var remaining = Math.max(0, total - %d);
				return chunk + (remaining > 0 ? "\n[... " + remaining + " more chars — use offset=" + %d + " to continue]" : "");
			})()
		`, sel, sel, p.Offset, p.Offset+extractContentChunk, p.Offset+extractContentChunk, p.Offset+extractContentChunk)
		val, err := tab.Evaluate(ctx, script)
		if err != nil {
			return ActionResult{Error: err}, err
		}
		var text string
		json.Unmarshal(val, &text)
		return ActionResult{Content: text}, nil
	})
}

// ── screenshot ────────────────────────────────────────────────────────────────

type ScreenshotParams struct {
	Quality int `json:"quality,omitempty" desc:"WebP quality 0-100 (default 75)"`
}

func registerScreenshot(r *Registry) {
	r.Register("screenshot", ToolSchema{
		Description: "Capture a screenshot of the current tab as a WebP image",
		InputSchema: SchemaFrom[ScreenshotParams](),
	}, func(ctx context.Context, raw json.RawMessage, s *browser.BrowserSession, tab *browser.Tab) (ActionResult, error) {
		var p ScreenshotParams
		if err := json.Unmarshal(raw, &p); err != nil {
			return ActionResult{}, err
		}
		q := p.Quality
		if q == 0 {
			q = 75
		}
		data, err := tab.Screenshot(ctx, q)
		if err != nil {
			return ActionResult{Error: err}, err
		}
		return ActionResult{Content: fmt.Sprintf("screenshot: %d bytes", len(data))}, nil
	})
}

// ── switch_tab ────────────────────────────────────────────────────────────────

type SwitchTabParams struct {
	// No params needed — tab management is handled at the session level.
}

func registerSwitchTab(r *Registry) {
	r.Register("switch_tab", ToolSchema{
		Description: "Switch to a different open tab (not yet implemented — placeholder)",
		InputSchema: SchemaFrom[SwitchTabParams](),
	}, func(ctx context.Context, raw json.RawMessage, s *browser.BrowserSession, tab *browser.Tab) (ActionResult, error) {
		return ActionResult{Content: "switch_tab: not yet implemented"}, nil
	})
}

// ── close_tab ─────────────────────────────────────────────────────────────────

type CloseTabParams struct{}

func registerCloseTab(r *Registry) {
	r.Register("close_tab", ToolSchema{
		Description: "Close the current tab",
		InputSchema: SchemaFrom[CloseTabParams](),
	}, func(ctx context.Context, raw json.RawMessage, s *browser.BrowserSession, tab *browser.Tab) (ActionResult, error) {
		if err := s.CloseTab(ctx, tab); err != nil {
			return ActionResult{Error: err}, err
		}
		return ActionResult{Content: "tab closed"}, nil
	})
}

// ── evaluate_js ───────────────────────────────────────────────────────────────

type EvaluateJSParams struct {
	Expression string `json:"expression" desc:"JavaScript expression to evaluate"`
}

func registerEvaluateJS(r *Registry) {
	r.Register("evaluate_js", ToolSchema{
		Description: "Evaluate arbitrary JavaScript in the current page context",
		InputSchema: SchemaFrom[EvaluateJSParams](),
	}, func(ctx context.Context, raw json.RawMessage, s *browser.BrowserSession, tab *browser.Tab) (ActionResult, error) {
		var p EvaluateJSParams
		if err := json.Unmarshal(raw, &p); err != nil {
			return ActionResult{}, err
		}
		val, err := tab.Evaluate(ctx, p.Expression)
		if err != nil {
			return ActionResult{Error: err}, err
		}
		return ActionResult{Content: string(val)}, nil
	})
}

// ── select_dropdown ───────────────────────────────────────────────────────────

type SelectDropdownParams struct {
	Selector string `json:"selector,omitempty" desc:"CSS selector of the <select> element"`
	Index    int    `json:"index,omitempty"    desc:"Element index from the DOM snapshot"`
	Value    string `json:"value"              desc:"The option value to select"`
}

func registerSelectDropdown(r *Registry) {
	r.Register("select_dropdown", ToolSchema{
		Description: "Select an option in a <select> dropdown element",
		InputSchema: SchemaFrom[SelectDropdownParams](),
	}, func(ctx context.Context, raw json.RawMessage, s *browser.BrowserSession, tab *browser.Tab) (ActionResult, error) {
		var p SelectDropdownParams
		if err := json.Unmarshal(raw, &p); err != nil {
			return ActionResult{}, err
		}
		sel := p.Selector
		if sel == "" {
			sel = fmt.Sprintf("select:nth-of-type(%d)", p.Index+1)
		}
		valJSON, _ := json.Marshal(p.Value)
		script := fmt.Sprintf(`
			var el = document.querySelector(%q);
			if (!el) throw new Error("select not found: " + %q);
			el.value = %s;
			el.dispatchEvent(new Event('change', {bubbles:true}));
			true
		`, sel, sel, valJSON)
		if _, err := tab.Evaluate(ctx, script); err != nil {
			return ActionResult{Error: err}, err
		}
		return ActionResult{Content: fmt.Sprintf("selected %q in %s", p.Value, sel)}, nil
	})
}

// ── send_keys ─────────────────────────────────────────────────────────────────

type SendKeysParams struct {
	Keys string `json:"keys" desc:"Key sequence to send (e.g. Enter, Tab, Escape)"`
}

func registerSendKeys(r *Registry) {
	r.Register("send_keys", ToolSchema{
		Description: "Send keyboard events to the focused element. Use keys='Enter' to submit forms or search boxes.",
		InputSchema: SchemaFrom[SendKeysParams](),
	}, func(ctx context.Context, raw json.RawMessage, s *browser.BrowserSession, tab *browser.Tab) (ActionResult, error) {
		var p SendKeysParams
		if err := json.Unmarshal(raw, &p); err != nil {
			return ActionResult{}, err
		}
		keysJSON, _ := json.Marshal(p.Keys)
		// For Enter, also fire keypress and attempt form submission — covers both
		// event-listener-based and native HTML form handlers.
		script := fmt.Sprintf(`
			var el = document.activeElement || document.body;
			var opts = {key: %s, code: %s, keyCode: 13, which: 13, bubbles: true, cancelable: true};
			el.dispatchEvent(new KeyboardEvent('keydown',  opts));
			el.dispatchEvent(new KeyboardEvent('keypress', opts));
			el.dispatchEvent(new KeyboardEvent('keyup',    opts));
			if (%s === 'Enter') {
				var form = el.closest ? el.closest('form') : null;
				if (form) {
					var ev = new Event('submit', {bubbles:true, cancelable:true});
					form.dispatchEvent(ev);
					if (!ev.defaultPrevented) form.submit();
				}
			}
			true
		`, keysJSON, keysJSON, keysJSON)
		if _, err := tab.Evaluate(ctx, script); err != nil {
			return ActionResult{Error: err}, err
		}
		return ActionResult{Content: "sent keys: " + p.Keys}, nil
	})
}

// ── find_text ─────────────────────────────────────────────────────────────────

type FindTextParams struct {
	Text string `json:"text" desc:"Text to search for on the current page"`
}

func registerFindText(r *Registry) {
	r.Register("find_text", ToolSchema{
		Description: "Search for text on the current page and return its location",
		InputSchema: SchemaFrom[FindTextParams](),
	}, func(ctx context.Context, raw json.RawMessage, s *browser.BrowserSession, tab *browser.Tab) (ActionResult, error) {
		var p FindTextParams
		if err := json.Unmarshal(raw, &p); err != nil {
			return ActionResult{}, err
		}
		textJSON, _ := json.Marshal(p.Text)
		script := fmt.Sprintf(`
			var text = %s;
			var body = document.body.innerText || '';
			var idx = body.toLowerCase().indexOf(text.toLowerCase());
			idx >= 0 ? ('found at position ' + idx) : 'not found'
		`, textJSON)
		val, err := tab.Evaluate(ctx, script)
		if err != nil {
			return ActionResult{Error: err}, err
		}
		var result string
		json.Unmarshal(val, &result)
		return ActionResult{Content: result}, nil
	})
}

// ── go_back ───────────────────────────────────────────────────────────────────

type GoBackParams struct{}

func registerGoBack(r *Registry) {
	r.Register("go_back", ToolSchema{
		Description: "Navigate the browser back to the previous page",
		InputSchema: SchemaFrom[GoBackParams](),
	}, func(ctx context.Context, raw json.RawMessage, s *browser.BrowserSession, tab *browser.Tab) (ActionResult, error) {
		if _, err := tab.Evaluate(ctx, `window.history.back(); true`); err != nil {
			return ActionResult{Error: err}, err
		}
		if err := browser.WaitReady(ctx, tab); err != nil {
			return ActionResult{Error: err}, err
		}
		return ActionResult{Content: "navigated back"}, nil
	})
}

// ── upload_file ───────────────────────────────────────────────────────────────

// UploadFileParams is the parameter struct for the upload_file action.
// Files must be absolute paths on the local machine where gouse is running.
type UploadFileParams struct {
	Selector string   `json:"selector"           desc:"CSS selector of the <input type='file'> element"`
	Index    int      `json:"index,omitempty"    desc:"Element index from the DOM snapshot (alternative to selector)"`
	Paths    []string `json:"paths"              desc:"Absolute local file paths to attach (e.g. [\"/home/user/resume.pdf\"])"`
}

func registerUploadFile(r *Registry) {
	r.Register("upload_file", ToolSchema{
		Description: "Attach one or more local files to a file input element (<input type='file'>). " +
			"Equivalent to Playwright's page.set_input_files(). No file picker dialog is shown. " +
			"Use selector or index to identify the input; paths must be absolute local paths.",
		InputSchema: SchemaFrom[UploadFileParams](),
	}, func(ctx context.Context, raw json.RawMessage, s *browser.BrowserSession, tab *browser.Tab) (ActionResult, error) {
		var p UploadFileParams
		if err := json.Unmarshal(raw, &p); err != nil {
			return ActionResult{}, err
		}
		if len(p.Paths) == 0 {
			return ActionResult{}, fmt.Errorf("actions: upload_file: paths must not be empty")
		}

		// Validate all files exist before touching the browser.
		for _, path := range p.Paths {
			if _, err := os.Stat(path); err != nil {
				return ActionResult{Error: err}, fmt.Errorf("actions: upload_file: file not found: %s", path)
			}
		}

		sel := p.Selector
		if sel == "" {
			sel = fmt.Sprintf("[data-gouse-index='%d']", p.Index)
		}

		if err := tab.SetFileInputFiles(ctx, sel, p.Paths); err != nil {
			return ActionResult{Error: err}, err
		}

		names := make([]string, len(p.Paths))
		for i, path := range p.Paths {
			// Use just the filename in the confirmation message.
			parts := strings.Split(path, "/")
			names[i] = parts[len(parts)-1]
		}
		return ActionResult{
			Content: fmt.Sprintf("attached %d file(s) to %s: %s", len(p.Paths), sel, strings.Join(names, ", ")),
		}, nil
	})
}

// ── write_file ────────────────────────────────────────────────────────────────

type WriteFileParams struct {
	Path    string `json:"path"    desc:"File path to write to"`
	Content string `json:"content" desc:"Text content to write"`
}

func registerWriteFile(r *Registry) {
	r.Register("write_file", ToolSchema{
		Description: "Write text content to a local file",
		InputSchema: SchemaFrom[WriteFileParams](),
	}, func(ctx context.Context, raw json.RawMessage, s *browser.BrowserSession, tab *browser.Tab) (ActionResult, error) {
		var p WriteFileParams
		if err := json.Unmarshal(raw, &p); err != nil {
			return ActionResult{}, err
		}
		if err := os.WriteFile(p.Path, []byte(p.Content), 0644); err != nil {
			return ActionResult{Error: err}, err
		}
		return ActionResult{Content: fmt.Sprintf("wrote %d bytes to %s", len(p.Content), p.Path)}, nil
	})
}

// ── read_file ─────────────────────────────────────────────────────────────────

type ReadFileParams struct {
	Path string `json:"path" desc:"File path to read from"`
}

func registerReadFile(r *Registry) {
	r.Register("read_file", ToolSchema{
		Description: "Read text content from a local file",
		InputSchema: SchemaFrom[ReadFileParams](),
	}, func(ctx context.Context, raw json.RawMessage, s *browser.BrowserSession, tab *browser.Tab) (ActionResult, error) {
		var p ReadFileParams
		if err := json.Unmarshal(raw, &p); err != nil {
			return ActionResult{}, err
		}
		data, err := os.ReadFile(p.Path)
		if err != nil {
			return ActionResult{Error: err}, err
		}
		return ActionResult{Content: string(data)}, nil
	})
}

// ── done ──────────────────────────────────────────────────────────────────────

type DoneParams struct {
	Result string `json:"result" desc:"Final result or summary of the completed task"`
}

func registerDone(r *Registry) {
	r.Register("done", ToolSchema{
		Description: "Signal that the task is complete and return the final result",
		InputSchema: SchemaFrom[DoneParams](),
	}, func(ctx context.Context, raw json.RawMessage, s *browser.BrowserSession, tab *browser.Tab) (ActionResult, error) {
		var p DoneParams
		if err := json.Unmarshal(raw, &p); err != nil {
			return ActionResult{}, err
		}
		return ActionResult{Content: p.Result, Done: true}, nil
	})
}
