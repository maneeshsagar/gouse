package browser

import (
	"context"
	"fmt"
	"time"
)

// TabPool maintains a pool of pre-warmed browser tabs for low-latency reuse.
// Warm tabs have Page, Network, and Runtime domains already enabled.
type TabPool struct {
	session *BrowserSession
	ch      chan *Tab // buffered channel; cap == warm tab count
}

func newTabPool(s *BrowserSession, size int) *TabPool {
	return &TabPool{
		session: s,
		ch:      make(chan *Tab, size),
	}
}

// warmUp opens size tabs and adds them to the pool.
func (p *TabPool) warmUp(ctx context.Context) error {
	for i := 0; i < cap(p.ch); i++ {
		tab, err := p.session.openTab(ctx)
		if err != nil {
			return fmt.Errorf("tabpool: warm up tab %d: %w", i, err)
		}
		p.ch <- tab
	}
	return nil
}

// acquire returns a tab from the pool, blocking until one is available or
// ctx is cancelled. If the pool is empty, a new tab is opened immediately.
func (p *TabPool) acquire(ctx context.Context) (*Tab, error) {
	select {
	case tab := <-p.ch:
		return tab, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	default:
		// Pool exhausted — open a fresh tab rather than block.
		return p.session.openTab(ctx)
	}
}

// release navigates the tab back to about:blank to clear its state, then
// returns it to the pool. If the pool is full the tab is closed instead.
//
// Resetting the navigation prevents the next task from starting on a page left
// over from the previous task (e.g. Wikipedia), which would waste a step and
// confuse the LLM with stale elements in its first prompt.
func (p *TabPool) release(ctx context.Context, tab *Tab) {
	// Use a short independent timeout so a slow or broken page can't block release.
	resetCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	_ = tab.Navigate(resetCtx, "about:blank") // non-fatal; best-effort reset

	select {
	case p.ch <- tab:
		// Returned to pool in clean state.
	default:
		// Pool full; close this tab to free resources.
		p.session.CloseTab(ctx, tab)
	}
}

// close drains and discards all tabs in the pool. Called during session Close.
func (p *TabPool) close() {
	for {
		select {
		case <-p.ch:
			// discard
		default:
			return
		}
	}
}

// Release navigates the tab to a blank page and returns it to its session's pool.
// It is safe to call concurrently.
func (t *Tab) Release(ctx context.Context) {
	t.session.pool.release(ctx, t)
}
