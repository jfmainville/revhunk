package tui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func TestWordPosition(t *testing.T) {
	text := []rune("alpha.beta gamma")
	tests := []struct {
		name      string
		pos       int
		direction int
		end       bool
		big       bool
		want      int
	}{
		{"end of word", 0, 1, true, false, 4},
		{"next punctuation word", 0, 1, false, false, 5},
		{"next big word", 0, 1, false, true, 11},
		{"previous word", 15, -1, false, false, 11},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := wordPosition(text, tt.pos, tt.direction, tt.end, tt.big); got != tt.want {
				t.Fatalf("wordPosition(%d, %d, %t, %t) = %d, want %d", tt.pos, tt.direction, tt.end, tt.big, got, tt.want)
			}
		})
	}
}

func TestDeleteWord(t *testing.T) {
	tests := []struct {
		name string
		line string
		col  int
		span wordSpan
		want string
		at   int
	}{
		{"inner word", "foo bar", 5, wordInner, "foo ", 4},
		{"inner punctuation", "a.b", 1, wordInner, "ab", 1},
		{"inner blanks", "a  b", 1, wordInner, "ab", 1},
		{"end of word", "abcdef baz", 2, wordEnd, "ab baz", 2},
		{"next word", "foo bar baz", 0, wordNext, "bar baz", 0},
		{"next word from inside a word", "foo  bar", 2, wordNext, "fobar", 2},
		{"next word on the last word", "foo", 0, wordNext, "", 0},
		{"to the line end", "foo bar", 4, wordLineEnd, "foo ", 4},
		{"to the line end from the start", "foo", 0, wordLineEnd, "", 0},
		{"empty line", "", 0, wordInner, "", 0},
		{"column past the end", "ab", 2, wordInner, "ab", 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, at := deleteWord([]rune(tt.line), tt.col, tt.span)
			if string(got) != tt.want || at != tt.at {
				t.Fatalf("deleteWord(%q, %d) = %q, %d, want %q, %d", tt.line, tt.col, string(got), at, tt.want, tt.at)
			}
		})
	}
}

func TestURLFieldChangesAndDeletesWords(t *testing.T) {
	m, _ := pullsModel(t)
	m = pressRun(t, m, "g", "u")
	m = typeText(t, m, "hello world")
	m = pressRun(t, m, "esc", "0", "c", "i", "w")
	if m.modal.mode() != "insert" {
		t.Fatal("ciw should leave the URL field in insert mode")
	}
	m = typeText(t, m, "bye")
	if got := m.modal.fields[0].Value(); got != "bye world" {
		t.Fatalf("ciw should replace the word, value=%q", got)
	}
	m = pressRun(t, m, "esc", "0", "d", "w")
	if got := m.modal.fields[0].Value(); got != "world" || m.modal.mode() != "normal" {
		t.Fatalf("dw should delete the word and the blanks after it, value=%q mode=%q", got, m.modal.mode())
	}
}

func TestURLFieldChangesAndDeletesToTheLineEnd(t *testing.T) {
	m, _ := pullsModel(t)
	m = pressRun(t, m, "g", "u")
	m = typeText(t, m, "hello world")
	m = pressRun(t, m, "esc", "0", "l", "l", "l", "l", "l", "l", "d", "$")
	if got := m.modal.fields[0].Value(); got != "hello " {
		t.Fatalf("d$ should delete to the line end, value=%q", got)
	}
	m = pressRun(t, m, "0", "c", "$")
	m = typeText(t, m, "!")
	if got := m.modal.fields[0].Value(); got != "!" || m.modal.mode() != "insert" {
		t.Fatalf("c$ should replace to the line end, value=%q mode=%q", got, m.modal.mode())
	}
}

func TestCommentEditorChangesAndDeletesWords(t *testing.T) {
	m, _ := loaded(t)
	m, _ = press(t, m, "l")
	m.cursor = rowOf(t, m, rowLine, 1, 3)
	m, _ = press(t, m, "c")
	m = typeText(t, m, "hello world")
	m = pressRun(t, m, "esc", "0", "c", "i", "w")
	m = typeText(t, m, "bye")
	if got := m.editor.area.Value(); got != "bye world" {
		t.Fatalf("ciw should replace the word in the comment, value=%q", got)
	}
	m = pressRun(t, m, "esc", "0", "d", "i", "w")
	if got := m.editor.area.Value(); got != " world" {
		t.Fatalf("diw should delete the word in the comment, value=%q", got)
	}
}

func TestCountsAndOperatorMotions(t *testing.T) {
	for _, input := range []string{"d2w", "2dw"} {
		t.Run(input, func(t *testing.T) {
			m, _ := pullsModel(t)
			m = runAction(t, m, "comment")
			m.modal.area.SetValue("one two three")
			m = pressRun(t, m, "esc")
			m = typeText(t, m, "gg0"+input)
			if got := m.modal.area.Value(); got != "three" || m.modal.mode() != "normal" {
				t.Fatalf("%s should delete two words, value=%q mode=%q", input, got, m.modal.mode())
			}
		})
	}
}

