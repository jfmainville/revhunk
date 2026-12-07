package tui

import (
	"slices"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"charm.land/bubbles/v2/textarea"
	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/jfmainville/revhunk/internal/review"
)

type vimState struct {
	normal        bool
	pending       string
	count         int
	operatorCount int
	sequenceCount int
	register      string
	registerLine  bool
	shared        *vimRegister
	undo          []vimSnapshot
	redo          []vimSnapshot
	insertStart   *vimSnapshot
	visual        bool
	visualLine    bool
	visualRow     int
	visualCol     int
}

type vimRegister struct {
	text string
	line bool
}

type vimSnapshot struct {
	text string
	row  int
	col  int
}

type vimSelection struct {
	start    textarea.Position
	end      textarea.Position
	linewise bool
}

func (v vimState) mode() string {
	if v.visual {
		return "visual"
	}
	if v.normal {
		return "normal"
	}
	return "insert"
}

func (v vimState) selection(a textarea.Model) (vimSelection, bool) {
	if !v.visual {
		return vimSelection{}, false
	}
	start := textarea.Position{Row: v.visualRow, Col: v.visualCol}
	end := textarea.Position{Row: a.Line(), Col: a.Column()}
	if end.Row < start.Row || end.Row == start.Row && end.Col < start.Col {
		start, end = end, start
	}
	lines := strings.Split(a.Value(), "\n")
	if v.visualLine {
		start.Col = 0
		end.Col = len([]rune(lines[end.Row]))
	} else if end.Col < len([]rune(lines[end.Row])) {
		end.Col++
	}
	return vimSelection{start: start, end: end, linewise: v.visualLine}, true
}

func (v *vimState) update(a *textarea.Model, msg tea.KeyPressMsg, k keyMap) tea.Cmd {
	before, mode := snapshotArea(a), v.mode()
	key := msg.String()
	if v.normal {
		switch {
		case is(key, k.Undo):
			v.restoreArea(a, &v.undo, &v.redo)
			return nil
		case is(key, k.Redo):
			v.restoreArea(a, &v.redo, &v.undo)
			return nil
		}
		if v.visual {
			v.visualKey(a, key, k)
		} else {
			v.normalKey(a, key, k)
		}
		*a, _ = a.Update(nil)
	} else if is(key, k.NormalMode) {
		v.normal, v.pending = true, ""
	} else {
		cmd := v.insertKey(a, msg, k)
		v.record(before, snapshotArea(a), mode)
		return cmd
	}
	v.record(before, snapshotArea(a), mode)
	return nil
}

func snapshotArea(a *textarea.Model) vimSnapshot {
	return vimSnapshot{text: a.Value(), row: a.Line(), col: a.Column()}
}

func snapshotField(f *textinput.Model) vimSnapshot {
	return vimSnapshot{text: f.Value(), col: f.Position()}
}

func (v *vimState) record(before, after vimSnapshot, mode string) {
	changed := before.text != after.text
	if mode != "insert" && v.mode() == "insert" {
		v.insertStart = &before
		return
	}
	if mode == "insert" && v.mode() != "insert" {
		start := before
		if v.insertStart != nil {
			start = *v.insertStart
		}
		v.insertStart = nil
		if start.text != after.text {
			v.pushUndo(start)
		}
		return
	}
	if mode == "insert" {
		if v.insertStart == nil && changed {
			v.insertStart = &before
		}
		return
	}
	if !changed {
		return
	}
	v.pushUndo(before)
}

func (v *vimState) pushUndo(snapshot vimSnapshot) {
	v.undo = append(v.undo, snapshot)
	v.redo = nil
}

func (v *vimState) restoreArea(a *textarea.Model, from, to *[]vimSnapshot) {
	if len(*from) == 0 {
		return
	}
	current := snapshotArea(a)
	last := len(*from) - 1
	target := (*from)[last]
	*from = (*from)[:last]
	*to = append(*to, current)
	a.SetValue(target.text)
	placeCursor(a, min(target.row, a.LineCount()-1), target.col)
	v.reset()
}

func (v *vimState) restoreField(f *textinput.Model, from, to *[]vimSnapshot) {
	if len(*from) == 0 {
		return
	}
	current := snapshotField(f)
	last := len(*from) - 1
	target := (*from)[last]
	*from = (*from)[:last]
	*to = append(*to, current)
	f.SetValue(target.text)
	f.SetCursor(target.col)
	v.insertStart = nil
}

