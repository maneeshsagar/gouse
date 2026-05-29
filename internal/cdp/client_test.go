package cdp_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/maneeshsagar/gouse/internal/cdp"
	"go.uber.org/goleak"
)

func TestMain(m *testing.M) {
	goleak.VerifyTestMain(m)
}

// newEchoServer starts a test WebSocket server that echoes CDP commands back
// as successful responses. Optionally, onMsg is called for each received
// message so tests can inject events or inspect traffic.
func newEchoServer(t *testing.T, onMsg func(conn *websocket.Conn, msg cdp.CDPMessage)) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		defer conn.CloseNow()

		ctx := r.Context()
		for {
			_, data, err := conn.Read(ctx)
			if err != nil {
				return
			}
			var msg cdp.CDPMessage
			if err := json.Unmarshal(data, &msg); err != nil {
				return
			}

			if onMsg != nil {
				onMsg(conn, msg)
				continue
			}

			// Default: echo back a successful response.
			if msg.ID > 0 {
				resp := cdp.CDPMessage{
					ID:        msg.ID,
					Result:    json.RawMessage(`{"ok":true}`),
					SessionID: msg.SessionID,
				}
				b, _ := json.Marshal(resp)
				if err := conn.Write(ctx, websocket.MessageText, b); err != nil {
					return
				}
			}
		}
	}))
	return srv
}

func wsURL(srv *httptest.Server) string {
	return "ws" + srv.URL[len("http"):]
}

func TestConnect(t *testing.T) {
	srv := newEchoServer(t, nil)
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	c, err := cdp.Connect(ctx, wsURL(srv))
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	defer c.Close()
}

func TestSend(t *testing.T) {
	srv := newEchoServer(t, nil)
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	c, err := cdp.Connect(ctx, wsURL(srv))
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	defer c.Close()

	result, err := c.Send(ctx, "Target.getTargets", nil)
	if err != nil {
		t.Fatalf("Send: %v", err)
	}
	if string(result) != `{"ok":true}` {
		t.Fatalf("unexpected result: %s", result)
	}
}

func TestSendIDSequencing(t *testing.T) {
	ids := make([]int, 0, 10)

	srv := newEchoServer(t, func(conn *websocket.Conn, msg cdp.CDPMessage) {
		ids = append(ids, msg.ID)
		resp := cdp.CDPMessage{ID: msg.ID, Result: json.RawMessage(`{}`)}
		b, _ := json.Marshal(resp)
		conn.Write(context.Background(), websocket.MessageText, b)
	})
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	c, err := cdp.Connect(ctx, wsURL(srv))
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	defer c.Close()

	for i := 0; i < 5; i++ {
		if _, err := c.Send(ctx, "Test.method", nil); err != nil {
			t.Fatalf("Send %d: %v", i, err)
		}
	}

	// IDs must be strictly increasing.
	for i := 1; i < len(ids); i++ {
		if ids[i] <= ids[i-1] {
			t.Errorf("IDs not strictly increasing: %v", ids)
		}
	}
}

func TestSubscribeEvent(t *testing.T) {
	var serverConn *websocket.Conn

	srv := newEchoServer(t, func(conn *websocket.Conn, msg cdp.CDPMessage) {
		serverConn = conn
		// Echo response for the command.
		resp := cdp.CDPMessage{ID: msg.ID, Result: json.RawMessage(`{}`)}
		b, _ := json.Marshal(resp)
		conn.Write(context.Background(), websocket.MessageText, b)
	})
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	c, err := cdp.Connect(ctx, wsURL(srv))
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	defer c.Close()

	eventCh := make(chan *cdp.CDPMessage, 4)
	unsub := c.Subscribe("Page.loadEventFired", eventCh)
	defer unsub()

	// Trigger something so serverConn is set.
	if _, err := c.Send(ctx, "Page.enable", nil); err != nil {
		t.Fatalf("Send: %v", err)
	}

	// Server emits an event.
	event := cdp.CDPMessage{Method: "Page.loadEventFired", Params: json.RawMessage(`{"frameId":"1"}`)}
	b, _ := json.Marshal(event)
	if err := serverConn.Write(context.Background(), websocket.MessageText, b); err != nil {
		t.Fatalf("server write event: %v", err)
	}

	select {
	case got := <-eventCh:
		if got.Method != "Page.loadEventFired" {
			t.Fatalf("unexpected method: %s", got.Method)
		}
	case <-ctx.Done():
		t.Fatal("timeout waiting for event")
	}
}

