package tui

import (
	"fmt"
	"strings"
	"testing"

	"charm.land/bubbles/v2/textarea"
)

func BenchmarkMarkdownViewLargeInsert(b *testing.B) {
	lines := make([]string, 500)
	for i := range lines {
		lines[i] = fmt.Sprintf("Paragraph %d with **bold** and `code` and a [link](https://example.com).", i)
	}
	a := textarea.New()
	a.Prompt, a.ShowLineNumbers = "", false
	a.SetWidth(80)
	a.Focus()
	a.SetValue(strings.Join(lines, "\n"))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		markdownView(a, true)
	}
}