func (v *vimState) setRegister(text string, line bool) {
	v.register, v.registerLine = text, line
	if v.shared != nil {
		v.shared.text, v.shared.line = text, line
	}
}

func (v vimState) registerValue() (string, bool) {
	if v.shared != nil {
		return v.shared.text, v.shared.line
	}
	return v.register, v.registerLine
}

func (v *vimState) insertKey(a *textarea.Model, msg tea.KeyPressMsg, k keyMap) tea.Cmd {
	key := msg.String()
	if is(key, k.LeaveInsert) && v.pending == key {
		sendKey(a, tea.KeyBackspace, 0)
		v.normal, v.pending = true, ""
		return nil
	}
	v.pending = ""
	if is(key, k.LeaveInsert) {
		v.pending = key
	}
	var cmd tea.Cmd
	*a, cmd = a.Update(msg)
	return cmd
}

func sendKey(a *textarea.Model, code rune, mod tea.KeyMod) {
	*a, _ = a.Update(tea.KeyPressMsg{Code: code, Mod: mod})
}

func (v *vimState) sequence(key string) string {
	if v.pending == "" {
		return key
	}
	seq := v.pending + " " + key
	v.pending = ""
	return seq
}

func (v *vimState) readCount(key string) bool {
	if len(key) != 1 || key[0] < '0' || key[0] > '9' || key == "0" && v.count == 0 {
		return false
	}
	v.count = min(v.count*10+int(key[0]-'0'), 1000)
	return true
}

func (v *vimState) takeCount() int {
	count := max(v.count, 1)
	v.count = 0
	return count
}

func (v *vimState) operatorRepeat(count int) int {
	repeat := max(v.operatorCount, 1) * count
	v.operatorCount = 0
	return repeat
}

func (v *vimState) reset() {
	v.pending = ""
	v.count = 0
	v.operatorCount = 0
	v.sequenceCount = 0
	v.visual = false
	v.visualLine = false
}

func placeCursor(a *textarea.Model, row, col int) {
	a.MoveToBegin()
	for a.Line() < row {
		a.CursorDown()
	}
	a.SetCursorColumn(col)
}

type wordSpan int

const (
	wordInner wordSpan = iota
	wordEnd
	wordNext
	wordLineEnd
)

const (
	classBlank = iota
	classWord
	classPunct
)

func charClass(r rune) int {
	switch {
	case unicode.IsSpace(r):
		return classBlank
	case unicode.IsLetter(r), unicode.IsDigit(r), r == '_':
		return classWord
	}
	return classPunct
}

func deleteWord(line []rune, col int, span wordSpan) ([]rune, int) {
	if col >= len(line) {
		return line, col
	}
	start, end := col, col
	class := charClass(line[col])
	for end < len(line) && charClass(line[end]) == class {
		end++
	}
	switch span {
	case wordInner:
		for start > 0 && charClass(line[start-1]) == class {
			start--
		}
	case wordNext:
		for end < len(line) && charClass(line[end]) == classBlank {
			end++
		}
	}
	if span == wordLineEnd {
		end = len(line)
	}
	return slices.Concat(line[:start], line[end:]), start
}

func (v *vimState) areaWord(a *textarea.Model, span wordSpan, change bool, count int) {
	lines := strings.Split(a.Value(), "\n")
	row, col := a.Line(), a.Column()
	for range count {
		line, next := deleteWord([]rune(lines[row]), col, span)
		if next == col && len(line) == len([]rune(lines[row])) {
			break
		}
		lines[row], col = string(line), next
	}
	a.SetValue(strings.Join(lines, "\n"))
	placeCursor(a, row, col)
	v.normal = !change
}

func (v *vimState) fieldWord(f *textinput.Model, span wordSpan, change bool, count int) {
	line, col := []rune(f.Value()), f.Position()
	for range count {
		line, col = deleteWord(line, col, span)
	}
	f.SetValue(string(line))
	f.SetCursor(col)
	v.normal = !change
}

