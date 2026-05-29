// Package dom extracts interactive elements from a browser page and serialises
// them into a compact representation for LLM consumption.
package dom

// Element represents a single interactive element on the page.
// The Index field is stable within a snapshot; it is used by the LLM to
// reference an element in an action (e.g. "click element 12").
type Element struct {
	// Index is the element's position in the snapshot slice.
	Index int
	// Tag is the lowercase HTML tag name (e.g. "button", "input").
	Tag string
	// Role is the ARIA role if set (e.g. "button", "link", "textbox").
	Role string
	// Text is the element's visible text or value, trimmed and capped at 120 chars.
	Text string
	// Selector is a unique CSS selector that identifies this element.
	Selector string
	// X, Y are the element's top-left corner coordinates in viewport pixels.
	X, Y int
	// W, H are the element's width and height in viewport pixels.
	W, H int
	// Clickable is true when the element responds to click events.
	Clickable bool
	// Editable is true when the element accepts text input.
	Editable bool
	// InViewport is true when the element is within the visible viewport.
	InViewport bool
	// Placeholder is the input placeholder text, if any.
	Placeholder string
	// Href is the link URL for anchor elements.
	Href string
	// Value is the current value for input/select elements.
	Value string
}