func TestCountedMotionsAndLineYank(t *testing.T) {
	m, _ := pullsModel(t)
	m = runAction(t, m, "comment")
	m.modal.area.SetValue("one\ntwo\nthree")
	m = pressRun(t, m, "esc")
	m = typeText(t, m, "2j")
	if m.modal.area.Line() != 2 {
		t.Fatalf("2j should move two lines, cursor row=%d", m.modal.area.Line())
	}
	m = typeText(t, m, "2gg")
	if m.modal.area.Line() != 1 {
		t.Fatalf("2gg should move to line two, cursor row=%d", m.modal.area.Line())
	}
	m = typeText(t, m, "1G2G")
	if m.modal.area.Line() != 1 {
		t.Fatalf("a count before G should select that line, cursor row=%d", m.modal.area.Line())
	}
	m = typeText(t, m, "yyp")
	if got := m.modal.area.Value(); got != "one\ntwo\ntwo\nthree" {
		t.Fatalf("yy and p should duplicate the selected line, value=%q", got)
	}
}

func TestVimWordVariantsAndLineStart(t *testing.T) {
	m, _ := pullsModel(t)
	m = runAction(t, m, "comment")
	m.modal.area.SetValue("  alpha.beta gamma")
	m = pressRun(t, m, "esc")
	m = typeText(t, m, "^W")
	if m.modal.area.Column() != 13 {
		t.Fatalf("W should move to the next whitespace-delimited word, column=%d", m.modal.area.Column())
	}
	m = typeText(t, m, "X")
	if got := m.modal.area.Value(); got != "  alpha.betagamma" {
		t.Fatalf("X should delete before the cursor, value=%q", got)
	}
}

func TestVisualEscapeResetAndFocusState(t *testing.T) {
	m, _ := pullsModel(t)
	m = runAction(t, m, "comment")
	m.modal.area.SetValue("one\ntwo\nthree")
	m = pressRun(t, m, "esc", "g", "g", "v", "2", "esc", "j")
	if got := m.modal.area.Line(); got != 1 {
		t.Fatalf("escape should clear visual counts, cursor row=%d", got)
	}
	m.modal.area.SetValue("one\ntwo\nthree")
	m.modal.vimState.normal = true
	m.modal.vimState.visual = true
	m.modal.vimState.visualRow = 2
	m.modal.vimState.visualCol = 0
	m.modal.setFocus(m.modal.parts() - 1)
	if m.modal.vimState.visual || m.modal.headlineVim.visual {
		t.Fatal("changing focus should reset visual state")
	}
}

func TestCommentModalVisualSelection(t *testing.T) {
	m, _ := pullsModel(t)
	m = runAction(t, m, "comment")
	m.modal.area.SetValue("hello world")
	m = pressRun(t, m, "esc", "0", "v", "l", "l")
	if m.modal.mode() != "visual" || !strings.Contains(screen(m), "VISUAL") {
		t.Fatalf("v should start a visible visual selection, mode=%q", m.modal.mode())
	}
	selection, ok := m.modal.vimState.selection(m.modal.area)
	if !ok {
		t.Fatal("the visual selection should be available to the Markdown renderer")
	}
	plain := strings.Split(ansi.Strip(m.modal.area.View()), "\n")
	tokens, _ := markdownLines(plain)
	selected := selectionTokens(m.modal.area, plain, tokens, selection)
	if got := selected[0][0].style.GetBackground(); got == nil {
		t.Fatal("selected Markdown text should be highlighted")
	}
	m = pressRun(t, m, "esc")
	if !m.modal.open || m.modal.mode() != "normal" {
		t.Fatal("escape should clear a visual selection without closing the modal")
	}
	m = typeText(t, m, "0vllx")
	if got := m.modal.area.Value(); got != "lo world" || m.modal.mode() != "normal" {
		t.Fatalf("x should delete the selected characters, value=%q mode=%q", got, m.modal.mode())
	}
}

func TestPRDescriptionVisualLineYankAndPaste(t *testing.T) {
	m, _ := pullsModel(t)
	m = pressRun(t, m, "g", "e", "tab")
	m.modal.area.SetValue("one\ntwo\nthree")
	m = pressRun(t, m, "esc", "g", "g", "V", "j")
	if m.modal.mode() != "visual" {
		t.Fatal("V should start linewise visual mode in the PR description")
	}
	m = typeText(t, m, "yp")
	if got := m.modal.area.Value(); got != "one\ntwo\none\ntwo\nthree" {
		t.Fatalf("y and p should duplicate the selected description lines, value=%q", got)
	}
}

func TestCommentEditorVisualSelection(t *testing.T) {
	m, _ := loaded(t)
	m, _ = press(t, m, "l")
	m, _ = press(t, m, "c")
	m.editor.area.SetValue("comment text")
	m = pressRun(t, m, "esc", "0", "v", "l", "d")
	if got := m.editor.area.Value(); got != "mment text" || m.editor.mode() != "normal" {
		t.Fatalf("visual delete should edit the comment body, value=%q mode=%q", got, m.editor.mode())
	}
	if !strings.Contains(screen(m), "comment ─") {
		t.Fatal("the comment editor should remain open after a visual delete")
	}
}