func (v *vimState) fieldKey(f *textinput.Model, msg tea.KeyPressMsg, k keyMap) tea.Cmd {
	before, mode := snapshotField(f), v.mode()
	key := msg.String()
	if v.normal {
		switch {
		case is(key, k.Undo):
			v.restoreField(f, &v.undo, &v.redo)
			return nil
		case is(key, k.Redo):
			v.restoreField(f, &v.redo, &v.undo)
			return nil
		}
		if !v.readCount(key) {
			v.fieldNormalKey(f, v.sequence(key), k)
		}
		v.record(before, snapshotField(f), mode)
		return nil
	}
	leave := is(key, k.LeaveInsert) && v.pending == key
	v.pending = ""
	if is(key, k.NormalMode) || leave {
		if leave {
			*f, _ = f.Update(tea.KeyPressMsg{Code: tea.KeyBackspace})
		}
		v.normal = true
	} else {
		if is(key, k.LeaveInsert) {
			v.pending = key
		}
		var cmd tea.Cmd
		*f, cmd = f.Update(msg)
		v.record(before, snapshotField(f), mode)
		return cmd
	}
	v.record(before, snapshotField(f), mode)
	return nil
}

func (v *vimState) fieldNormalKey(f *textinput.Model, key string, k keyMap) {
	count := v.takeCount()
	if key == "g g" {
		count *= max(v.sequenceCount, 1)
		v.sequenceCount = 0
	} else if strings.Contains(key, " ") {
		v.sequenceCount = 0
	}
	if key == "c" || key == "d" || key == "y" {
		v.operatorCount = count
	}
	switch {
	case is(key, k.Insert):
		v.normal = false
	case is(key, k.Append):
		f.SetCursor(min(f.Position()+1, len([]rune(f.Value()))))
		v.normal = false
	case is(key, k.InsertStart):
		f.CursorStart()
		v.normal = false
	case is(key, k.AppendEnd):
		f.CursorEnd()
		v.normal = false
	case is(key, k.CharLeft):
		for range count {
			f.SetCursor(f.Position() - 1)
		}
	case is(key, k.CharRight):
		for range count {
			f.SetCursor(min(f.Position()+1, max(len([]rune(f.Value()))-1, 0)))
		}
	case is(key, k.WordNext), is(key, k.BigWordNext), is(key, k.WordPrev), is(key, k.BigWordPrev), is(key, k.WordEnd):
		for range count {
			fieldMoveWord(f, key, k)
		}
	case is(key, k.LineStart):
		f.CursorStart()
	case is(key, k.FirstNonBlank):
		line := []rune(f.Value())
		col := 0
		for col < len(line) && unicode.IsSpace(line[col]) {
			col++
		}
		f.SetCursor(col)
	case is(key, k.LineEnd):
		f.CursorEnd()
	case is(key, k.DeleteUnder):
		for range count {
			*f, _ = f.Update(tea.KeyPressMsg{Code: tea.KeyDelete})
		}
	case is(key, k.DeleteBefore):
		for range count {
			*f, _ = f.Update(tea.KeyPressMsg{Code: tea.KeyBackspace})
		}
	case is(key, k.Ops.InnerChange):
		v.fieldWord(f, wordInner, true, v.operatorRepeat(count))
	case is(key, k.Ops.WordChange):
		v.fieldWord(f, wordEnd, true, v.operatorRepeat(count))
	case is(key, k.Ops.InnerDelete):
		v.fieldWord(f, wordInner, false, v.operatorRepeat(count))
	case is(key, k.Ops.WordDelete):
		v.fieldWord(f, wordNext, false, v.operatorRepeat(count))
	case is(key, k.Ops.ChangeToEnd):
		v.fieldWord(f, wordLineEnd, true, v.operatorRepeat(count))
	case is(key, k.Ops.DeleteToEnd):
		v.fieldWord(f, wordLineEnd, false, v.operatorRepeat(count))
	case is(key, k.Ops.ChangeToStart), is(key, k.Ops.DeleteToStart):
		line, col := []rune(f.Value()), f.Position()
		f.SetValue(string(line[col:]))
		f.SetCursor(0)
		v.normal = is(key, k.Ops.DeleteToStart)
		v.operatorCount = 0
	case is(key, k.Ops.ChangeWordEnd), is(key, k.Ops.DeleteWordEnd):
		v.fieldWord(f, wordEnd, is(key, k.Ops.ChangeWordEnd), v.operatorRepeat(count))
	case is(key, k.Ops.DeleteLine), is(key, k.Ops.ChangeLine):
		v.setRegister(f.Value(), false)
		f.SetValue("")
		f.CursorStart()
		v.normal = is(key, k.Ops.DeleteLine)
		v.operatorCount = 0
	case is(key, k.Ops.YankLine):
		v.setRegister(f.Value(), false)
		v.operatorCount = 0
	case is(key, k.PasteAfter), is(key, k.PasteBefore):
		text, _ := v.registerValue()
		insertFieldText(f, text, is(key, k.PasteBefore))
	case key == "d" || key == "c" || key == "y":
		v.pending = key
	default:
		if k.pendingOp(key) {
			v.pending = key
			if key == "g" {
				v.sequenceCount = count
			}
		}
	}
}

