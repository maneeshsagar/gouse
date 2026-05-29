package browser

import (
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"sync"

	"github.com/maneeshsagar/gouse/internal/cdp"
)

// BrowserSession manages a Chrome process and its CDP connection.
// Use Launch to create a session; call Close when done.
type BrowserSession struct {
	cmd     *exec.Cmd
	cleanup func()
	cdp     *cdp.Client
	pool    *TabPool
	mu      sync.Mutex
	tabs    map[string]*Tab // sessionID → Tab
	closed  bool
}

// Tab represents a single browser tab/page with its own CDP session.
type Tab struct {
	SessionID string
	TargetID  string
	session   *BrowserSession
}

// Launch starts a Chrome browser process and returns a BrowserSession.
// It pre-warms cfg.WarmTabs tabs (default 2) in the tab pool.
func Launch(ctx context.Context, cfg Config) (*BrowserSession, error) {
	if cfg.WarmTabs <= 0 {
		cfg.WarmTabs = 2
	}

	wsURL, cmd, cleanup, err := launchChrome(ctx, cfg)
	if err != nil {
		return nil, err
	}

	client, err := cdp.Connect(ctx, wsURL)
	if err != nil {
		cmd.Process.Kill()
		cmd.Wait()
		cleanup()
		return nil, fmt.Errorf("browser: connect to CDP: %w", err)
	}

	s := &BrowserSession{
		cmd:     cmd,
		cleanup: cleanup,
		cdp:     client,
		tabs:    make(map[string]*Tab),
	}

	s.pool = newTabPool(s, cfg.WarmTabs)
	if err := s.pool.warmUp(ctx); err != nil {
		s.cdp.Close()
		cmd.Process.Kill()
		cmd.Wait()
		cleanup()
		return nil, fmt.Errorf("browser: warm up tab pool: %w", err)
	}

	return s, nil
}

// AcquireTab returns a tab from the pre-warmed pool. The caller must call
// tab.Release() when done to return it for reuse.
func (s *BrowserSession) AcquireTab(ctx context.Context) (*Tab, error) {
	return s.pool.acquire(ctx)
}

// NewTab opens a fresh tab outside the pool. The caller owns its lifetime.
func (s *BrowserSession) NewTab(ctx context.Context) (*Tab, error) {
	return s.openTab(ctx)
}

// openTab creates a new Chrome target and attaches a CDP session to it.
func (s *BrowserSession) openTab(ctx context.Context) (*Tab, error) {
	// Create a new blank target.
	createResult, err := s.cdp.Send(ctx, cdp.MethodTargetCreateTarget, map[string]any{
		"url": "about:blank",
	})
	if err != nil {
		return nil, fmt.Errorf("browser: create target: %w", err)
	}
	var created struct {
		TargetID string `json:"targetId"`
	}
	if err := json.Unmarshal(createResult, &created); err != nil {
		return nil, fmt.Errorf("browser: parse targetId: %w", err)
	}

	// Attach to the new target.
	attachResult, err := s.cdp.Send(ctx, cdp.MethodTargetAttachToTarget, map[string]any{
		"targetId": created.TargetID,
		"flatten":  true,
	})
	if err != nil {
		return nil, fmt.Errorf("browser: attach to target: %w", err)
	}
	var attached struct {
		SessionID string `json:"sessionId"`
	}
	if err := json.Unmarshal(attachResult, &attached); err != nil {
		return nil, fmt.Errorf("browser: parse sessionId: %w", err)
	}

	tab := &Tab{
		SessionID: attached.SessionID,
		TargetID:  created.TargetID,
		session:   s,
	}

	// Enable Page and Network domains for this tab.
	_, err = s.cdp.SendToSession(ctx, tab.SessionID, cdp.MethodPageEnable, nil)
	if err != nil {
		return nil, fmt.Errorf("browser: enable Page: %w", err)
	}
	_, err = s.cdp.SendToSession(ctx, tab.SessionID, cdp.MethodNetworkEnable, nil)
	if err != nil {
		return nil, fmt.Errorf("browser: enable Network: %w", err)
	}
	_, err = s.cdp.SendToSession(ctx, tab.SessionID, cdp.MethodRuntimeEnable, nil)
	if err != nil {
		return nil, fmt.Errorf("browser: enable Runtime: %w", err)
	}

	// Enable lifecycle events for WaitReady.
	_, err = s.cdp.SendToSession(ctx, tab.SessionID, "Page.setLifecycleEventsEnabled", map[string]any{
		"enabled": true,
	})
	if err != nil {
		return nil, fmt.Errorf("browser: enable lifecycle events: %w", err)
	}

	s.mu.Lock()
	s.tabs[tab.SessionID] = tab
	s.mu.Unlock()

	return tab, nil
}

// CloseTab closes the given tab and removes it from the session.
func (s *BrowserSession) CloseTab(ctx context.Context, tab *Tab) error {
	s.mu.Lock()
	delete(s.tabs, tab.SessionID)
	s.mu.Unlock()

	_, err := s.cdp.Send(ctx, cdp.MethodTargetCloseTarget, map[string]any{
		"targetId": tab.TargetID,
	})
	return err
}

