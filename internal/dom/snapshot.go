package dom

import (
	"context"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"sync"
	_ "embed"
)

//go:embed extract.js
var extractJS string

// Snapshotter extracts interactive elements from a browser tab.
// It caches the last result keyed by a cheap DOM hash, avoiding a round-trip
// when the page hasn't changed since the previous call.
type Snapshotter struct {
	mu        sync.Mutex
	lastHash  uint64
	lastElems []Element
}

// TabClient is the subset of browser.Tab used by Snapshotter, defined here
// to avoid a circular import. *browser.Tab satisfies this interface.
type TabClient interface {
	Evaluate(ctx context.Context, expr string) (json.RawMessage, error)
}

// Snapshot returns the current set of interactive elements on the page.
// If the DOM hash matches the previous call, the cached slice is returned
// without any CDP round-trip.
func (s *Snapshotter) Snapshot(ctx context.Context, tab TabClient) ([]Element, error) {
	// Step 1: cheap DOM hash via document.documentElement.innerHTML.length
	// combined with a short content sample. One Runtime.evaluate call.
	hashVal, err := domHash(ctx, tab)
	if err != nil {
		return nil, err
	}

	s.mu.Lock()
	if hashVal == s.lastHash && s.lastElems != nil {
		cached := s.lastElems
		s.mu.Unlock()
		return cached, nil
	}
	s.mu.Unlock()

	// Step 2: run extract.js — one Runtime.evaluate for all element data.
	raw, err := tab.Evaluate(ctx, extractJS)
	if err != nil {
		return nil, fmt.Errorf("dom: extract elements: %w", err)
	}

	// raw is a JSON string (the script returns JSON.stringify(...)).
	var jsonStr string
	if err := json.Unmarshal(raw, &jsonStr); err != nil {
		// Fallback: maybe it came back as a raw array.
		jsonStr = string(raw)
	}

	var records []struct {
		Index       int    `json:"index"`
		Tag         string `json:"tag"`
		Role        string `json:"role"`
		Text        string `json:"text"`
		Selector    string `json:"selector"`
		X           int    `json:"x"`
		Y           int    `json:"y"`
		W           int    `json:"w"`
		H           int    `json:"h"`
		Clickable   bool   `json:"clickable"`
		Editable    bool   `json:"editable"`
		InViewport  bool   `json:"inViewport"`
		Placeholder string `json:"placeholder"`
		Href        string `json:"href"`
		Value       string `json:"value"`
	}
	if err := json.Unmarshal([]byte(jsonStr), &records); err != nil {
		return nil, fmt.Errorf("dom: parse elements: %w", err)
	}

	elems := make([]Element, len(records))
	for i, r := range records {
		elems[i] = Element{
			Index:       i,
			Tag:         r.Tag,
			Role:        r.Role,
			Text:        r.Text,
			Selector:    r.Selector,
			X:           r.X,
			Y:           r.Y,
			W:           r.W,
			H:           r.H,
			Clickable:   r.Clickable,
			Editable:    r.Editable,
			InViewport:  r.InViewport,
			Placeholder: r.Placeholder,
			Href:        r.Href,
			Value:       r.Value,
		}
	}

	s.mu.Lock()
	s.lastHash = hashVal
	s.lastElems = elems
	s.mu.Unlock()

	return elems, nil
}

// Invalidate clears the snapshot cache, forcing a fresh extraction on the
// next Snapshot call. Call this after actions that modify the DOM.
func (s *Snapshotter) Invalidate() {
	s.mu.Lock()
	s.lastHash = 0
	s.lastElems = nil
	s.mu.Unlock()
}

// domHash returns a cheap 64-bit hash of the current DOM state.
// It combines the document's innerHTML length with the first 256 characters
// of the body text — fast to compute and sufficient to detect most changes.
func domHash(ctx context.Context, tab TabClient) (uint64, error) {
	raw, err := tab.Evaluate(ctx,
		`(document.documentElement.innerHTML.length + '|' + document.body.innerText.slice(0, 256))`)
	if err != nil {
		return 0, fmt.Errorf("dom: hash DOM: %w", err)
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		s = string(raw)
	}
	h := fnv.New64a()
	h.Write([]byte(s))
	return h.Sum64(), nil
}