func (v *vimState) normalKey(a *textarea.Model, key string, k keyMap) {
	if v.readCount(key) {
		return
	}
	hasCount := v.count > 0
	count := v.takeCount()
	if key == "c" || key == "d" || key == "y" {
		v.operatorCount = count
	}
	seq := v.sequence(key)
	if is(seq, k.Top) {
		count *= max(v.sequenceCount, 1)
		v.sequenceCount = 0
	} else if seq != key {
		v.sequenceCount = 0
	}
	lines := strings.Split(a.Value(), "\n")
	operatorCount := max(v.operatorCount, 1) * count
	switch {
	case is(seq, k.Top):
		placeCursor(a, max(count-1, 0), 0)
	case is(seq, k.Delete), is(seq, k.Ops.DeleteLine), is(seq, k.Ops.ChangeLine), is(seq, k.Ops.YankLine):
		row := a.Line()
		if is(seq, k.Ops.YankLine) {
			v.setRegister(strings.Join(lines[row:min(row+operatorCount, len(lines))], "\n")+"\n", true)
		} else if is(seq, k.Ops.ChangeLine) {
			end := min(row+operatorCount, len(lines))
			for i := row; i < end; i++ {
				lines[i] = ""
			}
			a.SetValue(strings.Join(lines, "\n"))
			placeCursor(a, row, 0)
			v.normal = false
		} else {
			end := min(row+operatorCount, len(lines))
			v.setRegister(strings.Join(lines[row:end], "\n")+"\n", true)
			lines = append(lines[:row], lines[end:]...)
			if len(lines) == 0 {
				lines = []string{""}
			}
			a.SetValue(strings.Join(lines, "\n"))
			placeCursor(a, min(row, len(lines)-1), 0)
		}
		v.operatorCount = 0
	case is(seq, k.Ops.InnerChange):
		v.areaWord(a, wordInner, true, operatorCount)
		v.operatorCount = 0
	case is(seq, k.Ops.WordChange):
		v.areaWord(a, wordEnd, true, operatorCount)
		v.operatorCount = 0
	case is(seq, k.Ops.InnerDelete):
		v.areaWord(a, wordInner, false, operatorCount)
		v.operatorCount = 0
	case is(seq, k.Ops.WordDelete):
		v.areaWord(a, wordNext, false, operatorCount)
		v.operatorCount = 0
	case is(seq, k.Ops.ChangeToEnd), is(seq, k.Ops.DeleteToEnd):
		v.areaWord(a, wordLineEnd, is(seq, k.Ops.ChangeToEnd), operatorCount)
		v.operatorCount = 0
	case is(seq, k.Ops.ChangeToStart), is(seq, k.Ops.DeleteToStart):
		row, col := a.Line(), a.Column()
		lines[row] = string([]rune(lines[row])[col:])
		a.SetValue(strings.Join(lines, "\n"))
		placeCursor(a, row, 0)
		v.normal = is(seq, k.Ops.DeleteToStart)
		v.operatorCount = 0
	case is(seq, k.Ops.ChangeWordEnd), is(seq, k.Ops.DeleteWordEnd):
		v.areaWord(a, wordEnd, is(seq, k.Ops.ChangeWordEnd), operatorCount)
		v.operatorCount = 0
	case seq != key:
		if k.pendingOp(seq) {
			v.pending = seq
		}
	case is(key, k.Visual), is(key, k.VisualLine):
		v.visual, v.visualLine, v.pending = true, is(key, k.VisualLine), ""
		v.visualRow, v.visualCol = a.Line(), a.Column()
	case is(key, k.Down), is(key, k.Up), is(key, k.CharLeft), is(key, k.CharRight):
		for range count {
			switch {
			case is(key, k.Down):
				a.CursorDown()
			case is(key, k.Up):
				a.CursorUp()
			case is(key, k.CharLeft) && a.Column() > 0:
				sendKey(a, tea.KeyLeft, 0)
			case is(key, k.CharRight) && a.Column() < len([]rune(lines[a.Line()])):
				sendKey(a, tea.KeyRight, 0)
			}
		}
	case is(key, k.Bottom):
		row := len(lines) - 1
		if hasCount {
			row = min(count-1, row)
		}
		placeCursor(a, row, 0)
	case is(key, k.HalfDown):
		for range max(a.Height()/2*count, 1) {
			a.CursorDown()
		}
	case is(key, k.HalfUp):
		for range max(a.Height()/2*count, 1) {
			a.CursorUp()
		}
	case is(key, k.WordNext), is(key, k.WordPrev), is(key, k.WordEnd), is(key, k.BigWordNext), is(key, k.BigWordPrev):
		for range count {
			moveAreaWord(a, key, k)
		}
	case is(key, k.LineStart):
		a.CursorStart()
	case is(key, k.FirstNonBlank):
		line, col := []rune(lines[a.Line()]), 0
		for col < len(line) && unicode.IsSpace(line[col]) {
			col++
		}
		a.SetCursorColumn(col)
	case is(key, k.LineEnd):
		a.CursorEnd()
	case is(key, k.DeleteUnder), is(key, k.DeleteBefore):
		for range count {
			if is(key, k.DeleteUnder) && a.Column() < len([]rune(lines[a.Line()])) {
				sendKey(a, tea.KeyDelete, 0)
			}
			if is(key, k.DeleteBefore) && a.Column() > 0 {
				sendKey(a, tea.KeyBackspace, 0)
			}
		}
	case is(key, k.Insert):
		v.normal = false
	case is(key, k.Append):
		if a.Column() < len([]rune(lines[a.Line()])) {
			sendKey(a, tea.KeyRight, 0)
		}
		v.normal = false
	case is(key, k.InsertStart):
		a.CursorStart()
		v.normal = false
	case is(key, k.AppendEnd):
		a.CursorEnd()
		v.normal = false
	case is(key, k.OpenBelow):
		a.CursorEnd()
		a.InsertRune('\n')
		v.normal = false
	case is(key, k.OpenAbove):
		a.CursorStart()
		a.InsertRune('\n')
		a.CursorUp()
		v.normal = false
	case is(key, k.PasteAfter), is(key, k.PasteBefore):
		text, line := v.registerValue()
		insertAreaTextWithMode(a, text, line, is(key, k.PasteBefore))
	default:
		if k.pendingOp(key) {
			v.pending = key
			if key == "g" {
				v.sequenceCount = count
			}
		}
	}
}

