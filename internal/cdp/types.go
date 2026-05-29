package cdp

import (
	"encoding/json"
	"fmt"
)

// CDPMessage is a raw Chrome DevTools Protocol message. It is used for both
// commands (client→browser) and responses/events (browser→client).
type CDPMessage struct {
	ID        int             `json:"id,omitempty"`
	Method    string          `json:"method,omitempty"`
	Params    json.RawMessage `json:"params,omitempty"`
	Result    json.RawMessage `json:"result,omitempty"`
	Error     *CDPError       `json:"error,omitempty"`
	SessionID string          `json:"sessionId,omitempty"`
}

// CDPError is a typed CDP protocol error returned by the browser.
// It implements the error interface and is compatible with errors.As.
type CDPError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// Error implements the error interface.
func (e *CDPError) Error() string {
	return fmt.Sprintf("CDP %d: %s", e.Code, e.Message)
}

// BatchCommand is a single command in a Batch call.
type BatchCommand struct {
	// Method is the CDP method name (e.g. "Runtime.evaluate").
	Method string
	// Params is the command parameters; may be any JSON-serialisable value.
	Params any
	// SessionID scopes the command to a specific tab/session. Empty means the
	// browser-level session.
	SessionID string
}

// Common CDP method name constants used throughout the library.
const (
	MethodTargetGetTargets     = "Target.getTargets"
	MethodTargetCreateTarget   = "Target.createTarget"
	MethodTargetAttachToTarget = "Target.attachToTarget"
	MethodTargetCloseTarget    = "Target.closeTarget"

	MethodPageEnable          = "Page.enable"
	MethodPageNavigate        = "Page.navigate"
	MethodPageReload          = "Page.reload"
	MethodPageLoadEventFired  = "Page.loadEventFired"
	MethodPageLifecycleEvent  = "Page.lifecycleEvent"
	MethodPageCaptureScreenshot = "Page.captureScreenshot"

	MethodNetworkEnable = "Network.enable"

	MethodRuntimeEnable   = "Runtime.enable"
	MethodRuntimeEvaluate = "Runtime.evaluate"

	MethodDOMGetDocument      = "DOM.getDocument"
	MethodDOMGetOuterHTML     = "DOM.getOuterHTML"
	MethodDOMQuerySelector    = "DOM.querySelector"
	MethodDOMSetFileInputFiles = "DOM.setFileInputFiles"
)
