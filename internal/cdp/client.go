package cdp

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"sync/atomic"

	"github.com/coder/websocket"
)

// Client is a Chrome DevTools Protocol client.
//
// A single dedicated goroutine owns all writes to the underlying WebSocket;
// a second goroutine reads and dispatches responses and events. This design
// ensures serialised writes and lock-free read dispatch.
//
// All methods are safe for concurrent use from multiple goroutines.
type Client struct {
	conn      *websocket.Conn
	ctx       context.Context    // cancelled on Close
	cancel    context.CancelFunc // cancels ctx
	sendCh    chan sendReq        // writer goroutine drains this
	pending   map[int]chan *CDPMessage
	events    map[string][]chan *CDPMessage
	mu        sync.RWMutex
	nextID    atomic.Int64
	closeOnce sync.Once
	done      chan struct{} // closed when the client is shut down
	wg        sync.WaitGroup
}

type sendReq struct {
	msg  *CDPMessage
	resp chan *CDPMessage // nil for fire-and-forget
}

// Connect dials the CDP WebSocket URL and starts the internal dispatch
// goroutines. Cancel ctx to abort the connection attempt only; the returned
// client has its own lifetime managed by Close.
func Connect(ctx context.Context, wsURL string) (*Client, error) {
	conn, _, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		return nil, fmt.Errorf("%w: dial %s: %v", ErrConnFailed, wsURL, err)
	}
	conn.SetReadLimit(32 * 1024 * 1024) // 32 MB — large DOM snapshots need room

	cliCtx, cancel := context.WithCancel(context.Background())
	c := &Client{
		conn:    conn,
		ctx:     cliCtx,
		cancel:  cancel,
		sendCh:  make(chan sendReq, 64),
		pending: make(map[int]chan *CDPMessage),
		events:  make(map[string][]chan *CDPMessage),
		done:    make(chan struct{}),
	}

	c.wg.Add(2)
	go func() { defer c.wg.Done(); c.writer() }()
	go func() { defer c.wg.Done(); c.reader() }()

	return c, nil
}

// Send sends a CDP command and blocks until the browser responds or ctx is
// cancelled. The command is automatically assigned a unique ID.
func (c *Client) Send(ctx context.Context, method string, params any) (json.RawMessage, error) {
	raw, err := marshalParams(params)
	if err != nil {
		return nil, err
	}
	return c.send(ctx, "", method, raw)
}

// SendToSession sends a CDP command scoped to the given session (tab).
func (c *Client) SendToSession(ctx context.Context, sessionID, method string, params any) (json.RawMessage, error) {
	raw, err := marshalParams(params)
	if err != nil {
		return nil, err
	}
	return c.send(ctx, sessionID, method, raw)
}

func (c *Client) send(ctx context.Context, sessionID, method string, raw json.RawMessage) (json.RawMessage, error) {
	id := int(c.nextID.Add(1))
	msg := &CDPMessage{
		ID:        id,
		Method:    method,
		Params:    raw,
		SessionID: sessionID,
	}
	respCh := make(chan *CDPMessage, 1)

	select {
	case c.sendCh <- sendReq{msg: msg, resp: respCh}:
	case <-c.done:
		return nil, ErrClosed
	case <-ctx.Done():
		return nil, ctx.Err()
	}

	select {
	case resp := <-respCh:
		if resp.Error != nil {
			return nil, resp.Error
		}
		return resp.Result, nil
	case <-c.done:
		return nil, ErrClosed
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// Subscribe registers ch to receive CDP events with the given method name.
// ch should be buffered; slow consumers receive a non-blocking send that
// drops the event rather than blocking the dispatch loop.
// The returned function unsubscribes ch.
func (c *Client) Subscribe(method string, ch chan *CDPMessage) func() {
	c.mu.Lock()
	c.events[method] = append(c.events[method], ch)
	c.mu.Unlock()

	return func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		subs := c.events[method]
		for i, s := range subs {
			if s == ch {
				c.events[method] = append(subs[:i], subs[i+1:]...)
				return
			}
		}
	}
}

// Batch sends multiple CDP commands and waits for all responses. Commands are
// dispatched without waiting for individual responses, minimising round-trips.
// Results are returned in the same order as commands.
func (c *Client) Batch(ctx context.Context, commands []BatchCommand) ([]json.RawMessage, error) {
	respChs := make([]chan *CDPMessage, len(commands))

	// Queue all commands before waiting for any response.
	for i, cmd := range commands {
		raw, err := marshalParams(cmd.Params)
		if err != nil {
			return nil, fmt.Errorf("cdp: batch command %d (%s): %w", i, cmd.Method, err)
		}
		id := int(c.nextID.Add(1))
		msg := &CDPMessage{
			ID:        id,
			Method:    cmd.Method,
			Params:    raw,
			SessionID: cmd.SessionID,
		}
		respCh := make(chan *CDPMessage, 1)
		respChs[i] = respCh

		select {
		case c.sendCh <- sendReq{msg: msg, resp: respCh}:
		case <-c.done:
			return nil, ErrClosed
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}

	// Collect all responses.
	results := make([]json.RawMessage, len(commands))
	for i, respCh := range respChs {
		select {
		case resp := <-respCh:
			if resp.Error != nil {
				return nil, fmt.Errorf("cdp: batch command %d (%s): %w", i, commands[i].Method, resp.Error)
			}
			results[i] = resp.Result
		case <-c.done:
			return nil, ErrClosed
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}

	return results, nil
}

// Close shuts down the client, closes the WebSocket connection, and waits for
// all internal goroutines to exit. Safe to call multiple times.
func (c *Client) Close() error {
	var connErr error
	c.closeOnce.Do(func() {
		c.cancel()
		close(c.done)
		connErr = c.conn.CloseNow()
	})
	c.wg.Wait()
	return connErr
}

func marshalParams(params any) (json.RawMessage, error) {
	if params == nil {
		return nil, nil
	}
	if raw, ok := params.(json.RawMessage); ok {
		return raw, nil
	}
	b, err := json.Marshal(params)
	if err != nil {
		return nil, fmt.Errorf("cdp: marshal params: %w", err)
	}
	return b, nil
}
