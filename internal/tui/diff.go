package tui

import (
	"fmt"
	"image/color"
	"regexp"
	"strings"

	"charm.land/glamour/v2"
	"charm.land/lipgloss/v2"
	"github.com/alecthomas/chroma/v2"
	"github.com/alecthomas/chroma/v2/lexers"
	"github.com/charmbracelet/x/ansi"

	"github.com/jfmainville/revhunk/internal/review"
)

const (
	gutterWidth = 14
	lineGutter  = 15
)

type token struct {
	text  string
	style lipgloss.Style
}

var markdownLexer = lexers.Get("markdown")

func lexerFor(path string) chroma.Lexer {
	if lexer := lexers.Match(path); lexer != nil {
		return lexer
	}
	return lexers.Fallback
}

func lineTexts(lines []review.Line) []string {
	texts := make([]string, len(lines))
	for i, l := range lines {
		if l.Kind != review.LineHunk {
			texts[i] = strings.ReplaceAll(l.Text, "\t", "    ")
		}
	}
	return texts
}

func plainTokens(lines []review.Line) [][]token {
	out := make([][]token, len(lines))
	for i, t := range lineTexts(lines) {
		out[i] = []token{{text: t, style: lipgloss.NewStyle().Foreground(colorForeground)}}
	}
	return markWords(lines, out)
}

func highlight(lexer chroma.Lexer, lines []review.Line) [][]token {
	it, err := chroma.Coalesce(lexer).Tokenise(nil, strings.Join(lineTexts(lines), "\n")+"\n")
	if err != nil {
		return plainTokens(lines)
	}
	split := chroma.SplitTokensIntoLines(it.Tokens())
	if len(split) < len(lines) {
		return plainTokens(lines)
	}
	out := make([][]token, len(lines))
	for i := range lines {
		for _, t := range split[i] {
			text := strings.TrimSuffix(t.Value, "\n")
			if text == "" {
				continue
			}
			entry := syntax.Get(t.Type)
			style := lipgloss.NewStyle().Foreground(lipgloss.Color(entry.Colour.String()))
			if entry.Italic == chroma.Yes {
				style = style.Italic(true)
			}
			if entry.Bold == chroma.Yes {
				style = style.Bold(true)
			}
			out[i] = append(out[i], token{text: text, style: style})
		}
	}
	return markWords(lines, out)
}

const maxWordPairs = 250_000

var wordPattern = regexp.MustCompile(`[\p{L}\p{N}_]+|\s+|.`)

func markWords(lines []review.Line, tokens [][]token) [][]token {
	for i := 0; i < len(lines); {
		if lines[i].Kind != review.LineRemoved {
			i++
			continue
		}
		removed := i
		for i < len(lines) && lines[i].Kind == review.LineRemoved {
			i++
		}
		added := i
		for i < len(lines) && lines[i].Kind == review.LineAdded {
			i++
		}
		for k := 0; removed+k < added && added+k < i; k++ {
			oldHit, newHit := changedWords(lineText(tokens[removed+k]), lineText(tokens[added+k]))
			if oldHit == nil {
				continue
			}
			tokens[removed+k] = paint(tokens[removed+k], oldHit, lipgloss.NewStyle().Background(colorDelWord))
			tokens[added+k] = paint(tokens[added+k], newHit, lipgloss.NewStyle().Background(colorAddWord))
		}
	}
	return tokens
}

func changedWords(a, b string) ([]bool, []bool) {
	x, y := wordPattern.FindAllStringIndex(a, -1), wordPattern.FindAllStringIndex(b, -1)
	if len(x)*len(y) > maxWordPairs {
		return nil, nil
	}
	same := func(i, j int) bool { return a[x[i][0]:x[i][1]] == b[y[j][0]:y[j][1]] }
	lcs := make([][]int, len(x)+1)
	for i := range lcs {
		lcs[i] = make([]int, len(y)+1)
	}
	for i := len(x) - 1; i >= 0; i-- {
		for j := len(y) - 1; j >= 0; j-- {
			if same(i, j) {
				lcs[i][j] = lcs[i+1][j+1] + 1
			} else {
				lcs[i][j] = max(lcs[i+1][j], lcs[i][j+1])
			}
		}
	}
	oldWords, newWords := make([]bool, len(x)), make([]bool, len(y))
	kept := 0
	for i, j := 0, 0; i < len(x) && j < len(y); {
		switch {
		case same(i, j):
			oldWords[i], newWords[j] = true, true
			kept += len(strings.TrimSpace(a[x[i][0]:x[i][1]]))
			i, j = i+1, j+1
		case lcs[i+1][j] >= lcs[i][j+1]:
			i++
		default:
			j++
		}
	}
	nonSpace := func(s string) int { return len(strings.Join(strings.Fields(s), "")) }
	if kept == 0 || kept*2 < min(nonSpace(a), nonSpace(b)) {
		return nil, nil
	}
	return changedBytes(a, x, oldWords), changedBytes(b, y, newWords)
}

