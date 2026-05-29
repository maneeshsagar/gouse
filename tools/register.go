// Package tools provides a public API for registering custom typed actions
// with the agent's action registry.
package tools

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/maneeshsagar/gouse/internal/actions"
	"github.com/maneeshsagar/gouse/internal/browser"
)

// Option is a functional option for Register.
type Option func(*registerOpts)

type registerOpts struct {
	allowedDomains []string
}

// WithAllowedDomains restricts the tool to calls originating from pages whose
// host matches one of the given domain patterns (exact match or suffix).
// If no domains are specified, the tool is callable from any page.
func WithAllowedDomains(domains ...string) Option {
	return func(o *registerOpts) {
		o.allowedDomains = append(o.allowedDomains, domains...)
	}
}

// Register adds a typed tool to the registry. The JSON schema for P is
// derived via reflection at call time (startup, not the hot path).
//
// Example:
//
//	type SearchParams struct {
//	    Query string `json:"query" desc:"search query"`
//	    MaxResults int `json:"max_results,omitempty" desc:"max results"`
//	}
//	tools.Register(registry, "search", "Search the web",
//	    func(ctx context.Context, p SearchParams, s *browser.BrowserSession, tab *browser.Tab) (actions.ActionResult, error) {
//	        // ...
//	    },
//	)
func Register[P any](
	r *actions.Registry,
	name, description string,
	fn func(ctx context.Context, p P, s *browser.BrowserSession, tab *browser.Tab) (actions.ActionResult, error),
	opts ...Option,
) {
	o := &registerOpts{}
	for _, opt := range opts {
		opt(o)
	}

	schema := actions.SchemaFrom[P]()
	r.Register(name, actions.ToolSchema{
		Name:        name,
		Description: description,
		InputSchema: schema,
	}, func(ctx context.Context, raw json.RawMessage, s *browser.BrowserSession, tab *browser.Tab) (actions.ActionResult, error) {
		var p P
		if err := json.Unmarshal(raw, &p); err != nil {
			return actions.ActionResult{}, err
		}
		if len(o.allowedDomains) > 0 && tab != nil {
			if !domainAllowed(ctx, tab, o.allowedDomains) {
				return actions.ActionResult{
					Error: &DomainNotAllowedError{Name: name, Domains: o.allowedDomains},
				}, &DomainNotAllowedError{Name: name, Domains: o.allowedDomains}
			}
		}
		return fn(ctx, p, s, tab)
	})
}

// DomainNotAllowedError is returned when a tool is called from an
// unauthorised domain.
type DomainNotAllowedError struct {
	Name    string
	Domains []string
}

// Error implements the error interface.
func (e *DomainNotAllowedError) Error() string {
	return "tools: action " + e.Name + " not allowed on this domain (allowed: " +
		strings.Join(e.Domains, ", ") + ")"
}

// domainAllowed evaluates the current page URL against the allowed domain list.
func domainAllowed(ctx context.Context, tab *browser.Tab, allowed []string) bool {
	raw, err := tab.Evaluate(ctx, `window.location.hostname`)
	if err != nil {
		return false
	}
	var host string
	if err := json.Unmarshal(raw, &host); err != nil || host == "" {
		return false
	}
	for _, d := range allowed {
		if host == d || strings.HasSuffix(host, "."+d) {
			return true
		}
	}
	return false
}