func TestUnsubscribe(t *testing.T) {
	srv := newEchoServer(t, nil)
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	c, err := cdp.Connect(ctx, wsURL(srv))
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	defer c.Close()

	eventCh := make(chan *cdp.CDPMessage, 4)
	unsub := c.Subscribe("Page.loadEventFired", eventCh)
	unsub() // immediately unsubscribe

	// Subscribing and unsubscribing must not panic or leak.
}

func TestBatch(t *testing.T) {
	srv := newEchoServer(t, nil)
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	c, err := cdp.Connect(ctx, wsURL(srv))
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	defer c.Close()

	cmds := []cdp.BatchCommand{
		{Method: "Page.enable"},
		{Method: "Network.enable"},
		{Method: "Runtime.enable"},
	}
	results, err := c.Batch(ctx, cmds)
	if err != nil {
		t.Fatalf("Batch: %v", err)
	}
	if len(results) != 3 {
		t.Fatalf("expected 3 results, got %d", len(results))
	}
}

func TestSendConcurrent(t *testing.T) {
	srv := newEchoServer(t, nil)
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	c, err := cdp.Connect(ctx, wsURL(srv))
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	defer c.Close()

	const n = 50
	errs := make(chan error, n)
	for i := 0; i < n; i++ {
		go func(i int) {
			_, err := c.Send(ctx, fmt.Sprintf("Method.%d", i), nil)
			errs <- err
		}(i)
	}
	for i := 0; i < n; i++ {
		if err := <-errs; err != nil {
			t.Errorf("goroutine %d: %v", i, err)
		}
	}
}

func TestClose(t *testing.T) {
	srv := newEchoServer(t, nil)
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	c, err := cdp.Connect(ctx, wsURL(srv))
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}

	c.Close()

	// Subsequent Send must return ErrClosed.
	_, err = c.Send(ctx, "anything", nil)
	if err == nil {
		t.Fatal("expected error after Close, got nil")
	}
}

func TestContextCancellation(t *testing.T) {
	srv := newEchoServer(t, func(conn *websocket.Conn, msg cdp.CDPMessage) {
		// Deliberately never respond — we want the Send to time out.
	})
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	c, err := cdp.Connect(ctx, wsURL(srv))
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	defer c.Close()

	sendCtx, sendCancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer sendCancel()

	_, err = c.Send(sendCtx, "Target.neverResponds", nil)
	if err == nil {
		t.Fatal("expected error from cancelled context, got nil")
	}
}

func TestCDPError(t *testing.T) {
	srv := newEchoServer(t, func(conn *websocket.Conn, msg cdp.CDPMessage) {
		errResp := cdp.CDPMessage{
			ID:    msg.ID,
			Error: &cdp.CDPError{Code: -32601, Message: "Method not found"},
		}
		b, _ := json.Marshal(errResp)
		conn.Write(context.Background(), websocket.MessageText, b)
	})
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	c, err := cdp.Connect(ctx, wsURL(srv))
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	defer c.Close()

	_, err = c.Send(ctx, "Fake.method", nil)
	if err == nil {
		t.Fatal("expected CDP error, got nil")
	}

	var cdpErr *cdp.CDPError
	if ok := isAs(err, &cdpErr); !ok {
		t.Fatalf("expected *cdp.CDPError, got %T: %v", err, err)
	}
	if cdpErr.Code != -32601 {
		t.Fatalf("expected code -32601, got %d", cdpErr.Code)
	}
}

// isAs is a local helper to avoid importing errors in test file directly.
func isAs(err error, target any) bool {
	switch t := target.(type) {
	case **cdp.CDPError:
		if e, ok := err.(*cdp.CDPError); ok {
			*t = e
			return true
		}
	}
	return false
}