func (v *vimState) visualKey(a *textarea.Model, key string, k keyMap) {
	if v.readCount(key) {
		return
	}
	switch {
	case is(key, k.Visual):
		v.visual, v.visualLine, v.pending = false, false, ""
		return
	case is(key, k.VisualLine):
		v.visualLine = true
		return
	case key == "d", is(key, k.DeleteUnder):
		v.applyVisual(a, false, false)
		return
	case is(key, k.Copy):
		v.applyVisual(a, true, false)
		return
	case is(key, k.Comment):
		v.applyVisual(a, false, true)
		return
	case is(key, k.Cancel):
		v.reset()
		return
	case is(key, k.Insert), is(key, k.Append), is(key, k.InsertStart), is(key, k.AppendEnd):
		v.visual = false
		v.normalKey(a, key, k)
		return
	case k.isPrefix(key), is(key, k.Down), is(key, k.Up), is(key, k.CharLeft), is(key, k.CharRight), is(key, k.HalfDown), is(key, k.HalfUp), is(key, k.Bottom), is(key, k.WordNext), is(key, k.WordPrev), is(key, k.WordEnd), is(key, k.BigWordNext), is(key, k.BigWordPrev), is(key, k.LineStart), is(key, k.FirstNonBlank), is(key, k.LineEnd):
		v.normalKey(a, key, k)
	}
}