func changedBytes(s string, words [][]int, kept []bool) []bool {
	hit := make([]bool, len(s))
	for k, w := range words {
		changed := !kept[k]
		if strings.TrimSpace(s[w[0]:w[1]]) == "" {
			before, after := k > 0 && !kept[k-1], k < len(words)-1 && !kept[k+1]
			changed = before && after || changed && !before && !after
		}
		if !changed {
			continue
		}
		for i := w[0]; i < w[1]; i++ {
			hit[i] = true
		}
	}
	return hit
}

func paint(tokens []token, hit []bool, mark lipgloss.Style) []token {
	var out []token
	pos := 0
	for _, t := range tokens {
		start := 0
		for j := 1; j <= len(t.text); j++ {
			if j == len(t.text) || hit[pos+j] != hit[pos+start] {
				style := t.style
				if hit[pos+start] {
					style = mark.Inherit(style)
				}
				out = append(out, token{text: t.text[start:j], style: style})
				start = j
			}
		}
		pos += len(t.text)
	}
	return out
}

func fit(s string, width int, bg lipgloss.Style) string {
	s = ansi.Truncate(s, width, "")
	if pad := width - lipgloss.Width(s); pad > 0 {
		s += bg.Render(strings.Repeat(" ", pad))
	}
	return s
}

func number(n int) string {
	if n == 0 {
		return ""
	}
	return fmt.Sprint(n)
}

func wrapTokens(tokens []token, width int) [][]token {
	width = max(width-lineGutter, 1)
	bytes, cells := 0, 0
	for _, t := range tokens {
		bytes += len(t.text)
	}
	if bytes > width {
		for _, t := range tokens {
			cells += ansi.StringWidth(t.text)
		}
	}
	if cells <= width {
		return [][]token{tokens}
	}
	parts := [][]token{nil}
	used := 0
	for _, t := range tokens {
		var b strings.Builder
		for _, c := range t.text {
			w := ansi.StringWidth(string(c))
			if used+w > width && used > 0 {
				if b.Len() > 0 {
					parts[len(parts)-1] = append(parts[len(parts)-1], token{text: b.String(), style: t.style})
					b.Reset()
				}
				parts, used = append(parts, nil), 0
			}
			b.WriteRune(c)
			used += w
		}
		if b.Len() > 0 {
			parts[len(parts)-1] = append(parts[len(parts)-1], token{text: b.String(), style: t.style})
		}
	}
	return parts
}

func renderLine(l review.Line, tokens []token, width, part int, cursor, selected bool) string {
	var bg color.Color
	marker, markerColor := " ", colorDim
	switch l.Kind {
	case review.LineAdded:
		bg, marker, markerColor = colorAddBg, "+", colorAdd
	case review.LineRemoved:
		bg, marker, markerColor = colorDelBg, "-", colorDel
	}
	if selected {
		bg = colorVisual
	}
	if cursor && !selected {
		bg = colorCursorline
	}
	base := lipgloss.NewStyle()
	if bg != nil {
		base = base.Background(bg)
	}
	numStyle := base.Foreground(colorDim)
	bar := base.Render(" ")
	if cursor {
		numStyle = base.Foreground(colorPrimary)
		bar = base.Foreground(colorPrimary).Render("▌")
	}
	oldNumber, newNumber := number(l.Old), number(l.New)
	if part > 0 {
		oldNumber, newNumber, marker = "", "", " "
	}
	var b strings.Builder
	b.WriteString(bar)
	b.WriteString(numStyle.Render(fmt.Sprintf(" %4s %4s ", oldNumber, newNumber)))
	b.WriteString(base.Foreground(markerColor).Render(marker + "  "))
	for _, t := range wrapTokens(tokens, width)[part] {
		b.WriteString(t.style.Inherit(base).Render(t.text))
	}
	return fit(b.String(), width, base)
}

func renderFileHeader(f review.File, commentCount int, viewed, collapsed, cursor bool, width int) string {
	base := lipgloss.NewStyle().Background(colorPrimary).Foreground(colorOnPrimary)
	arrow := iconExpanded
	state := "unseen"
	if collapsed {
		arrow = iconCollapsed
	}
	if viewed {
		state = "viewed"
	}
	bar := base.Render(" ")
	if cursor {
		bar = base.Render("▌")
	}
	left := bar + base.Render(arrow+" "+statusLetter(f.Status)) + base.Bold(true).Render("  "+f.Path)
	badge := ""
	if commentCount > 0 {
		badge = fmt.Sprintf(" %d ", commentCount)
	}
	right := base.Render(fmt.Sprintf("%s+%d -%d   %s ", badge, f.Additions, f.Deletions, state))
	gap := width - lipgloss.Width(left) - lipgloss.Width(right)
	if gap < 1 {
		if commentCount > 0 {
			return fit(left+base.Render(badge), width, base)
		}
		return fit(left, width, base)
	}
	return left + base.Render(strings.Repeat(" ", gap)) + right
}