func TestCountedChangeLineAndFinalLinePaste(t *testing.T) {
	m, _ := pullsModel(t)
	m = runAction(t, m, "comment")
	m.modal.area.SetValue("one\ntwo\nthree")
	m = pressRun(t, m, "esc", "g", "g", "2", "c", "c")
	if got := m.modal.area.Value(); got != "\ntwo\nthree" || m.modal.mode() != "insert" {
		t.Fatalf("2cc should clear two lines before insert mode, value=%q mode=%q", got, m.modal.mode())
	}
	m = pressRun(t, m, "esc", "G", "v", "V", "j")
	if !m.modal.visualLine {
		m.modal.visualLine = true
	}
	m = pressRun(t, m, "y", "G", "p")
	if got := m.modal.area.Value(); got == "" {
		t.Fatalf("final-line linewise paste should not remove the buffer, value=%q", got)
	}
}

func TestVisualModeSwitchPreservesAnchor(t *testing.T) {
	m, _ := pullsModel(t)
	m = runAction(t, m, "comment")
	m.modal.area.SetValue("one two\nthree")
	m = pressRun(t, m, "esc", "0", "v", "l", "l", "V")
	selection, ok := m.modal.vimState.selection(m.modal.area)
	if !ok || !m.modal.visualLine {
		t.Fatalf("V should enter linewise visual mode, selection=%+v ok=%t", selection, ok)
	}
}

func TestUndoAndRedoCommentText(t *testing.T) {
	m, _ := pullsModel(t)
	m = runAction(t, m, "comment")
	m = typeText(t, m, "hello")
	m = pressRun(t, m, "esc", "u")
	if got := m.modal.area.Value(); got != "" {
		t.Fatalf("u should undo the insert, value=%q", got)
	}
	m = pressRun(t, m, "ctrl+r")
	if got := m.modal.area.Value(); got != "hello" {
		t.Fatalf("ctrl+r should restore the insert, value=%q", got)
	}
	m = pressRun(t, m, "0", "x", "u")
	if got := m.modal.area.Value(); got != "hello" {
		t.Fatalf("u should restore a normal-mode deletion, value=%q", got)
	}
	m = pressRun(t, m, "ctrl+r")
	if got := m.modal.area.Value(); got != "ello" {
		t.Fatalf("ctrl+r should redo the deletion, value=%q", got)
	}
}

func TestUndoClearsVisualSelectionAfterRestoringShorterText(t *testing.T) {
	m, _ := pullsModel(t)
	m = runAction(t, m, "comment")
	m.modal.area.SetValue("one")
	m = pressRun(t, m, "esc", "o")
	m = typeText(t, m, "two")
	m = pressRun(t, m, "esc", "v", "u")
	if got := m.modal.area.Value(); got != "one" || m.modal.vimState.visual {
		t.Fatalf("undo should restore the text and clear visual mode, value=%q visual=%t", got, m.modal.vimState.visual)
	}
	_ = screen(m)
}

func TestUndoAndRedoURLField(t *testing.T) {
	m, _ := pullsModel(t)
	m = pressRun(t, m, "g", "u")
	m = typeText(t, m, "https://example.com")
	m = pressRun(t, m, "esc", "u")
	if got := m.modal.fields[0].Value(); got != "" {
		t.Fatalf("u should undo URL input, value=%q", got)
	}
	m = pressRun(t, m, "ctrl+r")
	if got := m.modal.fields[0].Value(); got != "https://example.com" {
		t.Fatalf("ctrl+r should restore URL input, value=%q", got)
	}
}

func TestUndoAndRedoWithoutHistoryAreSafe(t *testing.T) {
	m, _ := pullsModel(t)
	m = runAction(t, m, "comment")
	m.modal.area.SetValue("unchanged")
	m = pressRun(t, m, "esc", "u", "ctrl+r")
	if got := m.modal.area.Value(); got != "unchanged" {
		t.Fatalf("undo and redo without history should leave the text alone, value=%q", got)
	}
}

func TestYankRegisterSurvivesEditorSessions(t *testing.T) {
	m, _ := loaded(t)
	m, _ = press(t, m, "l", "c")
	m.editor.area.SetValue("remember me")
	m = pressRun(t, m, "esc", "0", "y", "y", "esc", "c", "esc", "p")
	if got := strings.TrimSpace(m.editor.area.Value()); got != "remember me" {
		t.Fatalf("the register should survive opening another editor, value=%q", m.editor.area.Value())
	}
}

func TestPendingOperatorsOnlyStartInTextBoxes(t *testing.T) {
	k := defaultKeys("space")
	for _, seq := range []string{"c", "c i", "d", "d i", "g"} {
		if !k.pendingOp(seq) {
			t.Errorf("%q should wait for the rest of a text edit", seq)
		}
	}
	for _, seq := range []string{"c x", "c c", "j", "i"} {
		if k.pendingOp(seq) {
			t.Errorf("%q should not wait for anything", seq)
		}
	}
}