func (v *vimState) applyVisual(a *textarea.Model, yank, change bool) {
	selection, ok := v.selection(*a)
	if !ok {
		return
	}
	from, to := selectionOffsets(a.Value(), selection)
	text := []rune(a.Value())
	register := string(text[from:to])
	if selection.linewise {
		if to < len(text) || to == len(text) && strings.HasSuffix(string(text), "\n") {
			register = strings.TrimSuffix(register, "\n") + "\n"
		}
		v.setRegister(register, true)
	} else {
		v.setRegister(register, false)
	}
	if !yank {
		text = slices.Concat(text[:from], text[to:])
		a.SetValue(string(text))
		placeTextOffset(a, text, from)
	}
	v.visual, v.visualLine, v.pending = false, false, ""
	v.count, v.operatorCount, v.sequenceCount = 0, 0, 0
	v.normal = !change
}

func selectionOffsets(value string, selection vimSelection) (int, int) {
	lines := strings.Split(value, "\n")
	offset := func(pos textarea.Position) int {
		n := pos.Col
		for row := 0; row < pos.Row; row++ {
			n += len([]rune(lines[row])) + 1
		}
		return n
	}
	from, to := offset(selection.start), offset(selection.end)
	if selection.linewise && selection.end.Row < len(lines)-1 {
		to++
	}
	return from, to
}

func placeTextOffset(a *textarea.Model, text []rune, offset int) {
	lines := strings.Split(string(text[:offset]), "\n")
	placeCursor(a, len(lines)-1, len([]rune(lines[len(lines)-1])))
}

func fieldMoveWord(f *textinput.Model, key string, k keyMap) {
	line, pos := []rune(f.Value()), f.Position()
	big := is(key, k.BigWordNext) || is(key, k.BigWordPrev)
	direction := 1
	end := is(key, k.WordEnd)
	if is(key, k.WordPrev) || is(key, k.BigWordPrev) {
		direction = -1
	}
	f.SetCursor(wordPosition(line, pos, direction, end, big))
}

func moveAreaWord(a *textarea.Model, key string, k keyMap) {
	if (is(key, k.WordPrev) || is(key, k.BigWordPrev)) && a.Column() == 0 && a.Line() > 0 {
		a.CursorUp()
		a.CursorEnd()
		return
	}
	text := []rune(a.Value())
	pos := 0
	for row, line := range strings.Split(a.Value(), "\n") {
		if row < a.Line() {
			pos += len([]rune(line)) + 1
			continue
		}
		pos += min(a.Column(), len([]rune(line)))
		break
	}
	big := is(key, k.BigWordNext) || is(key, k.BigWordPrev)
	direction := 1
	end := is(key, k.WordEnd)
	if is(key, k.WordPrev) || is(key, k.BigWordPrev) {
		direction = -1
	}
	pos = wordPosition(text, pos, direction, end, big)
	lines := strings.Split(string(text[:pos]), "\n")
	placeCursor(a, len(lines)-1, len([]rune(lines[len(lines)-1])))
}

func wordPosition(text []rune, pos, direction int, end, big bool) int {
	class := func(r rune) int {
		if unicode.IsSpace(r) {
			return classBlank
		}
		if big {
			return classWord
		}
		return charClass(r)
	}
	if direction < 0 {
		pos = min(pos-1, len(text)-1)
		for pos >= 0 && class(text[pos]) == classBlank {
			pos--
		}
		if pos < 0 {
			return 0
		}
		current := class(text[pos])
		for pos > 0 && class(text[pos-1]) == current {
			pos--
		}
		return pos
	}
	if pos >= len(text) {
		return max(len(text)-1, 0)
	}
	if end {
		for pos < len(text) && class(text[pos]) == classBlank {
			pos++
		}
		if pos >= len(text) {
			return max(len(text)-1, 0)
		}
		current := class(text[pos])
		for pos+1 < len(text) && class(text[pos+1]) == current {
			pos++
		}
		return pos
	}
	current := class(text[pos])
	for pos < len(text) && class(text[pos]) == current {
		pos++
	}
	for pos < len(text) && class(text[pos]) == classBlank {
		pos++
	}
	return min(pos, max(len(text)-1, 0))
}

func insertFieldText(f *textinput.Model, text string, before bool) {
	text = strings.TrimSuffix(text, "\n")
	if text == "" {
		return
	}
	line, pos := []rune(f.Value()), f.Position()
	if !before && pos < len(line) {
		pos++
	}
	line = slices.Insert(line, pos, []rune(text)...)
	f.SetValue(string(line))
	f.SetCursor(pos + len([]rune(text)))
}