func renderHunk(text string, width int, cursor bool) string {
	base := lipgloss.NewStyle()
	bar := " "
	if cursor {
		base = base.Background(colorCursorline)
		bar = base.Foreground(colorPrimary).Render("▌")
	}
	return fit(bar+base.Foreground(colorThread).Render(text), width, base)
}

func counts(additions, deletions int, base lipgloss.Style) string {
	return base.Foreground(colorAdd).Render(fmt.Sprintf("+%d ", additions)) + base.Foreground(colorDel).Render(fmt.Sprintf("-%d", deletions))
}

func statusLetter(s review.FileStatus) string {
	switch s {
	case review.StatusAdded:
		return "A"
	case review.StatusRemoved:
		return "D"
	case review.StatusRenamed:
		return "R"
	}
	return "M"
}

func statusStyle(s review.FileStatus) lipgloss.Style {
	switch s {
	case review.StatusAdded:
		return lipgloss.NewStyle().Foreground(colorAdd)
	case review.StatusRemoved:
		return lipgloss.NewStyle().Foreground(colorDel)
	}
	return lipgloss.NewStyle().Foreground(colorPrimary)
}

var suggestionBlock = regexp.MustCompile("(?s)```suggestion[^\n]*\n(.*?)\n?```")

func expandSuggestions(body string, original []string) string {
	return suggestionBlock.ReplaceAllStringFunc(body, func(block string) string {
		suggested := suggestionBlock.FindStringSubmatch(block)[1]
		var b strings.Builder
		b.WriteString("**Suggested change**\n\n```diff\n")
		for _, l := range original {
			b.WriteString("- " + l + "\n")
		}
		if suggested != "" {
			for l := range strings.SplitSeq(suggested, "\n") {
				b.WriteString("+ " + l + "\n")
			}
		}
		b.WriteString("```")
		return b.String()
	})
}

func lineLabel(c review.Comment) string {
	switch {
	case c.FileLevel():
		return "file"
	case c.Start == c.End:
		return fmt.Sprintf("L%d", c.End)
	}
	return fmt.Sprintf("L%d-%d", c.Start, c.End)
}

func renderMarkdown(body string, width int, preserveNewLines bool) []string {
	options := []glamour.TermRendererOption{glamour.WithStyles(markdownConfig), glamour.WithWordWrap(width)}
	if preserveNewLines {
		options = append(options, glamour.WithPreservedNewLines())
	}
	r, err := glamour.NewTermRenderer(options...)
	if err == nil {
		if out, err := r.Render(body); err == nil {
			body = out
		}
	}
	lines := strings.Split(strings.TrimRight(body, "\n "), "\n")
	for len(lines) > 0 && strings.TrimSpace(ansi.Strip(lines[0])) == "" {
		lines = lines[1:]
	}
	return lines
}

func commentWidth(width int) int {
	return width - gutterWidth + 1
}

func kindColor(kind string) color.Color {
	switch kind {
	case "note":
		return colorNote
	case "suggestion":
		return colorAdd
	case "issue":
		return colorIssue
	}
	return colorPrimary
}

func commentBox(kind, right string, lines []string, width int) []string {
	padded := make([]string, len(lines))
	for i, l := range lines {
		padded[i] = " " + l
	}
	indent := strings.Repeat(" ", gutterWidth-2)
	out := strings.Split(box(iconComment+" "+kind, right, padded, commentWidth(width), len(lines)+2, kindColor(kind)), "\n")
	for i, l := range out {
		out[i] = indent + l
	}
	return out
}

func renderComment(c review.Comment, original []string, width int) []string {
	wrap := max(commentWidth(width)-4, 10)
	lines := renderMarkdown(expandSuggestions(c.Body, original), wrap, false)
	reply := iconReply + " agent reply"
	if c.Author != "" {
		reply = iconReply + " reply"
	}
	for _, r := range c.Replies {
		label := reply
		if body, ok := strings.CutPrefix(r, review.YourReply); ok && c.Author == "" {
			label, r = iconReply+" your reply", body
		}
		lines = append(lines, "", lipgloss.NewStyle().Foreground(colorThread).Render(label))
		lines = append(lines, renderMarkdown(r, wrap, false)...)
	}
	return commentBox(c.Kind, lineLabel(c)+" · "+commentState(c), lines, width)
}

func commentState(c review.Comment) string {
	switch {
	case c.Resolved:
		return "resolved"
	case c.Author != "" && !c.Sent:
		return "pending"
	case c.Author != "":
		return "@" + c.Author
	case c.Answered():
		return "replied"
	case c.Sent:
		return "sent"
	}
	return "draft"
}
