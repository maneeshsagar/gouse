package dom

import (
	"fmt"
	"strings"
)

// ToPromptString serialises a slice of elements into the compact one-line-per-
// element format that is fed to the LLM prompt.
//
// Output format examples:
//
//	[0] <a> "Home" href=/
//	[1] <button> "Sign in" (role=button)
//	[2] <input> placeholder="Search..." (editable)
//	[3] <select> value="US" (editable)
func ToPromptString(elems []Element) string {
	if len(elems) == 0 {
		return "(no interactive elements found)\n"
	}

	// Pre-size: ~80 bytes per element is a reasonable estimate.
	var b strings.Builder
	b.Grow(len(elems) * 80)

	for i := range elems {
		e := &elems[i]
		writeElement(&b, e)
	}
	return b.String()
}

func writeElement(b *strings.Builder, e *Element) {
	fmt.Fprintf(b, "[%d] <%s>", e.Index, e.Tag)

	if e.Text != "" {
		b.WriteString(` "`)
		b.WriteString(e.Text)
		b.WriteByte('"')
	}

	extras := make([]string, 0, 4)
	if e.Role != "" {
		extras = append(extras, "role="+e.Role)
	}
	if e.Editable {
		extras = append(extras, "editable")
	}
	if e.Placeholder != "" {
		extras = append(extras, `placeholder="`+e.Placeholder+`"`)
	}
	if e.Href != "" {
		// Truncate long URLs for prompt efficiency.
		href := e.Href
		if len(href) > 80 {
			href = href[:77] + "..."
		}
		extras = append(extras, "href="+href)
	}
	if e.Value != "" {
		v := e.Value
		if len(v) > 40 {
			v = v[:37] + "..."
		}
		extras = append(extras, `value="`+v+`"`)
	}

	if len(extras) > 0 {
		b.WriteString(" (")
		for i, x := range extras {
			if i > 0 {
				b.WriteString(", ")
			}
			b.WriteString(x)
		}
		b.WriteByte(')')
	}

	b.WriteByte('\n')
}