func insertAreaTextWithMode(a *textarea.Model, text string, linewise, before bool) {
	if text == "" {
		return
	}
	lines := strings.Split(a.Value(), "\n")
	row := a.Line()
	if linewise {
		text = strings.TrimSuffix(text, "\n")
		parts := strings.Split(text, "\n")
		at := row
		if !before {
			at++
		}
		lines = slices.Insert(lines, at, parts...)
		a.SetValue(strings.Join(lines, "\n"))
		placeCursor(a, at, 0)
		return
	}
	line := []rune(lines[row])
	col := a.Column()
	if !before && col < len(line) {
		col++
	}
	insert := []rune(text)
	line = slices.Insert(line, col, insert...)
	lines[row] = string(line)
	a.SetValue(strings.Join(lines, "\n"))
	placeCursor(a, row, col+len(insert))
}

type markdownEntry struct {
	tokens   [][]token
	rendered []string
}

var markdownCache struct {
	sync.Mutex
	entries map[string]markdownEntry
}

func markdownLines(plain []string) ([][]token, []string) {
	text := strings.Join(plain, "\n")
	c := &markdownCache
	c.Lock()
	defer c.Unlock()
	if e, ok := c.entries[text]; ok {
		return e.tokens, e.rendered
	}
	if len(c.entries) >= 4 {
		c.entries = nil
	}
	if c.entries == nil {
		c.entries = map[string]markdownEntry{}
	}
	lines := make([]review.Line, len(plain))
	for i, l := range plain {
		lines[i] = review.Line{Text: l}
	}
	e := markdownEntry{tokens: highlight(markdownLexer, lines), rendered: make([]string, len(plain))}
	for i, tokens := range e.tokens {
		var b strings.Builder
		for _, t := range tokens {
			b.WriteString(t.style.Render(t.text))
		}
		e.rendered[i] = b.String()
	}
	c.entries[text] = e
	return e.tokens, e.rendered
}

func newTextarea() textarea.Model {
	a := textarea.New()
	a.ShowLineNumbers, a.Prompt, a.Placeholder = false, "", "start writing..."
	styles := a.Styles()
	styles.Focused.CursorLine = lipgloss.NewStyle()
	styles.Focused.Placeholder = dimStyle
	styles.Blurred.Placeholder = dimStyle
	a.SetStyles(styles)
	return a
}

func markdownText(a textarea.Model, insert bool, state vimState, active bool) string {
	if active {
		if selection, ok := state.selection(a); ok {
			return markdownView(a, insert, selection)
		}
	}
	return markdownView(a, insert)
}

func selectionTokens(a textarea.Model, plain []string, tokens [][]token, selection vimSelection) [][]token {
	lines := strings.Split(a.Value(), "\n")
	out := make([][]token, len(tokens))
	for y, row := range tokens {
		out[y] = slices.Clone(row)
		pos := a.PositionAt(0, y)
		if pos.Row < selection.start.Row || pos.Row > selection.end.Row {
			continue
		}
		from, to := 0, len([]rune(lines[pos.Row]))
		if pos.Row == selection.start.Row {
			from = selection.start.Col
		}
		if pos.Row == selection.end.Row {
			to = selection.end.Col
		}
		base := pos.Col
		if base >= to || base+len([]rune(plain[y])) <= from {
			continue
		}
		var styled []token
		for _, item := range row {
			runes := []rune(item.text)
			for i := 0; i < len(runes); {
				selected := base+i >= from && base+i < to
				end := i + 1
				for end < len(runes) && (base+end >= from && base+end < to) == selected {
					end++
				}
				style := item.style
				if selected {
					style = style.Background(colorThread).Foreground(colorOnPrimary)
				}
				styled = append(styled, token{text: string(runes[i:end]), style: style})
				i = end
			}
			base += len(runes)
		}
		out[y] = styled
	}
	return out
}

func renderTokenLines(tokens [][]token) []string {
	lines := make([]string, len(tokens))
	for i, row := range tokens {
		var b strings.Builder
		for _, item := range row {
			b.WriteString(item.style.Render(item.text))
		}
		lines[i] = b.String()
	}
	return lines
}

