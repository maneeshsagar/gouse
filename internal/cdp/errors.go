// Package cdp implements a Chrome DevTools Protocol client.
package cdp

import "errors"

// ErrClosed is returned when an operation is attempted on a closed client.
var ErrClosed = errors.New("cdp: client closed")

// ErrConnFailed is returned when the WebSocket connection cannot be established.
var ErrConnFailed = errors.New("cdp: connection failed")
