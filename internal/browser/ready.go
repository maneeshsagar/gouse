package browser

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/maneeshsagar/gouse/internal/cdp"
)

// WaitReady blocks until the tab's page is interactive (network idle) or ctx
// is cancelled. It subscribes to CDP lifecycle events and never uses
// time.Sleep.
//
// Strategy:
//  1. Subscribe to Page.lifecycleEvent (networkIdle) — fast path.
//  2. Subscribe to Page.loadEventFired — fallback that waits for network.
//  3. After 500ms poll document.readyState as a last resort.
// maxWaitReady is the hard upper bound for WaitReady. Heavy pages (Wikipedia,
// GitHub) can fire lifecycle events indefinitely without reaching networkIdle;
// after this deadline we proceed regardless so the agent can still act.
const maxWaitReady = 12 * time.Second

func WaitReady(ctx context.Context, tab *Tab) error {
	cdpClient := tab.session.cdp

	// Buffered to avoid dropping events that arrive before we select.
	lifecycleCh := make(chan *cdp.CDPMessage, 8)
	loadCh := make(chan *cdp.CDPMessage, 4)

	unsubLifecycle := cdpClient.Subscribe(cdp.MethodPageLifecycleEvent, lifecycleCh)
	unsubLoad := cdpClient.Subscribe(cdp.MethodPageLoadEventFired, loadCh)
	defer unsubLifecycle()
	defer unsubLoad()

	pollTimer := time.NewTimer(500 * time.Millisecond)
	defer pollTimer.Stop()

	// Hard cap: never block the agent more than maxWaitReady on a single page.
	hardDeadline := time.NewTimer(maxWaitReady)
	defer hardDeadline.Stop()

	for {
		select {
		case event := <-lifecycleCh:
			if event.SessionID != tab.SessionID {
				continue
			}
			if isNetworkIdle(event) {
				return nil
			}

		case event := <-loadCh:
			if event.SessionID != tab.SessionID {
				continue
			}
			// loadEventFired means DOM is parsed; give network 500ms to settle.
			return waitForNetworkIdle(ctx, tab, 500*time.Millisecond)

		case <-pollTimer.C:
			return pollReadyState(ctx, tab)

		case <-hardDeadline.C:
			// Page is taking too long (e.g. Wikipedia JS bundles). Proceed anyway.
			return nil

		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// isNetworkIdle returns true when the lifecycle event name is "networkIdle".
func isNetworkIdle(event *cdp.CDPMessage) bool {
	if event.Params == nil {
		return false
	}
	var p struct {
		Name string `json:"name"`
	}
	return json.Unmarshal(event.Params, &p) == nil && p.Name == "networkIdle"
}

// waitForNetworkIdle waits up to d for a networkIdle lifecycle event.
func waitForNetworkIdle(ctx context.Context, tab *Tab, d time.Duration) error {
	idleCh := make(chan *cdp.CDPMessage, 4)
	unsub := tab.session.cdp.Subscribe(cdp.MethodPageLifecycleEvent, idleCh)
	defer unsub()

	timer := time.NewTimer(d)
	defer timer.Stop()

	for {
		select {
		case event := <-idleCh:
			if event.SessionID == tab.SessionID && isNetworkIdle(event) {
				return nil
			}
		case <-timer.C:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// pollReadyState polls document.readyState until "complete" or timeout.
func pollReadyState(ctx context.Context, tab *Tab) error {
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()

	deadline := time.NewTimer(10 * time.Second)
	defer deadline.Stop()

	for {
		select {
		case <-ticker.C:
			val, err := tab.Evaluate(ctx, `document.readyState`)
			if err != nil {
				return fmt.Errorf("browser: pollReadyState: %w", err)
			}
			var state string
			if json.Unmarshal(val, &state) == nil && state == "complete" {
				return nil
			}
		case <-deadline.C:
			return nil // proceed regardless
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}