func markdownView(a textarea.Model, insert bool, selections ...vimSelection) string {
	if a.Value() == "" {
		if !insert {
			return a.View()
		}
		a.SetVirtualCursor(false)
		view, cursor := a.View(), a.Cursor()
		if cursor == nil {
			return view
		}
		lines := strings.Split(view, "\n")
		if cursor.Y < 0 || cursor.Y >= len(lines) {
			return view
		}
		line := lines[cursor.Y]
		cell := ansi.Truncate(ansi.Strip(ansi.TruncateLeft(line, cursor.X, "")), 1, "")
		lines[cursor.Y] = ansi.Truncate(line, cursor.X, "") + a.Styles().Focused.Placeholder.Render(mark(cell)) + ansi.TruncateLeft(line, cursor.X+1, "")
		return strings.Join(lines, "\n")
	}
	a.SetVirtualCursor(false)
	cursor := a.Cursor()
	plain := strings.Split(ansi.Strip(a.View()), "\n")
	var tokens [][]token
	var rendered []string
	if insert {
		insertStyle := lipgloss.NewStyle().Foreground(colorForeground)
		tokens, rendered = make([][]token, len(plain)), make([]string, len(plain))
		for i, line := range plain {
			tokens[i] = []token{{text: line, style: insertStyle}}
			rendered[i] = insertStyle.Render(line)
		}
	} else {
		tokens, rendered = markdownLines(plain)
		if len(selections) > 0 {
			tokens = selectionTokens(a, plain, tokens, selections[0])
			rendered = renderTokenLines(tokens)
		}
	}
	out := slices.Clone(rendered)
	if cursor == nil || cursor.Y < 0 || cursor.Y >= len(out) {
		return strings.Join(out, "\n")
	}
	col := cursor.X
	var b strings.Builder
	x := 0
	for _, t := range tokens[cursor.Y] {
		w := ansi.StringWidth(t.text)
		if col < x || col >= x+w {
			b.WriteString(t.style.Render(t.text))
			x += w
			continue
		}
		if before := ansi.Truncate(t.text, col-x, ""); before != "" {
			b.WriteString(t.style.Render(before))
		}
		if insert {
			b.WriteString(t.style.Render(mark(ansi.Truncate(ansi.TruncateLeft(t.text, col-x, ""), 1, ""))))
		} else {
			b.WriteString(t.style.Reverse(true).Render(ansi.Truncate(ansi.TruncateLeft(t.text, col-x, ""), 1, "")))
		}
		if after := ansi.TruncateLeft(t.text, col-x+1, ""); after != "" {
			b.WriteString(t.style.Render(after))
		}
		x += w
	}
	switch {
	case col >= x && insert:
		b.WriteString(strings.Repeat(" ", col-x))
		b.WriteString(mark(" "))
	case col >= x:
		b.WriteString(strings.Repeat(" ", col-x))
		b.WriteString(lipgloss.NewStyle().Reverse(true).Render(" "))
	}
	out[cursor.Y] = b.String()
	return strings.Join(out, "\n")
}

const cursorBase = 0xF0000

func mark(cell string) string {
	r := []rune(cell)
	if len(r) != 1 || r[0] >= 0xFFFE {
		return string(rune(cursorBase + ' '))
	}
	return string(cursorBase + r[0])
}

func barCursor(screen string) (string, *tea.Cursor) {
	i := strings.IndexFunc(screen, func(r rune) bool { return r >= cursorBase && r < cursorBase+0xFFFE })
	if i < 0 {
		return screen, nil
	}
	r, size := utf8.DecodeRuneInString(screen[i:])
	before := screen[:i]
	c := tea.NewCursor(ansi.StringWidth(before[strings.LastIndex(before, "\n")+1:]), strings.Count(before, "\n"))
	c.Shape = tea.CursorBar
	return before + string(r-cursorBase) + screen[i+size:], c
}

func fieldView(f textinput.Model) string {
	view := f.View()
	c := f.Cursor()
	if c == nil {
		return view
	}
	cell := ansi.Truncate(ansi.Strip(ansi.TruncateLeft(view, c.X, "")), 1, "")
	cursor := mark(cell)
	if f.Value() == "" {
		cursor = f.Styles().Focused.Placeholder.Render(cursor)
	}
	return ansi.Truncate(view, c.X, "") + cursor + ansi.TruncateLeft(view, c.X+1, "")
}