// Navigate navigates the tab to the given URL.
func (t *Tab) Navigate(ctx context.Context, url string) error {
	_, err := t.session.cdp.SendToSession(ctx, t.SessionID, cdp.MethodPageNavigate, map[string]any{
		"url": url,
	})
	return err
}

// Evaluate executes JavaScript in the tab and returns the result.
func (t *Tab) Evaluate(ctx context.Context, expression string) (json.RawMessage, error) {
	result, err := t.session.cdp.SendToSession(ctx, t.SessionID, cdp.MethodRuntimeEvaluate, map[string]any{
		"expression":    expression,
		"returnByValue": true,
		"awaitPromise":  true,
	})
	if err != nil {
		return nil, err
	}
	var evalResult struct {
		Result struct {
			Value json.RawMessage `json:"value"`
			Type  string          `json:"type"`
		} `json:"result"`
		ExceptionDetails *struct {
			Text string `json:"text"`
		} `json:"exceptionDetails"`
	}
	if err := json.Unmarshal(result, &evalResult); err != nil {
		return nil, fmt.Errorf("browser: parse evaluate result: %w", err)
	}
	if evalResult.ExceptionDetails != nil {
		return nil, fmt.Errorf("browser: JS exception: %s", evalResult.ExceptionDetails.Text)
	}
	return evalResult.Result.Value, nil
}

// Screenshot captures a WebP screenshot of the current tab.
// quality should be 0–100; 75 is a good default.
func (t *Tab) Screenshot(ctx context.Context, quality int) ([]byte, error) {
	result, err := t.session.cdp.SendToSession(ctx, t.SessionID, cdp.MethodPageCaptureScreenshot, map[string]any{
		"format":  "webp",
		"quality": quality,
	})
	if err != nil {
		return nil, err
	}
	var ss struct {
		Data []byte `json:"data"`
	}
	if err := json.Unmarshal(result, &ss); err != nil {
		return nil, fmt.Errorf("browser: parse screenshot: %w", err)
	}
	return ss.Data, nil
}

// SetFileInputFiles attaches local files to a file input element identified by
// selector. It uses the CDP DOM.setFileInputFiles command, which works without
// triggering a system file-picker dialog — equivalent to Playwright's
// page.set_input_files().
//
// selector is a CSS selector targeting the <input type="file"> element.
// paths is a slice of absolute local file paths to attach.
func (t *Tab) SetFileInputFiles(ctx context.Context, selector string, paths []string) error {
	// Step 1: get the root DOM node.
	docResult, err := t.session.cdp.SendToSession(ctx, t.SessionID, cdp.MethodDOMGetDocument, map[string]any{
		"depth": 0,
	})
	if err != nil {
		return fmt.Errorf("browser: DOM.getDocument: %w", err)
	}
	var docResp struct {
		Root struct {
			NodeID int `json:"nodeId"`
		} `json:"root"`
	}
	if err := json.Unmarshal(docResult, &docResp); err != nil {
		return fmt.Errorf("browser: parse DOM.getDocument: %w", err)
	}

	// Step 2: find the input element by CSS selector.
	qsResult, err := t.session.cdp.SendToSession(ctx, t.SessionID, cdp.MethodDOMQuerySelector, map[string]any{
		"nodeId":   docResp.Root.NodeID,
		"selector": selector,
	})
	if err != nil {
		return fmt.Errorf("browser: DOM.querySelector(%q): %w", selector, err)
	}
	var qsResp struct {
		NodeID int `json:"nodeId"`
	}
	if err := json.Unmarshal(qsResult, &qsResp); err != nil {
		return fmt.Errorf("browser: parse DOM.querySelector: %w", err)
	}
	if qsResp.NodeID == 0 {
		return fmt.Errorf("browser: file input not found: %q", selector)
	}

	// Step 3: attach the files — no file picker dialog shown.
	_, err = t.session.cdp.SendToSession(ctx, t.SessionID, cdp.MethodDOMSetFileInputFiles, map[string]any{
		"nodeId": qsResp.NodeID,
		"files":  paths,
	})
	if err != nil {
		return fmt.Errorf("browser: DOM.setFileInputFiles: %w", err)
	}
	return nil
}

// CDP returns the underlying CDP client so callers can send arbitrary commands.
func (s *BrowserSession) CDP() *cdp.Client {
	return s.cdp
}

// Close shuts down the browser session: closes the CDP connection, kills the
// Chrome process, and removes the temporary user data directory.
func (s *BrowserSession) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	s.mu.Unlock()

	s.pool.close()
	s.cdp.Close()
	if s.cmd != nil && s.cmd.Process != nil {
		s.cmd.Process.Kill()
		s.cmd.Wait()
	}
	if s.cleanup != nil {
		s.cleanup()
	}
	return nil
}

// MethodRuntimeEnable is used internally; re-exported from cdp for convenience.
const MethodRuntimeEnable = cdp.MethodRuntimeEnable
