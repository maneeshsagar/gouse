package cdp

import (
	"encoding/json"
	"log/slog"

	"github.com/coder/websocket"
)

// writer owns all writes to the WebSocket. It is the only goroutine that may
// call conn.Write, ensuring serialised access without external locking.
func (c *Client) writer() {
	for {
		select {
		case req := <-c.sendCh:
			// Register the response channel before writing so the reader can
			// route the response even if it arrives before Write returns.
			if req.resp != nil {
				c.mu.Lock()
				c.pending[req.msg.ID] = req.resp
				c.mu.Unlock()
			}

			data, err := json.Marshal(req.msg)
			if err != nil {
				slog.Error("cdp: marshal outgoing message", "method", req.msg.Method, "err", err)
				if req.resp != nil {
					c.mu.Lock()
					delete(c.pending, req.msg.ID)
					c.mu.Unlock()
					req.resp <- &CDPMessage{Error: &CDPError{Code: -1, Message: "marshal error: " + err.Error()}}
				}
				continue
			}

			if err := c.conn.Write(c.ctx, websocket.MessageText, data); err != nil {
				// Connection broken; the reader goroutine will detect this and
				// call shutdown, which closes done and unblocks all Send callers.
				slog.Error("cdp: write message", "method", req.msg.Method, "err", err)
				return
			}

		case <-c.done:
			return
		}
	}
}

// reader reads frames from the WebSocket and dispatches them to the correct
// pending command channel (for responses) or event subscriber channels.
func (c *Client) reader() {
	defer func() {
		// If the connection drops unexpectedly, shut down so all waiting
		// Send calls are unblocked.
		c.closeOnce.Do(func() {
			c.cancel()
			close(c.done)
			c.conn.CloseNow() //nolint:errcheck
		})
	}()

	for {
		_, data, err := c.conn.Read(c.ctx)
		if err != nil {
			return
		}

		var msg CDPMessage
		if err := json.Unmarshal(data, &msg); err != nil {
			slog.Error("cdp: unmarshal incoming message", "err", err)
			continue
		}

		if msg.ID > 0 {
			// Response to a command: route to the waiting Send call.
			c.mu.Lock()
			ch, ok := c.pending[msg.ID]
			if ok {
				delete(c.pending, msg.ID)
			}
			c.mu.Unlock()

			if ok {
				ch <- &msg
			}
		} else if msg.Method != "" {
			// Unsolicited event: broadcast to all subscribers.
			c.mu.RLock()
			subs := c.events[msg.Method]
			listeners := make([]chan *CDPMessage, len(subs))
			copy(listeners, subs)
			c.mu.RUnlock()

			for _, ch := range listeners {
				// Non-blocking: a slow or full subscriber drops the event rather
				// than stalling the dispatch loop for all others.
				select {
				case ch <- &msg:
				default:
				}
			}
		}
	}
}
