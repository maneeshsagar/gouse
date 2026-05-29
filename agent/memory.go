// Package agent implements the main agent loop that drives a browser with an LLM.
package agent

import (
	"strings"
)

// Memory is a fixed-capacity ring buffer of step summaries. It keeps the last
// N step results in the prompt without growing unboundedly.
type Memory struct {
	buf  []string
	head int // next write position
	size int // number of entries currently stored
	cap  int // maximum capacity
}

// NewMemory creates a Memory with the given capacity. Capacity must be > 0.
func NewMemory(capacity int) *Memory {
	if capacity <= 0 {
		capacity = 10
	}
	return &Memory{
		buf: make([]string, capacity),
		cap: capacity,
	}
}

// Add appends a step summary, overwriting the oldest entry when full.
func (m *Memory) Add(summary string) {
	m.buf[m.head] = summary
	m.head = (m.head + 1) % m.cap
	if m.size < m.cap {
		m.size++
	}
}

// Entries returns the stored summaries in chronological order (oldest first).
func (m *Memory) Entries() []string {
	if m.size == 0 {
		return nil
	}
	out := make([]string, m.size)
	start := (m.head - m.size + m.cap) % m.cap
	for i := range m.size {
		out[i] = m.buf[(start+i)%m.cap]
	}
	return out
}

// Summarize returns a multi-line bullet list of recent step summaries.
func (m *Memory) Summarize() string {
	entries := m.Entries()
	if len(entries) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("Recent steps:\n")
	for _, e := range entries {
		b.WriteString("• ")
		b.WriteString(e)
		b.WriteByte('\n')
	}
	return b.String()
}

// Len returns the number of entries currently stored.
func (m *Memory) Len() int { return m.size }
