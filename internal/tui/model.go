package tui

import (
	"context"
	"fmt"
	"image/color"
	"maps"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/textarea"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/atotto/clipboard"
	"github.com/charmbracelet/x/ansi"

	"github.com/jfmainville/revhunk/internal/harness"
	"github.com/jfmainville/revhunk/internal/review"
)

const paneTop = 2

type focusArea int

const (
	focusCommits focusArea = iota
	focusFiles
	focusDiff
	focusComments
	focusSession
)

type resizeAxis int

const (
	resizeNone resizeAxis = iota
	resizeColumns
	resizeRows
)

var commentKinds = []string{"comment", "note", "issue", "suggestion"}

type rowKind int

const (
	rowFile rowKind = iota
	rowHunk
	rowLine
	rowText
)

type row struct {
	kind   rowKind
	file   int
	line   int
	part   int
	text   string
	editor int
}

type editorState struct {
	vimState
	area   textarea.Model
	target review.Comment
	kind   int
	edit   bool
}

func (e editorState) reply() bool {
	return e.target.ID != "" && !e.edit
}

type parsed struct {
	files  []review.File
	lines  [][]review.Line
	tokens [][][]token
}

type loadedMsg struct {
	generation  uint64
	pruned      int
	commits     []review.Commit
	diff        parsed
	uncommitted parsed
	viewed      map[string]bool
	comments    []review.Comment
	err         error
}

type filesMsg struct {
	commit int
	diff   parsed
	err    error
}

type viewedMsg struct {
	viewed map[string]bool
	err    error
}

type commentsMsg struct {
	comments []review.Comment
	notice   string
	err      error
}

type actionMsg struct {
	notice    string
	clipboard string
	err       error
}

type tickMsg struct{}

type editedMsg struct {
	path string
	err  error
}

type editorCheckMsg struct {
	root, ref, path, rel string
	line                 int
	err                  error
}

type polledMsg struct {
	generation  uint64
	svc         *review.Service
	pruned      int
	commits     []review.Commit
	commit      string
	selection   int
	diff        parsed
	uncommitted parsed
	viewed      map[string]bool
	comments    []review.Comment
	err         error
}

var (
	writeClipboard  = clipboard.WriteAll
	pollEvery       = 2 * time.Second
	reviewPollEvery = 15 * time.Second
)

const maxBackoff = 5

func backoff(every time.Duration, failures int) time.Duration {
	return every << min(failures, maxBackoff)
}

func (m Model) tick() tea.Cmd {
	return tea.Tick(backoff(m.every, m.failures), func(time.Time) tea.Msg { return tickMsg{} })
}

type Model struct {
	svc              *review.Service
	root             string
	base             string
	reviewRef        string
	reviewSessionDir string
	reviewSessions   bool
	commits          []review.Commit
	commit           int
	uncommitted      parsed
	files            []review.File
	lines            [][]review.Line
	tokens           [][][]token
	viewed           map[string]bool
	collapsed        map[string]bool
	comments         []review.Comment
	rendered         map[int][]string
	rows             []row
	cursor           int
	offset           int
	anchor           int
	dragFrom         int
	fileCursor       int
	focus            focusArea
	editing          bool
	editor           editorState
	register         *vimRegister
	prefix           string
	help             bool
	commitInfo       bool
	showList         bool
	searching        bool
	query            string
	matches          []int
	keys             keyMap
	hideTree         bool
	listCursor       int
	pendingID        string
	loading          bool
	err              error
	notice           string
	warning          string
	shown            string
	shownAt          time.Time
	ticking          bool
	baseGeneration   uint64
	spin             int
	width            int
	height           int
	leftPaneWidth    int
	commitPaneHeight int
	resizeAxis       resizeAxis
	resizeOffset     int
	tab              int
	sessions         sessionsState
	host             review.Host
	openReview       func(review.PullRequest) *review.Service
	checkout         func(context.Context, review.PullRequest) error
	diffBranches     func(context.Context) ([]string, error)
	pulls            pullsState
	diff             *Model
	diffGen          int
	pr               review.PullRequest
	modal            modalState
	agent            string
	saveAgent        func(string) error
	every            time.Duration
	failures         int
	blurred          bool
}

func New(svc *review.Service, root, base string) Model {
	return Model{
		svc:            svc,
		tab:            tabSessions,
		root:           root,
		base:           base,
		sessions:       sessionsState{directory: root, input: newTextarea()},
		viewed:         map[string]bool{},
		collapsed:      map[string]bool{},
		rendered:       map[int][]string{},
		anchor:         -1,
		dragFrom:       -1,
		keys:           defaultKeys("space"),
		register:       &vimRegister{},
		focus:          focusFiles,
		loading:        true,
		baseGeneration: 1,
		every:          pollEvery,
		pulls:          pullsState{details: map[string]review.PullRequest{}, markdown: map[string][]string{}},
	}
}

func (m Model) WithReviewTab() Model {
	m.tab = tabAgent
	return m
}

func (m Model) WithLeader(leader string) Model {
	m.keys = defaultKeys(leader)
	return m
}

// WithKeys applies configured key bindings over the current ones, so call it after WithLeader.
func (m Model) WithKeys(keys map[string][]string) (Model, error) {
	err := m.keys.override(keys)
	return m, err
}

func (m Model) Init() tea.Cmd {
	svc, generation := m.svc, m.baseGeneration
	return func() tea.Msg {
		ctx := context.Background()
		msg := loadedMsg{generation: generation}
		if msg.commits, msg.err = svc.Commits(ctx); msg.err != nil {
			return msg
		}
		files, err := svc.Files(ctx, "")
		if msg.err = err; err != nil {
			return msg
		}
		uncommitted, err := svc.UncommittedFiles(ctx)
		if msg.err = err; err != nil {
			return msg
		}
		msg.uncommitted = parsePlain(uncommitted)
		if msg.viewed, msg.err = svc.Viewed(ctx, files); msg.err != nil {
			return msg
		}
		msg.diff = parsePlain(files)
		if msg.pruned, msg.err = svc.PruneComments(ctx, files); msg.err != nil {
			return msg
		}
		msg.comments, msg.err = svc.Comments(ctx)
		return msg
	}
}

type statusTickMsg struct{}

type colorMsg parsed

var (
	statusEvery   = time.Second
	spinEvery     = 100 * time.Millisecond
	statusFor     = 5 * time.Second
	spinnerFrames = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}
)

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmd tea.Cmd
	if _, ok := msg.(statusTickMsg); ok {
		m.spin++
		if icon, text := m.status(); text != "" && icon != "sync" && now().Sub(m.shownAt) >= statusFor {
			m.err, m.pulls.err, m.notice, m.warning = nil, nil, "", ""
		}
		cmd = m.statusTick()
	} else {
		var updated tea.Model
		updated, cmd = m.update(msg)
		m = updated.(Model)
	}
	if _, text := m.status(); text != m.shown {
		m.shown, m.shownAt = text, now()
	}
	if _, ok := msg.(loadedMsg); ok && !m.ticking {
		m.ticking = true
		cmd = tea.Batch(cmd, m.statusTick())
	}
	return m, cmd
}

func (m Model) statusTick() tea.Cmd {
	every := statusEvery
	if icon, _ := m.status(); icon == "sync" || m.tab == tabSessions && (m.sessions.sending || slices.ContainsFunc(m.sessions.list, func(s harness.Session) bool { return s.Running })) {
		every = spinEvery
	}
	return tea.Tick(every, func(time.Time) tea.Msg { return statusTickMsg{} })
}

func (m Model) status() (string, string) {
	list := m.tab == tabPulls && m.pr.Number == 0
	err := m.err
	if list {
		err = m.pulls.err
	}
	switch {
	case err != nil:
		return "error", err.Error()
	case list && m.pulls.loading:
		return "sync", "loading pull requests"
	case !list && m.loading:
		return "sync", "loading the branch"
	case strings.HasSuffix(m.notice, "…"):
		return "sync", strings.TrimSuffix(m.notice, "…")
	case m.warning != "":
		return "warning", m.warning
	case m.notice != "":
		return "info", m.notice
	}
	if session, ok := m.selectedSession(); ok && (m.tab == tabSessions || m.tab == tabAgent && m.reviewRef != "" && session.Ref == m.reviewRef && session.Directory == m.reviewSessionDir) {
		switch {
		case len(m.sessions.permissions) > 0:
			return "warning", "agent blocked: permission required"
		case len(m.sessions.forms) > 0:
			return "warning", "agent waiting for an answer"
		}
	}
	return "", ""
}

func (m Model) statusMessage(room int) string {
	icon, text := m.status()
	if text == "" || room < 3 {
		return ""
	}
	marks := map[string]string{
		"error":   errorStyle.Render(iconError),
		"warning": primaryStyle.Render(iconAlert),
		"info":    lipgloss.NewStyle().Foreground(colorAdd).Render(iconCheck),
		"sync":    primaryStyle.Render(spinnerFrames[m.spin%len(spinnerFrames)]),
	}
	return marks[icon] + " " + lipgloss.NewStyle().Foreground(colorForeground).Render(ansi.Truncate(text, room-2, "…"))
}

func (m Model) update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		if m.sessions.connect != nil {
			m.resizeSessionInput()
		}
		if m.focus == focusSession && !m.sessionPaneVisible() {
			m.focus = focusDiff
			m.leaveSessionInput()
		}
		m.rendered = map[int][]string{}
		if m.editing {
			m.editor.area.SetWidth(m.editorWidth())
		}
		m.relayout()
		if m.diff != nil {
			updated, cmd := m.updateNested(msg)
			return updated, cmd
		}
		return m, nil
	case loadedMsg:
		if msg.generation != 0 && msg.generation != m.baseGeneration {
			return m, nil
		}
		m.loading, m.err = false, msg.err
		if msg.pruned > 0 {
			m.notice = prunedNotice(msg.pruned)
		}
		m.commits, m.uncommitted = msg.commits, msg.uncommitted
		if msg.viewed != nil {
			m.viewed = msg.viewed
		}
		m.comments = msg.comments
		m.setFiles(msg.diff)
		files := m.files
		cmd := tea.Batch(m.tick(), func() tea.Msg { return colorMsg(parsed{}.parse(files)) }, m.startPulls())
		if m.tab == tabSessions && m.sessions.connect != nil {
			cmd = tea.Batch(cmd, m.showSessions())
		}
		return m, cmd
	case colorMsg:
		m.takeTokens(parsed(msg))
		m.rendered = map[int][]string{}
		return m, nil
	case tickMsg:
		if m.blurred || (m.tab == tabPulls && m.pr.Number == 0) {
			return m, m.tick()
		}
		return m, m.poll()
	case polledMsg:
		if msg.generation != 0 && msg.generation != m.baseGeneration {
			return m, m.tick()
		}
		if msg.err != nil {
			m.failures = min(m.failures+1, maxBackoff)
		} else {
			m.failures = 0
			m.applyPoll(msg)
		}
		return m, m.tick()
	case tea.FocusMsg, tea.BlurMsg:
		_, m.blurred = msg.(tea.BlurMsg)
		if m.diff != nil {
			return m.updateNested(msg)
		}
		return m, nil
	case filesMsg:
		if msg.commit != m.commit {
			return m, nil
		}
		m.err = msg.err
		if msg.err == nil {
			m.setFiles(msg.diff)
		}
		for _, c := range m.comments {
			if m.pendingID != "" && c.ID == m.pendingID {
				m.jumpTo(c)
			}
		}
		m.pendingID = ""
	case viewedMsg:
		m.err = msg.err
		if msg.err == nil {
			m.viewed = msg.viewed
			m.relayout()
		}
		return m, nil
	case commentsMsg:
		m.err = msg.err
		if msg.err == nil {
			m.notice = msg.notice
			m.comments = msg.comments
			m.rendered = map[int][]string{}
			m.relayout()
		}
	case pickerMsg:
		m.modal.applyPicker(msg)
		return m, nil
	case diffBranchesMsg:
		m.applyDiffBranches(msg)
		return m, nil
	case sessionsLoadedMsg:
		return m, m.applySessions(msg)
	case sessionDetailsMsg:
		m.applySessionDetails(msg)
		return m, nil
	case sessionMetricsMsg:
		m.applySessionMetrics(msg)
		return m, nil
	case sessionContextsMsg:
		m.applySessionContexts(msg)
		return m, nil
	case sessionTickMsg:
		if uint64(msg) != m.sessions.generation || (m.tab != tabSessions && !(m.tab == tabAgent && m.reviewRef != "")) {
			return m, nil
		}
		return m, tea.Batch(m.loadSessions(), m.sessionsTick())
	case sessionAgentsMsg:
		return m, m.applySubagents(msg)
	case sessionSkillsMsg:
		m.applySessionSkills(msg)
		return m, nil
	case sessionActionMsg:
		return m, m.applySessionAction(msg)
	case worktreeReviewMsg:
		return m.applyWorktreeReview(msg)
	case reviewConnectMsg:
		return m, m.applyReviewConnect(msg)
	case panesMsg:
		return m, m.applyPanes(msg)
	case pullsMsg:
		return m, m.applyPulls(msg)
	case detailMsg:
		return m, m.applyDetail(msg)
	case pullsTickMsg:
		return m, m.pullsTicked()
	case leftMsg:
		return m, m.dropLeft(msg.key)
	case nestedMsg:
		if _, ok := msg.msg.(tickMsg); ok && m.diff != nil && msg.gen == m.diffGen && m.tab != tabPulls {
			return m, nest(m.diff.tick(), m.diffGen)
		}
		if m.diff != nil && msg.gen == m.diffGen {
			return m.updateNested(msg.msg)
		}
	case editorCheckMsg:
		if msg.root != m.root || msg.ref != m.reviewRef {
			return m, nil
		}
		if msg.err != nil {
			m.warning = msg.err.Error()
			return m, nil
		}
		cmd := editorCommand(os.Getenv, msg.path, msg.line)
		cmd.Dir = msg.root
		return m, tea.ExecProcess(cmd, func(err error) tea.Msg { return editedMsg{path: msg.rel, err: err} })
	case editedMsg:
		if m.diff != nil && m.tab == tabPulls {
			return m.updateNested(msg)
		}
		m.err, m.notice = msg.err, "edited "+msg.path
		if msg.err != nil {
			m.notice, m.warning = "", ""
		}
		return m, m.poll()
	case openPRMsg:
		return m, m.openPR(msg)
	case branchesMsg:
		m.applyBranches(msg)
		return m, nil
	case createdMsg:
		return m, m.applyCreated(msg)
	case tea.PasteMsg:
		var cmd tea.Cmd
		switch {
		case (m.tab == tabSessions || m.sessionPaneVisible()) && m.sessions.typing:
			m.sessions.input, cmd = m.sessions.input.Update(msg)
			m.sessions.skillChoice = 0
			cmd = tea.Batch(cmd, m.loadSessionSkills())
		case m.modal.open:
			return m.pasteModal(msg)
		case m.editing:
			before, mode := snapshotArea(&m.editor.area), m.editor.mode()
			m.editor.area, cmd = m.editor.area.Update(msg)
			m.editor.record(before, snapshotArea(&m.editor.area), mode)
			m.fitEditor()
		case m.diff != nil && m.tab == tabPulls:
			return m.updateNested(msg)
		}
		return m, cmd
	case actionMsg:
		m.err, m.notice = msg.err, msg.notice
		if msg.clipboard != "" {
			return m, tea.SetClipboard(msg.clipboard)
		}
	case tea.MouseClickMsg, tea.MouseWheelMsg, tea.MouseMotionMsg, tea.MouseReleaseMsg:
		if c, ok := msg.(tea.MouseClickMsg); ok && c.Button == tea.MouseLeft && c.Y == 0 && m.pr.Number == 0 && !m.help && !m.modal.open && !m.editing && len(m.sessions.choices) == 0 {
			switch tabAt(c.X, tabNames, 1) {
			case tabSessions:
				return m, m.showSessions()
			case tabAgent:
				return m, m.showReview()
			case tabPulls:
				m.leaveSessionInput()
				return m, m.showPulls()
			}
		}
		if m.tab == tabPulls && m.pr.Number == 0 {
			return m.pullsMouse(msg)
		}
		if m.tab == tabSessions {
			return m.sessionsMouse(msg)
		}
		if m.sessionPaneVisible() && !m.modal.open && !m.editing && !m.help {
			switch event := msg.(type) {
			case tea.MouseClickMsg:
				if event.X >= m.reviewWidth() {
					return m.reviewSessionMouse(msg)
				}
				if m.sessions.typing {
					m.leaveSessionInput()
				}
			case tea.MouseWheelMsg:
				if event.X >= m.reviewWidth() {
					return m.reviewSessionMouse(msg)
				}
			}
		}
	}
	switch msg := msg.(type) {
	case tea.MouseClickMsg:
		if msg.Button == tea.MouseLeft && !m.editing && !m.help && !m.commitInfo {
			m.notice, m.warning, m.prefix = "", "", ""
			if m.startResize(msg.X, msg.Y) {
				return m, nil
			}
			return m, m.click(msg.X, msg.Y)
		}
	case tea.MouseMotionMsg:
		if msg.Button == tea.MouseLeft && m.resizeAxis != resizeNone {
			m.resizeAt(msg.X, msg.Y)
			return m, nil
		}
		if msg.Button == tea.MouseLeft && m.dragFrom >= 0 {
			m.drag(msg.Y - paneTop - 1)
		}
	case tea.MouseReleaseMsg:
		m.dragFrom, m.resizeAxis = -1, resizeNone
	case tea.MouseWheelMsg:
		if !m.editing && !m.help && !m.commitInfo {
			step := map[tea.MouseButton]int{tea.MouseWheelDown: 1, tea.MouseWheelUp: -1}[msg.Button]
			return m, m.scroll(msg.X, msg.Y, step)
		}
	case tea.KeyPressMsg:
		m.notice, m.warning = "", ""
		switch {
		case m.modal.open:
			return m.updateModal(msg)
		case m.editing:
			return m.updateEditor(msg)
		case m.searching:
			return m.updateSearch(msg)
		}
		if m.tab == tabSessions && (m.sessions.typing || len(m.sessions.choices) > 0) {
			return m.updateSessions(msg)
		}
		key, d := msg.String(), m.diff
		if m.pr.Number == 0 && !m.help && m.prefix == "" && (d == nil || m.tab != tabPulls || (!d.typing() && !d.help && d.prefix == "")) {
			switch {
			case is(key, m.keys.SessionsTab):
				return m, m.showSessions()
			case is(key, m.keys.AgentTab):
				return m, m.showReview()
			case is(key, m.keys.PullsTab):
				return m, m.showPulls()
			}
		}
		if m.tab == tabPulls && m.pr.Number == 0 {
			return m.updatePullsKey(msg)
		}
		if m.tab == tabSessions && !m.help {
			return m.updateSessions(msg)
		}
		return m.updateKey(msg)
	}
	return m, nil
}

func (p parsed) parse(files []review.File) parsed {
	old := map[string]int{}
	for i, f := range p.files {
		old[f.Path] = i
	}
	next := parsed{files: files, lines: make([][]review.Line, len(files)), tokens: make([][][]token, len(files))}
	var wg sync.WaitGroup
	slots := make(chan struct{}, runtime.GOMAXPROCS(0))
	for i, f := range files {
		if j, ok := old[f.Path]; ok && p.files[j].Patch == f.Patch {
			next.lines[i], next.tokens[i] = p.lines[j], p.tokens[j]
			continue
		}
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			next.lines[i] = review.ParseLines(f.Patch)
			next.tokens[i] = highlight(lexerFor(f.Path), next.lines[i])
		})
	}
	wg.Wait()
	return next
}

func parsePlain(files []review.File) parsed {
	p := parsed{files: files, lines: make([][]review.Line, len(files)), tokens: make([][][]token, len(files))}
	for i, f := range files {
		p.lines[i] = review.ParseLines(f.Patch)
		p.tokens[i] = plainTokens(p.lines[i])
	}
	return p
}

func (m Model) parsed() parsed {
	return parsed{files: m.files, lines: m.lines, tokens: m.tokens}
}

func (m *Model) setFiles(p parsed) {
	m.files, m.lines, m.tokens = p.files, p.lines, p.tokens
	m.cursor, m.offset, m.fileCursor, m.anchor = 0, 0, 0, -1
	m.layout()
}

func (m Model) poll() tea.Cmd {
	svc, sha, selection, prev, generation := m.svc, m.commitSHA(), m.commit, m.parsed(), m.baseGeneration
	return func() tea.Msg {
		ctx := context.Background()
		msg := polledMsg{generation: generation, commit: sha, selection: selection}
		if svc, msg.err = svc.SyncBranch(ctx); msg.err != nil {
			return msg
		}
		msg.svc = svc
		if msg.commits, msg.err = svc.Commits(ctx); msg.err != nil {
			return msg
		}
		uncommitted, err := svc.UncommittedFiles(ctx)
		if msg.err = err; err != nil {
			return msg
		}
		msg.uncommitted = prev.parse(uncommitted)
		var all []review.File
		if selection == -1 {
			msg.diff = msg.uncommitted
			all, msg.err = svc.Files(ctx, "")
			if msg.err != nil {
				return msg
			}
			if len(msg.uncommitted.files) == 0 {
				msg.diff = prev.parse(all)
			}
		} else {
			var files []review.File
			if files, msg.err = svc.Files(ctx, sha); msg.err != nil {
				return msg
			}
			msg.diff, all = prev.parse(files), files
			if sha != "" {
				if all, msg.err = svc.Files(ctx, ""); msg.err != nil {
					return msg
				}
			}
		}
		if msg.viewed, msg.err = svc.Viewed(ctx, all); msg.err != nil {
			return msg
		}
		if msg.pruned, msg.err = svc.PruneComments(ctx, all); msg.err != nil {
			return msg
		}
		msg.comments, msg.err = svc.Comments(ctx)
		return msg
	}
}

func prunedNotice(n int) string {
	return fmt.Sprintf("removed %d comments on deleted files", n)
}

func (m *Model) applyPoll(msg polledMsg) {
	if msg.selection != m.commit || msg.commit != m.commitSHA() {
		return
	}
	if msg.pruned > 0 {
		m.notice = prunedNotice(msg.pruned)
	}
	if msg.svc.Branch() != m.svc.Branch() {
		m.notice = "switched to branch " + msg.svc.Branch()
	}
	m.svc = msg.svc
	selection, sha := m.commit, m.commitSHA()
	m.commits, m.uncommitted = msg.commits, msg.uncommitted
	m.commit = 0
	switch selection {
	case -1:
		if len(m.uncommitted.files) > 0 {
			m.commit = -1
		}
	case 0:
		m.commit = 0
	default:
		for i, c := range msg.commits {
			if c.SHA == sha {
				m.commit = i + 1
				break
			}
		}
	}
	changed := !reflect.DeepEqual(msg.viewed, m.viewed) || !reflect.DeepEqual(msg.comments, m.comments)
	m.viewed, m.comments = msg.viewed, msg.comments
	if !reflect.DeepEqual(msg.diff.files, m.files) {
		m.refreshFiles(msg.diff)
		return
	}
	if changed {
		m.rendered = map[int][]string{}
		m.relayout()
	}
}

func (m *Model) takeTokens(p parsed) {
	at := map[string]int{}
	for i, f := range p.files {
		at[f.Path] = i
	}
	m.tokens = slices.Clone(m.tokens)
	for i, f := range m.files {
		if j, ok := at[f.Path]; ok && p.files[j].Patch == f.Patch {
			m.tokens[i] = p.tokens[j]
		}
	}
}

func (m *Model) refreshFiles(p parsed) {
	files := p.files
	var path, selected string
	cur := row{line: -1}
	if len(m.rows) > 0 {
		cur = m.rows[m.cursor]
		path = m.files[cur.file].Path
	}
	if len(m.files) > 0 {
		selected = m.files[m.fileCursor].Path
	}
	screenRow, old := m.cursor-m.offset, m.parsed()
	m.files, m.lines, m.tokens = p.files, p.lines, p.tokens
	m.takeTokens(old)
	m.anchor, m.rendered, m.fileCursor = -1, map[int][]string{}, 0
	for i, f := range files {
		if f.Path == selected {
			m.fileCursor = i
		}
	}
	m.layout()
	m.cursor = min(m.cursor, max(len(m.rows)-1, 0))
	for i, r := range m.rows {
		if r.kind == rowFile && files[r.file].Path == path {
			m.cursor = i
		}
	}
	for i, r := range m.rows {
		if r.kind == cur.kind && r.line == cur.line && files[r.file].Path == path {
			m.cursor = i
		}
	}
	m.offset = max(m.cursor-screenRow, 0)
	if len(m.rows) > 0 && m.focus == focusDiff {
		m.syncFile()
	}
}

func (m Model) updateKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	key, k := msg.String(), m.keys
	if m.help {
		if is(key, k.Cancel) {
			m.help = false
		}
		return m, nil
	}
	if m.commitInfo {
		switch {
		case is(key, k.Cancel):
			m.commitInfo = false
		case is(key, k.Up):
			return m, m.selectCommit(-1)
		case is(key, k.Down):
			return m, m.selectCommit(1)
		}
		return m, nil
	}
	if m.tab == tabAgent && m.pr.Number == 0 && is(key, k.SessionPane) {
		if m.reviewRef == "" {
			m.warning = "open a session's review from the Agents tab first"
			return m, nil
		}
		m.reviewSessions = !m.reviewSessions
		if !m.sessionPaneVisible() && m.focus == focusSession {
			m.focus = focusDiff
			m.leaveSessionInput()
		}
		m.resizeSessionInput()
		m.rendered = map[int][]string{}
		m.relayout()
		if m.reviewSessions && m.width < 100 {
			m.warning = "the agent pane needs a terminal at least 100 columns wide"
		}
		return m, nil
	}
	if m.focus == focusSession && m.sessionPaneVisible() && m.prefix == "" && !k.isPrefix(key) && !is(key, k.NextFocus) && !is(key, k.PrevFocus) && !is(key, k.Send) {
		return m.updateSessions(msg)
	}
	if m.prefix != "" {
		seq := m.prefix + " " + key
		m.prefix = ""
		if m.tab == tabAgent && seq == "g b" {
			return m, m.changeLocalBase()
		}
		switch {
		case is(seq, k.Top):
			m.cursor, m.offset = 0, 0
			m.syncFile()
		case is(seq, k.NextFile):
			m.jumpFile(1)
		case is(seq, k.PrevFile):
			m.jumpFile(-1)
		case is(seq, k.Delete):
			return m, m.deleteComment()
		case is(seq, k.DeleteAll):
			return m, m.deleteAllComments()
		case is(seq, k.Explorer):
			m.toggleExplorer()
		case is(seq, k.Fold):
			m.toggleCollapsed()
		case is(seq, k.OpenFile):
			return m, m.openFile()
		case is(seq, k.WindowLeft), is(seq, k.WindowDown), is(seq, k.WindowUp), is(seq, k.WindowRight):
			m.focus = m.window(seq)
		case is(seq, k.ResizeWide), is(seq, k.ResizeNarrow), is(seq, k.ResizeTaller), is(seq, k.ResizeShorter):
			m.resize(seq)
		case is(seq, k.Agent):
			m.notice = "looking for agents…"
			return m, m.listPanes(false)
		case is(seq, k.ChangeBase) && m.pr.Number > 0:
			return m, m.changeBase(m.pr)
		case is(seq, k.ChangeBase) && m.tab == tabAgent:
			return m, m.changeLocalBase()
		case is(seq, k.EditPR) && m.pr.Number > 0:
			return m, m.openModal(modalEdit, m.pr)
		case m.host == nil || m.pr.Number > 0:
		case is(seq, k.OpenURL):
			return m, m.openModal(modalURL, review.PullRequest{})
		case is(seq, k.OpenDiff):
			return m, m.fetchBranchPR()
		}
		return m, nil
	}
	if k.isPrefix(key) {
		if again, ok := rest(k.DeleteAll, key); ok {
			if len(m.comments) == 0 {
				m.warning = "no comments to delete"
				return m, nil
			}
			m.warning = fmt.Sprintf("press %s again to delete all %d comments", again, len(m.comments))
		}
		m.prefix = key
		return m, nil
	}
	switch {
	case is(key, k.Quit), is(key, k.ForceQuit):
		return m, tea.Quit
	case is(key, k.Help):
		m.help = true
	case is(key, k.CommitInfo):
		_, ok := m.selectedCommit()
		m.commitInfo = ok
		if !ok {
			m.warning = "select a commit to see its details"
		}
	case is(key, k.Actions) && m.pr.Number > 0:
		return m, m.openModal(modalActions, m.pr)
	case is(key, k.NextFocus):
		m.cycleFocus(1)
	case is(key, k.PrevFocus):
		m.cycleFocus(-1)
	case is(key, k.Edit):
		return m, m.editComment()
	case is(key, k.Comments) && m.tab == tabAgent:
		m.showList = !m.showList
		m.focus = focusComments
		if !m.showList {
			m.focus = focusDiff
		}
		m.relayout()
	case is(key, k.NextFile):
		m.jumpFile(1)
	case is(key, k.PrevFile):
		m.jumpFile(-1)
	case is(key, k.NextChange):
		m.nextChange(1)
	case is(key, k.PrevChange):
		m.nextChange(-1)
	case is(key, k.FocusDiff):
		m.focus = focusDiff
	case is(key, k.Cancel):
		if m.anchor < 0 {
			m.query, m.matches = "", nil
		}
		m.anchor = -1
	case is(key, k.Search):
		m.searching, m.query, m.matches = true, "", nil
	case is(key, k.NextMatch):
		m.nextMatch(1)
	case is(key, k.PrevMatch):
		m.nextMatch(-1)
	case is(key, k.Viewed):
		cmd := m.toggleViewed()
		if m.focus == focusFiles && cmd != nil && !m.viewed[m.currentPath()] {
			m.selectNextUnreviewed()
		}
		return m, cmd
	case is(key, k.FileComment):
		return m, m.openEditor(review.Comment{Commit: m.commitSHA(), Path: m.currentPath()})
	case is(key, k.Send):
		return m, m.sendComments()
	case is(key, k.Copy):
		return m, m.copyComments()
	case is(key, k.Resolve):
		return m, m.resolveComment()
	case is(key, k.Reply):
		return m, m.replyToComment()
	}
	if is(key, k.HalfDown) || is(key, k.HalfUp) || is(key, k.PageDown) || is(key, k.PageUp) {
		m.focus = focusDiff
	}
	switch m.focus {
	case focusCommits:
		switch {
		case is(key, k.Down):
			return m, m.selectCommit(1)
		case is(key, k.Up):
			return m, m.selectCommit(-1)
		}
	case focusComments:
		switch {
		case is(key, k.Down):
			m.listCursor = min(m.listCursor+1, max(len(m.comments)-1, 0))
		case is(key, k.Up):
			m.listCursor = max(m.listCursor-1, 0)
		case is(key, k.Open):
			if c, ok := m.selectedComment(); ok {
				return m, m.goToComment(c)
			}
		}
	case focusFiles:
		switch {
		case is(key, k.Down):
			m.stepFile(1)
		case is(key, k.Up):
			m.stepFile(-1)
		case is(key, k.Open):
			m.focus = focusDiff
		case is(key, k.Comment):
			return m, m.openEditor(review.Comment{Commit: m.commitSHA(), Path: m.currentPath()})
		}
	case focusDiff:
		page := max(m.diffHeight(), 1)
		switch {
		case is(key, k.Down):
			m.move(1)
		case is(key, k.Up):
			m.move(-1)
		case is(key, k.HalfDown):
			m.move(page / 2)
		case is(key, k.HalfUp):
			m.move(-page / 2)
		case is(key, k.PageDown):
			m.move(page)
		case is(key, k.PageUp):
			m.move(-page)
		case is(key, k.Bottom):
			m.move(len(m.rows))
		case is(key, k.Select):
			if m.anchor >= 0 {
				m.anchor = -1
			} else if len(m.rows) > 0 && m.rows[m.cursor].kind == rowLine {
				m.anchor = m.cursor
			}
		case is(key, k.Comment):
			target, ok := m.lineTarget()
			if !ok {
				m.warning = "move to a line or file header to comment"
				return m, nil
			}
			return m, m.openEditor(target)
		}
	}
	return m, nil
}

func (m *Model) toggleExplorer() {
	m.hideTree = !m.hideTree
	m.focus = focusFiles
	if m.hideTree {
		m.focus = focusDiff
	}
	m.rendered = map[int][]string{}
	m.relayout()
}

func (m Model) updateSearch(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	key, k := msg.String(), m.keys
	switch {
	case is(key, k.ForceQuit):
		return m, tea.Quit
	case is(key, k.Cancel):
		m.searching, m.query, m.matches = false, "", nil
		return m, nil
	case is(key, k.Open):
		m.searching = false
		return m, nil
	case is(key, k.DeleteChar):
		runes := []rune(m.query)
		m.query = string(runes[:max(len(runes)-1, 0)])
	case msg.Text != "":
		m.query += msg.Text
	case is(key, k.NextMatch):
		m.nextMatch(1)
		return m, nil
	case is(key, k.PrevMatch):
		m.nextMatch(-1)
		return m, nil
	default:
		return m, nil
	}
	m.findMatches()
	if m.cursor > 0 {
		m.cursor--
	}
	m.nextMatch(1)
	return m, nil
}

func lineText(tokens []token) string {
	var b strings.Builder
	for _, t := range tokens {
		b.WriteString(t.text)
	}
	return b.String()
}

func matchCase(text, query string) (string, string) {
	if strings.ToLower(query) == query {
		return strings.ToLower(text), query
	}
	return text, query
}

func (m *Model) findMatches() {
	m.matches = nil
	if m.query == "" {
		return
	}
	for i, r := range m.rows {
		if r.kind != rowLine {
			continue
		}
		if text, q := matchCase(lineText(m.tokens[r.file][r.line]), m.query); strings.Contains(text, q) {
			m.matches = append(m.matches, i)
		}
	}
}

func (m *Model) nextMatch(step int) {
	if len(m.matches) == 0 {
		return
	}
	target := m.matches[0]
	if step < 0 {
		target = m.matches[len(m.matches)-1]
	}
	for i := range m.matches {
		r := m.matches[i]
		if step < 0 {
			r = m.matches[len(m.matches)-1-i]
		}
		if (step > 0 && r > m.cursor) || (step < 0 && r < m.cursor) {
			target = r
			break
		}
	}
	m.cursor, m.focus, m.anchor = target, focusDiff, -1
	m.syncFile()
}

func (m Model) matchPosition() int {
	n := 0
	for _, r := range m.matches {
		if r <= m.cursor {
			n++
		}
	}
	return n
}

func markMatches(tokens []token, query string) []token {
	text := lineText(tokens)
	lower, q := matchCase(text, query)
	if query == "" || len(lower) != len(text) {
		return tokens
	}
	hit := make([]bool, len(text))
	for from := 0; ; {
		i := strings.Index(lower[from:], q)
		if i < 0 {
			break
		}
		for j := from + i; j < from+i+len(q); j++ {
			hit[j] = true
		}
		from += i + len(q)
	}
	return paint(tokens, hit, lipgloss.NewStyle().Background(colorPrimary).Foreground(colorOnPrimary))
}

func (m Model) updateEditor(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	var cmd tea.Cmd
	key, k := msg.String(), m.keys
	switch {
	case is(key, k.ForceQuit):
		return m, tea.Quit
	case is(key, k.Cancel) && m.editor.visual:
		m.editor.reset()
		m.fitEditor()
		return m, nil
	case is(key, k.Cancel) && m.editor.normal:
		m.editing = false
		m.relayout()
		return m, nil
	case is(key, k.Save):
		body := strings.TrimSpace(m.editor.area.Value())
		if body == "" {
			m.warning = "write something before saving"
			return m, nil
		}
		c := m.editor.target
		c.Kind, c.Body = commentKinds[m.editor.kind], body
		m.editing = false
		m.relayout()
		return m, m.saveComment(c, m.editor.edit)
	case (is(key, k.NextKind) || is(key, k.PrevKind)) && m.editor.reply():
	case is(key, k.NextKind), is(key, k.PrevKind):
		step := 1
		if is(key, k.PrevKind) {
			step = len(commentKinds) - 1
		}
		if commentKinds[m.editor.kind] == "suggestion" {
			m.removeSuggestion()
		}
		m.editor.kind = (m.editor.kind + step) % len(commentKinds)
		if commentKinds[m.editor.kind] == "suggestion" {
			m.injectSuggestion()
		}
	default:
		cmd = m.editor.update(&m.editor.area, msg, k)
	}
	m.fitEditor()
	return m, cmd
}

func (m *Model) fitEditor() {
	if h := min(max(m.editor.area.LineCount(), 3), 12); h != m.editor.area.Height() {
		m.editor.area.SetHeight(h)
		m.relayout()
	}
	m.revealEditor()
}

func (m *Model) removeSuggestion() {
	body := m.editor.area.Value()
	start := strings.Index(body, "```suggestion")
	if start < 0 {
		return
	}
	rest := body[start+len("```suggestion"):]
	end := len(rest)
	if i := strings.Index(rest, "\n```"); i >= 0 {
		end = i + len("\n```")
	}
	m.editor.area.SetValue(strings.TrimRight(body[:start], "\n") + rest[end:])
}

func (m *Model) injectSuggestion() {
	t, body := m.editor.target, m.editor.area.Value()
	switch {
	case t.FileLevel() || t.Side == review.SideLeft:
		m.warning = "suggestions apply to added or unchanged lines"
		return
	case strings.Contains(body, "```suggestion"):
		return
	case body != "":
		body += "\n\n"
	}
	m.editor.area.SetValue(body + "```suggestion\n" + strings.Join(m.original(t), "\n") + "\n```")
}

func (m Model) areaAt(x, y int) (focusArea, int) {
	top := paneTop
	switch {
	case y >= top+m.panesHeight():
		return focusComments, y - top - m.panesHeight() - 1
	case x >= m.leftWidth():
		return focusDiff, y - top - 1
	case y >= top+m.panesHeight()-m.commitsHeight():
		return focusCommits, y - top - m.panesHeight() + m.commitsHeight() - 1
	}
	return focusFiles, y - top - 1
}

func (m *Model) click(x, y int) tea.Cmd {
	area, i := m.areaAt(x, y)
	if y < paneTop || (area == focusComments && !m.showList) {
		return nil
	}
	inner := map[focusArea]int{focusCommits: m.commitsHeight(), focusFiles: m.panesHeight() - m.commitsHeight(), focusDiff: m.panesHeight(), focusComments: m.listHeight()}[area] - 2
	if i > inner {
		return nil
	}
	m.focus = area
	if i < 0 || i == inner {
		return nil
	}
	switch area {
	case focusCommits:
		choices := m.commitChoices()
		start := max(slices.Index(choices, m.commit)-(m.commitsHeight()-2)+1, 0)
		if row := start + i; row < len(choices) {
			return m.selectCommitAt(choices[row])
		}
	case focusFiles:
		if _, files := m.fileLines(); i < len(files) && files[i] >= 0 {
			m.selectFile(files[i])
		}
	case focusDiff:
		r := m.offset + i
		if r < len(m.rows) {
			r -= m.rows[r].part
		}
		if r < len(m.rows) && m.rows[r].kind != rowText {
			m.cursor, m.anchor, m.dragFrom = r, -1, -1
			if m.rows[r].kind == rowLine {
				m.dragFrom = r
			}
			m.syncFile()
		}
	case focusComments:
		if c := max(min(m.listCursor, len(m.comments)-1)-(m.listHeight()-2)+1, 0) + i; c < len(m.comments) {
			m.listCursor = c
			return m.goToComment(m.comments[c])
		}
	}
	return nil
}

func (m *Model) scroll(x, y, step int) tea.Cmd {
	area, _ := m.areaAt(x, y)
	if y < paneTop || (area == focusComments && !m.showList) {
		return nil
	}
	m.focus = area
	switch area {
	case focusCommits:
		return m.selectCommit(step)
	case focusFiles:
		m.stepFile(step)
	case focusDiff:
		m.offset = min(max(m.offset+3*step, 0), max(len(m.rows)-m.diffHeight(), 0))
		if len(m.rows) > 0 {
			visibleEnd := min(m.offset+max(m.diffHeight(), 1)-1, len(m.rows)-1)
			m.fileCursor = m.rows[visibleEnd].file
		}
	case focusComments:
		m.listCursor = min(max(m.listCursor+step, 0), max(len(m.comments)-1, 0))
	}
	return nil
}

func (m *Model) drag(i int) {
	target := m.offset + i
	switch {
	case i < 0:
		target = m.cursor - 1
	case i >= m.diffHeight():
		target = m.cursor + 1
	}
	for target >= 0 && target < len(m.rows) && m.rows[target].part > 0 {
		target -= m.rows[target].part
	}
	if target < 0 || target >= len(m.rows) || m.rows[target].kind != rowLine || m.rows[target].file != m.rows[m.dragFrom].file {
		return
	}
	m.cursor = target
	if m.anchor < 0 && target != m.dragFrom {
		m.anchor = m.dragFrom
	}
	m.syncFile()
}

func (m Model) window(seq string) focusArea {
	k, f := m.keys, m.focus
	switch {
	case is(seq, k.WindowLeft) && f == focusSession:
		return focusDiff
	case is(seq, k.WindowRight) && f == focusDiff && m.sessionPaneVisible():
		return focusSession
	case is(seq, k.WindowLeft) && f >= focusDiff && !m.hideTree:
		return focusFiles
	case is(seq, k.WindowRight) && f < focusDiff:
		return focusDiff
	case is(seq, k.WindowUp) && f == focusCommits:
		return focusFiles
	case is(seq, k.WindowUp) && f == focusComments:
		return focusDiff
	case is(seq, k.WindowDown) && f == focusFiles:
		return focusCommits
	case is(seq, k.WindowDown) && m.showList:
		return focusComments
	}
	return f
}

func (m *Model) resize(seq string) {
	k := m.keys
	if m.focus < focusDiff {
		delta := 0
		switch {
		case is(seq, k.ResizeWide):
			delta = 4
		case is(seq, k.ResizeNarrow):
			delta = -4
		}
		if delta != 0 && !m.hideTree {
			limit := max(m.reviewWidth()-20, 1)
			m.leftPaneWidth = min(max(m.leftWidth()+delta, min(18, limit)), limit)
		}
	} else if m.focus == focusDiff {
		switch {
		case is(seq, k.ResizeWide):
			m.leftPaneWidth = max(m.leftWidth()-4, min(18, max(m.reviewWidth()-20, 1)))
		case is(seq, k.ResizeNarrow):
			limit := max(m.reviewWidth()-20, 1)
			m.leftPaneWidth = min(m.leftWidth()+4, limit)
		}
	}
	if m.focus == focusCommits || m.focus == focusFiles {
		delta := 0
		switch {
		case is(seq, k.ResizeTaller):
			delta = 2
		case is(seq, k.ResizeShorter):
			delta = -2
		}
		if m.focus == focusFiles {
			delta = -delta
		}
		if delta != 0 {
			limit := max(m.panesHeight()-3, 1)
			m.commitPaneHeight = min(max(m.commitsHeight()+delta, min(3, limit)), limit)
		}
	}
	m.relayout()
}

func (m *Model) startResize(x, y int) bool {
	left := m.leftWidth()
	if left == 0 || y < paneTop || y >= paneTop+m.panesHeight() {
		return false
	}
	if x >= left-1 && x <= left {
		m.resizeAxis, m.resizeOffset = resizeColumns, x-left+1
		return true
	}
	fileHeight := paneTop - 1 + m.panesHeight() - m.commitsHeight()
	if x >= 0 && x < left && (y == fileHeight || y == fileHeight+1) {
		m.resizeAxis, m.resizeOffset = resizeRows, y-fileHeight
		return true
	}
	return false
}

func (m *Model) resizeAt(x, y int) {
	switch m.resizeAxis {
	case resizeColumns:
		limit := max(m.reviewWidth()-20, 1)
		m.leftPaneWidth = min(max(x+1-m.resizeOffset, min(18, limit)), limit)
	case resizeRows:
		limit := max(m.panesHeight()-3, 1)
		m.commitPaneHeight = min(max(paneTop-1+m.panesHeight()-y+m.resizeOffset, min(3, limit)), limit)
	}
	m.relayout()
}

func (m *Model) cycleFocus(step focusArea) {
	for {
		m.focus = (m.focus + step + m.focusCount()) % m.focusCount()
		if m.focus == focusComments && !m.showList {
			continue
		}
		if !m.hideTree || m.focus >= focusDiff {
			return
		}
	}
}

func (m Model) focusCount() focusArea {
	if m.sessionPaneVisible() {
		return 5
	}
	if m.showList {
		return 4
	}
	return 3
}

func (m Model) selectedComment() (review.Comment, bool) {
	if len(m.comments) == 0 {
		return review.Comment{}, false
	}
	return m.comments[min(m.listCursor, len(m.comments)-1)], true
}

const workingTreeCommit = "--working-tree--"

func (m *Model) goToComment(c review.Comment) tea.Cmd {
	if c.Commit == m.commitSHA() {
		m.jumpTo(c)
		return nil
	}
	target := 0
	for i, cm := range m.commits {
		if cm.SHA == c.Commit {
			target = i + 1
		}
	}
	if c.Commit != "" && target == 0 {
		m.warning = "that comment's commit is no longer on the branch"
		return nil
	}
	m.pendingID = c.ID
	return m.selectCommitAt(target)
}

func (m *Model) jumpTo(c review.Comment) {
	target := -1
	for i, r := range m.rows {
		if len(m.files) == 0 || m.files[r.file].Path != c.Path {
			continue
		}
		if r.kind == rowFile && target < 0 {
			target = i
		}
		if r.kind == rowLine && !c.FileLevel() && anchoredAt(c, m.lines[r.file][r.line]) {
			target = i
			break
		}
	}
	if target < 0 {
		m.warning = c.Path + " is not in this diff"
		return
	}
	m.focus, m.cursor, m.offset = focusDiff, target, max(target-2, 0)
	m.syncFile()
}

func (m Model) commitSHA() string {
	switch m.commit {
	case -1:
		return workingTreeCommit
	case 0:
		return ""
	default:
		return m.commits[m.commit-1].SHA
	}
}

func (m Model) currentFile() int {
	if m.focus == focusDiff && len(m.rows) > 0 {
		return m.rows[m.cursor].file
	}
	return m.fileCursor
}

func (m Model) currentLine() int {
	if m.focus != focusDiff || len(m.rows) == 0 {
		return 1
	}
	r := m.rows[m.cursor]
	lines := m.lines[r.file]
	if r.kind == rowFile {
		return 1
	}
	for i := r.line; i < len(lines); i++ {
		if lines[i].New > 0 {
			return lines[i].New
		}
	}
	for i := r.line; i >= 0; i-- {
		if lines[i].New > 0 {
			return lines[i].New
		}
	}
	return 1
}

func editorCommand(env func(string) string, path string, line int) *exec.Cmd {
	editor := env("VISUAL")
	if strings.TrimSpace(editor) == "" {
		editor = env("EDITOR")
	}
	words := strings.Fields(editor)
	if len(words) == 0 {
		words = []string{"nvim"}
	}
	return exec.Command(words[0], append(words[1:], fmt.Sprintf("+%d", line), path)...)
}

func (m *Model) openFile() tea.Cmd {
	rel := m.currentPath()
	if rel == "" {
		return nil
	}
	path := filepath.Join(m.root, rel)
	if _, err := os.Stat(path); err != nil {
		m.warning = rel + " is not in the working tree"
		return nil
	}
	if m.reviewRef != "" && m.sessions.reference != nil {
		root, ref, line, reference := m.root, m.reviewRef, m.currentLine(), m.sessions.reference
		return func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			current, err := reference(ctx, root)
			if err == nil && current != ref {
				err = fmt.Errorf("cannot open %s: the reviewed branch is not checked out in this worktree", rel)
			}
			return editorCheckMsg{root: root, ref: ref, path: path, rel: rel, line: line, err: err}
		}
	}
	cmd := editorCommand(os.Getenv, path, m.currentLine())
	cmd.Dir = m.root
	return tea.ExecProcess(cmd, func(err error) tea.Msg { return editedMsg{path: rel, err: err} })
}

func (m *Model) toggleCollapsed() {
	p := m.currentPath()
	if p == "" {
		return
	}
	m.collapsed[p] = !m.collapsed[p]
	if m.collapsed[p] {
		m.cursor = slices.IndexFunc(m.rows, func(r row) bool { return r.kind == rowFile && r.file == m.fileCursor })
	}
	m.relayout()
}

func (m Model) currentPath() string {
	if len(m.files) == 0 {
		return ""
	}
	return m.files[m.currentFile()].Path
}

func (m *Model) selectCommit(delta int) tea.Cmd {
	choices := m.commitChoices()
	current := slices.Index(choices, m.commit)
	if current < 0 {
		current = len(choices) - 1
	}
	next := min(max(current+delta, 0), len(choices)-1)
	return m.selectCommitAt(choices[next])
}

func (m *Model) selectCommitAt(selection int) tea.Cmd {
	if selection <= 0 {
		m.commitInfo = false
	}
	if selection == m.commit {
		return nil
	}
	m.commit = selection
	if selection == -1 {
		prev := m.parsed()
		return func() tea.Msg {
			return filesMsg{commit: selection, diff: prev.parse(m.uncommitted.files)}
		}
	}
	svc, sha, prev := m.svc, m.commitSHA(), m.parsed()
	return func() tea.Msg {
		files, err := svc.Files(context.Background(), sha)
		if err != nil {
			return filesMsg{commit: selection, err: err}
		}
		return filesMsg{commit: selection, diff: prev.parse(files)}
	}
}

func (m Model) commitChoices() []int {
	choices := []int{0}
	if len(m.uncommitted.files) > 0 {
		choices = append(choices, -1)
	}
	for i := range m.commits {
		choices = append(choices, i+1)
	}
	return choices
}

func (m *Model) selectFile(i int) {
	if len(m.files) == 0 {
		return
	}
	m.fileCursor = min(max(i, 0), len(m.files)-1)
	for r, rw := range m.rows {
		if rw.kind == rowFile && rw.file == m.fileCursor {
			m.cursor, m.offset = r, r
			m.anchor = -1
			return
		}
	}
}

func (m *Model) move(delta int) {
	step := 1
	if delta < 0 {
		step, delta = -1, -delta
	}
	for range delta {
		next := m.cursor + step
		for next >= 0 && next < len(m.rows) && m.rows[next].kind == rowText {
			next += step
		}
		if next < 0 || next >= len(m.rows) {
			break
		}
		m.cursor = next
	}
	m.syncFile()
}

func (m *Model) jumpFile(step int) {
	for i := m.cursor + step; i >= 0 && i < len(m.rows); i += step {
		if m.rows[i].kind == rowFile {
			m.cursor, m.offset = i, i
			m.syncFile()
			return
		}
	}
}

func changed(l review.Line) bool {
	return l.Kind == review.LineAdded || l.Kind == review.LineRemoved
}

func (m *Model) nextChange(step int) {
	for i := m.cursor + step; i >= 0 && i < len(m.rows); i += step {
		r := m.rows[i]
		if r.kind != rowLine || !changed(m.lines[r.file][r.line]) {
			continue
		}
		if r.line == 0 || !changed(m.lines[r.file][r.line-1]) {
			m.cursor, m.focus = i, focusDiff
			m.syncFile()
			return
		}
	}
}

func (m *Model) syncFile() {
	if len(m.rows) == 0 {
		return
	}
	m.fileCursor = m.rows[m.cursor].file
	h := max(m.diffHeight(), 1)
	last := m.cursor
	for last+1 < len(m.rows) && m.rows[last+1].part > 0 {
		last++
	}
	if last >= m.offset+h {
		m.offset = max(last-h+1, 0)
	}
	if m.cursor < m.offset {
		m.offset = m.cursor
	}
}

func (m *Model) revealEditor() {
	last := -1
	for i, r := range m.rows {
		if r.editor > 0 {
			last = i + 1
		}
	}
	if h := max(m.diffHeight(), 1); last >= m.offset+h {
		m.offset = last - h + 1
	}
}

func (m Model) lineTarget() (review.Comment, bool) {
	if len(m.rows) == 0 {
		return review.Comment{}, false
	}
	r := m.rows[m.cursor]
	target := review.Comment{Commit: m.commitSHA(), Path: m.files[r.file].Path}
	if r.kind == rowFile {
		return target, true
	}
	if r.kind != rowLine {
		return target, false
	}
	from, to := m.cursor, m.cursor
	if m.anchor >= 0 {
		from, to = min(m.anchor, m.cursor), max(m.anchor, m.cursor)
	}
	var left, right []int
	for _, rw := range m.rows[from : to+1] {
		if rw.kind != rowLine || rw.file != r.file {
			continue
		}
		l := m.lines[rw.file][rw.line]
		if l.Kind == review.LineRemoved {
			left = append(left, l.Old)
		} else {
			right = append(right, l.New)
		}
	}
	target.Side = review.SideRight
	nums := right
	if len(right) == 0 {
		target.Side, nums = review.SideLeft, left
	}
	target.Start, target.End = nums[0], nums[len(nums)-1]
	return target, true
}

func (m *Model) openEditor(target review.Comment) tea.Cmd {
	if target.Path == "" {
		return nil
	}
	area := newTextarea()
	area.KeyMap.InsertNewline = m.keys.Newline
	area.SetWidth(m.editorWidth())
	area.SetHeight(3)
	cmd := area.Focus()
	m.editor = editorState{area: area, target: target}
	m.editor.shared = m.register
	m.editing, m.anchor, m.focus = true, -1, focusDiff
	m.relayout()
	m.revealEditor()
	return cmd
}

func (m Model) editorWidth() int {
	return max(commentWidth(m.diffWidth())-4, 10)
}

func (m Model) original(c review.Comment) []string {
	for fi, f := range m.files {
		if f.Path != c.Path {
			continue
		}
		var out []string
		for _, l := range m.lines[fi] {
			if l.Kind != review.LineRemoved && l.Kind != review.LineHunk && l.New >= c.Start && l.New <= c.End {
				out = append(out, l.Text)
			}
		}
		return out
	}
	return nil
}

func (m Model) saveComment(c review.Comment, edit bool) tea.Cmd {
	svc := m.svc
	return func() tea.Msg {
		save := svc.AddComment
		switch {
		case edit:
			save = svc.EditComment
		case c.ID != "":
			save = func(ctx context.Context, c review.Comment) error { return svc.FollowUp(ctx, c.ID, c.Body) }
		}
		if err := save(context.Background(), c); err != nil {
			return commentsMsg{err: err}
		}
		comments, err := svc.Comments(context.Background())
		return commentsMsg{comments: comments, err: err}
	}
}

func (m Model) targetComment() (review.Comment, bool) {
	if m.focus == focusComments {
		return m.selectedComment()
	}
	if len(m.rows) == 0 {
		return review.Comment{}, false
	}
	r := m.rows[m.cursor]
	var target review.Comment
	found := false
	for _, c := range m.comments {
		if !m.visible(c, m.files[r.file].Path) {
			continue
		}
		if (r.kind == rowFile && c.FileLevel()) || (r.kind == rowLine && !c.FileLevel() && anchoredAt(c, m.lines[r.file][r.line])) {
			target, found = c, true
		}
	}
	return target, found
}

func (m *Model) deleteComment() tea.Cmd {
	c, ok := m.targetComment()
	if !ok {
		m.warning = "no comment here to delete"
		return nil
	}
	return m.deleteByID(c.ID)
}

func (m *Model) replyToComment() tea.Cmd {
	c, ok := m.targetComment()
	switch {
	case !ok:
		m.warning = "no comment here to reply to"
		return nil
	case !c.Answered():
		m.warning = "you can reply once the agent has answered this comment"
		return nil
	case !m.inView(c):
		m.warning = "press " + label(m.keys.Open) + " to go to the comment first"
		return nil
	}
	cmd := m.openEditor(c)
	m.editor.kind = max(slices.Index(commentKinds, c.Kind), 0)
	m.relayout()
	m.revealEditor()
	return cmd
}

func (m *Model) editComment() tea.Cmd {
	c, ok := m.targetComment()
	switch {
	case !ok:
		m.warning = "no comment here to edit"
		return nil
	case c.Author != "":
		m.warning = "only your own comments can be edited"
		return nil
	case !m.inView(c):
		m.warning = "press " + label(m.keys.Open) + " to go to the comment first"
		return nil
	}
	cmd := m.openEditor(c)
	m.editor.edit, m.editor.kind = true, max(slices.Index(commentKinds, c.Kind), 0)
	m.editor.area.SetValue(c.Body)
	m.fitEditor()
	m.relayout()
	m.revealEditor()
	return cmd
}

func (m Model) inView(c review.Comment) bool {
	return m.visible(c, c.Path) && slices.ContainsFunc(m.files, func(f review.File) bool { return f.Path == c.Path })
}

func (m Model) withEdit(list []hint) []hint {
	if c, ok := m.targetComment(); ok && c.Author == "" && m.inView(c) {
		list = append(list, hint{desc: "edit", keys: []key.Binding{m.keys.Edit}})
	}
	return list
}

func (m *Model) resolveComment() tea.Cmd {
	c, ok := m.targetComment()
	if !ok {
		m.warning = "no comment here to resolve"
		return nil
	}
	svc, notice := m.svc, "resolved the comment, it stays in the comments pane"
	if c.Resolved {
		notice = "reopened the comment"
	}
	return func() tea.Msg {
		ctx := context.Background()
		if err := svc.ResolveComment(ctx, c.ID, !c.Resolved); err != nil {
			return commentsMsg{err: err}
		}
		comments, err := svc.Comments(ctx)
		return commentsMsg{comments: comments, notice: notice, err: err}
	}
}

func (m Model) deleteByID(id string) tea.Cmd {
	svc := m.svc
	return func() tea.Msg {
		if err := svc.DeleteComment(context.Background(), id); err != nil {
			return commentsMsg{err: err}
		}
		comments, err := svc.Comments(context.Background())
		return commentsMsg{comments: comments, err: err}
	}
}

func (m Model) unsent() int {
	n := 0
	for _, c := range m.comments {
		if !c.Sent && !c.Resolved {
			n++
		}
	}
	return n
}

func (m *Model) sendComments() tea.Cmd {
	if m.reviewSessionDir != "" && m.reviewSessionDir != m.root {
		m.warning = "the session's worktree is unavailable; comments were not sent"
		return nil
	}
	if m.unsent() == 0 {
		m.warning = "no unsent comments to send"
		return nil
	}
	m.notice = fmt.Sprintf("sending %d comments…", m.unsent())
	if m.sessions.connect != nil && m.sessions.client == nil {
		return m.connectReviewAgent()
	}
	return m.listPanes(true)
}

func (m *Model) sendTo(pane review.AgentPane) tea.Cmd {
	svc, n := m.svc, m.unsent()
	m.notice = fmt.Sprintf("sending %d comments…", n)
	return func() tea.Msg {
		ctx := context.Background()
		agent, err := svc.SendComments(ctx, pane)
		if err != nil {
			return commentsMsg{err: err}
		}
		comments, err := svc.Comments(ctx)
		return commentsMsg{comments: comments, notice: fmt.Sprintf("sent %d comments to %s, replies show under each one", n, agent), err: err}
	}
}

func (m Model) deleteAllComments() tea.Cmd {
	svc, n := m.svc, len(m.comments)
	return func() tea.Msg {
		ctx := context.Background()
		if err := svc.DeleteAllComments(ctx); err != nil {
			return commentsMsg{err: err}
		}
		comments, err := svc.Comments(ctx)
		return commentsMsg{comments: comments, notice: fmt.Sprintf("deleted %d comments", n), err: err}
	}
}

func (m *Model) copyComments() tea.Cmd {
	if m.unsent() == 0 {
		m.warning = "no unsent comments to copy"
		return nil
	}
	svc, n := m.svc, m.unsent()
	return func() tea.Msg {
		text, err := svc.Prompt(context.Background())
		if err != nil {
			return actionMsg{err: err}
		}
		_ = writeClipboard(text)
		return actionMsg{notice: fmt.Sprintf("copied %d comments", n), clipboard: text}
	}
}

func (m Model) toggleViewed() tea.Cmd {
	p := m.currentPath()
	if p == "" {
		return nil
	}
	svc, viewed := m.svc, maps.Clone(m.viewed)
	if viewed == nil {
		viewed = map[string]bool{}
	}
	return func() tea.Msg {
		on, err := svc.ToggleViewed(context.Background(), p)
		if err != nil {
			return viewedMsg{err: err}
		}
		viewed[p] = on
		return viewedMsg{viewed: viewed}
	}
}

func (m Model) visible(c review.Comment, path string) bool {
	return c.Path == path && c.Commit == m.commitSHA() && !(c.Resolved && m.pr.Number == 0)
}

func anchoredAt(c review.Comment, l review.Line) bool {
	if c.Side == review.SideLeft {
		return l.Kind != review.LineAdded && l.Kind != review.LineHunk && l.Old == c.End
	}
	return l.Kind != review.LineRemoved && l.Kind != review.LineHunk && l.New == c.End
}

func (m *Model) relayout() {
	if len(m.rows) == 0 {
		m.layout()
		return
	}
	cur := m.rows[m.cursor]
	m.layout()
	for i, r := range m.rows {
		if r.kind == cur.kind && r.file == cur.file && r.line == cur.line {
			m.cursor = i
			m.syncFile()
			return
		}
	}
	m.cursor = min(m.cursor, max(len(m.rows)-1, 0))
	m.syncFile()
}

func (m *Model) layout() {
	m.rows = make([]row, 0, len(m.rows))
	width := m.diffWidth()
	for fi, f := range m.files {
		m.rows = append(m.rows, row{kind: rowFile, file: fi})
		var mine []int
		for ci, c := range m.comments {
			if m.visible(c, f.Path) {
				mine = append(mine, ci)
			}
		}
		for _, ci := range mine {
			if c := m.comments[ci]; c.FileLevel() || !m.anchored(c, fi) {
				m.addComment(ci, fi)
			}
		}
		if m.editing && m.editor.target.ID == "" && m.editor.target.Path == f.Path && m.editor.target.FileLevel() {
			m.addEditor(fi)
		}
		if m.viewed[f.Path] || m.collapsed[f.Path] {
			continue
		}
		if len(m.lines[fi]) == 0 {
			m.rows = append(m.rows, row{kind: rowText, file: fi, text: dimStyle.Render(strings.Repeat(" ", gutterWidth) + "no textual changes")})
		}
		for li, l := range m.lines[fi] {
			if l.Kind == review.LineHunk {
				m.rows = append(m.rows, row{kind: rowHunk, file: fi, line: li})
				continue
			}
			m.rows = append(m.rows, row{kind: rowLine, file: fi, line: li})
			for part := range len(wrapTokens(m.tokens[fi][li], width)) - 1 {
				m.rows = append(m.rows, row{kind: rowText, file: fi, line: li, part: part + 1})
			}
			for _, ci := range mine {
				if c := m.comments[ci]; !c.FileLevel() && anchoredAt(c, l) {
					m.addComment(ci, fi)
				}
			}
			if m.editing && m.editor.target.ID == "" && m.editor.target.Path == f.Path && !m.editor.target.FileLevel() && anchoredAt(m.editor.target, l) {
				m.addEditor(fi)
			}
		}
	}
	m.findMatches()
}

func (m Model) anchored(c review.Comment, file int) bool {
	for _, l := range m.lines[file] {
		if anchoredAt(c, l) {
			return true
		}
	}
	return false
}

func (m *Model) addComment(index, file int) {
	if m.editing && m.editor.edit && m.editor.target.ID == m.comments[index].ID {
		m.addEditor(file)
		return
	}
	lines, ok := m.rendered[index]
	if !ok {
		c := m.comments[index]
		var original []string
		if c.Side == review.SideRight {
			original = m.original(c)
		}
		lines = renderComment(c, original, m.diffWidth())
		m.rendered[index] = lines
	}
	for _, l := range lines {
		m.rows = append(m.rows, row{kind: rowText, file: file, text: l})
	}
	if m.editing && m.editor.target.ID != "" && m.editor.target.ID == m.comments[index].ID {
		m.addEditor(file)
	}
}

func (m *Model) addEditor(file int) {
	for i := range m.editorLines() {
		m.rows = append(m.rows, row{kind: rowText, file: file, editor: i + 1})
	}
	m.rows = append(m.rows, row{kind: rowText, file: file})
}

func (m Model) editorLines() []string {
	chips := make([]string, len(commentKinds))
	for i, k := range commentKinds {
		chips[i] = dimStyle.Render(k)
		if i == m.editor.kind {
			chips[i] = lipgloss.NewStyle().Background(kindColor(k)).Foreground(colorOnPrimary).Render(k)
		}
	}
	top, right, list := strings.Join(chips, "  "), lineLabel(m.editor.target), m.keys.editorHints(m.editor.mode())
	switch {
	case m.editor.reply():
		top, right, list = dimStyle.Render("reply to the agent, sent with the thread on the next "+label(m.keys.Send)), right+" · reply", slices.Delete(list, 2, 3)
	case m.editor.edit:
		right += " · edit"
	}
	lines := append([]string{top, ""}, strings.Split(markdownText(m.editor.area, m.editor.mode() == "insert", m.editor.vimState, true), "\n")...)
	lines = append(lines, "", hints(list))
	return commentBox(commentKinds[m.editor.kind], right, lines, m.diffWidth())
}

func hints(list []hint) string {
	var parts []string
	for _, h := range list {
		if text := h.text(false); text != "" {
			parts = append(parts, primaryStyle.Render(text)+" "+dimStyle.Render(h.desc))
		}
	}
	return strings.Join(parts, "  ")
}

func (m Model) leftWidth() int {
	if m.hideTree {
		return 0
	}
	widthAvailable := m.reviewWidth()
	limit := max(widthAvailable-20, 1)
	width := min(36, widthAvailable/3)
	if m.leftPaneWidth > 0 {
		width = min(max(m.leftPaneWidth, min(18, limit)), limit)
	}
	additions, deletions := m.fileTotals()
	needed := lipgloss.Width(fmt.Sprintf("+%d -%d", additions, deletions)) + 2
	return min(max(width, needed), max(widthAvailable-4, 1))
}

func (m Model) diffWidth() int {
	return max(m.reviewWidth()-m.leftWidth()-2, 0)
}

func (m Model) panesHeight() int {
	return max(m.height-paneTop-2-m.listHeight(), 0)
}

func (m Model) listHeight() int {
	if !m.showList || m.tab != tabAgent {
		return 0
	}
	return min(max(len(m.comments), 1), 8, max(m.height/3-2, 1)) + 2
}

func (m Model) listLines() []string {
	if len(m.comments) == 0 {
		return []string{dimStyle.Render(" no comments, press " + label(m.keys.Comment) + " on a line to add one")}
	}
	cursor := min(m.listCursor, len(m.comments)-1)
	lines := make([]string, len(m.comments))
	for i, c := range m.comments {
		where := c.Path + " " + lineLabel(c)
		if c.Commit != "" {
			where += " @" + review.Commit{SHA: c.Commit}.Short()
		}
		first, _, _ := strings.Cut(strings.TrimSpace(c.Body), "\n")
		base := lipgloss.NewStyle()
		if i == cursor {
			base = base.Background(colorCursorline)
		}
		marker, text := iconComment, colorForeground
		if c.Resolved {
			marker, text = iconCheck, colorDim
		}
		line := base.Foreground(kindColor(c.Kind)).Render(fmt.Sprintf(" %s %-10s ", marker, c.Kind)) + base.Foreground(text).Render(where) + base.Foreground(colorDim).Render("  "+commentState(c)+"  "+first)
		lines[i] = fit(line, m.width-2, base)
	}
	return lines[max(cursor-(m.listHeight()-2)+1, 0):]
}

func (m Model) diffHeight() int {
	return max(m.panesHeight()-2, 0)
}

const (
	commitsMin = 10
	commitsMax = 18
)

func (m Model) commitsHeight() int {
	limit := max(m.panesHeight()-3, 1)
	if m.commitPaneHeight > 0 {
		return min(max(m.commitPaneHeight, min(3, limit)), limit)
	}
	defaultHeight := max(min(m.panesHeight()/3, commitsMax), min(commitsMin, limit))
	neededHeight := max(len(m.commitChoices())+2, min(commitsMin, limit))
	return min(neededHeight, defaultHeight, limit)
}

func (m Model) View() tea.View {
	screen, cursor := barCursor(m.render())
	v := tea.NewView(screen)
	v.Cursor = cursor
	v.AltScreen = true
	v.MouseMode = tea.MouseModeCellMotion
	v.ReportFocus = true
	return v
}

func (m Model) render() string {
	if m.width == 0 {
		return ""
	}
	if m.tab == tabPulls && m.pr.Number == 0 {
		if m.diff != nil {
			return m.diff.render()
		}
		return m.renderPulls()
	}
	if m.tab == tabSessions {
		return m.renderSessions()
	}
	var panes string
	if m.help {
		panes = box("help · "+label(m.keys.Cancel)+" closes", "", m.helpLines(), m.width, m.panesHeight(), colorPrimary)
	} else {
		panes = box("diff", m.rangeLabel(), m.diffLines(), m.reviewWidth()-m.leftWidth(), m.panesHeight(), focusColor(m.focus == focusDiff))
		if !m.hideTree {
			files, _ := m.fileLines()
			title, totals := m.explorerHeader()
			left := lipgloss.JoinVertical(lipgloss.Left,
				box(title, totals, files, m.leftWidth(), m.panesHeight()-m.commitsHeight(), focusColor(m.focus == focusFiles)),
				box("commit history", fmt.Sprint(len(m.commitChoices())), m.commitLines(), m.leftWidth(), m.commitsHeight(), focusColor(m.focus == focusCommits)),
			)
			panes = lipgloss.JoinHorizontal(lipgloss.Top, left, panes)
		}
		if m.sessionPaneVisible() {
			panes = lipgloss.JoinHorizontal(lipgloss.Top, panes, m.renderSessionPane(m.width-m.reviewWidth(), m.panesHeight()))
		}
		if m.modal.open {
			panes = m.renderModal(panes)
		}
		if m.commitInfo {
			panes = m.renderCommitInfo(panes)
		}
	}
	parts := []string{m.tabBar(), panes}
	if m.listHeight() > 0 && !m.help {
		parts = append(parts, box("review comments", fmt.Sprintf("%d", len(m.comments)), m.listLines(), m.width, m.listHeight(), focusColor(m.focus == focusComments)))
	}
	return lipgloss.JoinVertical(lipgloss.Left, append(parts, m.statusLine(), ansiFit(m.footer(), m.width))...)
}

func ansiFit(s string, width int) string {
	return fit(s, width, lipgloss.NewStyle())
}

func focusColor(focused bool) color.Color {
	if focused {
		return colorPrimary
	}
	return nil
}

func box(title, right string, lines []string, width, height int, accent color.Color) string {
	if width < 4 || height < 2 {
		return ""
	}
	border, titleStyle := lipgloss.NewStyle().Foreground(colorRule), dimStyle
	if accent != nil {
		border, titleStyle = lipgloss.NewStyle().Foreground(accent), lipgloss.NewStyle().Foreground(accent)
	}
	inner := width - 2
	head := border.Render("╭─ ") + titleStyle.Render(title) + " "
	tail := ""
	if right != "" {
		tail = " " + dimStyle.Render(right) + " "
	}
	fill := width - lipgloss.Width(head) - lipgloss.Width(tail) - 2
	var heading string
	if fill < 0 && title == "" && right != "" {
		heading = border.Render("╭") + ansiFit(right, width-2) + border.Render("╮")
	} else {
		if fill < 0 {
			tail, fill = "", max(width-lipgloss.Width(head)-2, 0)
		}
		heading = ansiFit(head+border.Render(strings.Repeat("─", fill))+tail+border.Render("─╮"), width)
	}
	out := []string{heading}
	for i := range height - 2 {
		line := ""
		if i < len(lines) {
			line = lines[i]
		}
		out = append(out, border.Render("│")+ansiFit(line, inner)+border.Render("│"))
	}
	out = append(out, border.Render("╰"+strings.Repeat("─", inner)+"╯"))
	return strings.Join(out, "\n")
}

var tabNames = []string{"Agents", "Review", "Pull Request"}

func tabAt(x int, names []string, gap int) int {
	for i, name := range names {
		w := len(name) + 2
		if x >= 0 && x < w {
			return i
		}
		x -= w + gap
	}
	return -1
}

func (m Model) tabBar() string {
	var left string
	for i, name := range tabNames {
		style := dimStyle
		if i == m.tab {
			style = lipgloss.NewStyle().Background(colorPrimary).Foreground(colorOnPrimary)
		}
		left += style.Render(" "+name+" ") + " "
	}
	right := dimStyle.Render("▌ ") + "revhunk"
	bar := ansiFit(left, m.width)
	if gap := m.width - lipgloss.Width(left) - lipgloss.Width(right); gap > 0 {
		bar = left + strings.Repeat(" ", gap) + right
	}
	return lipgloss.JoinVertical(lipgloss.Left, bar, strings.Repeat(" ", m.width))
}

func (m Model) rangeLabel() string {
	switch m.commit {
	case -1:
		return "working tree"
	case 0:
		return "vs " + m.base
	default:
		return m.commits[m.commit-1].Short()
	}
}

func (m Model) fileTotals() (int, int) {
	additions, deletions := 0, 0
	for _, f := range m.files {
		additions += f.Additions
		deletions += f.Deletions
	}
	return additions, deletions
}

func (m Model) explorerHeader() (string, string) {
	additions, deletions := m.fileTotals()
	title := "file explorer"
	totals := counts(additions, deletions, lipgloss.NewStyle())
	selection := dimStyle.Render(fmt.Sprintf(" · %d/%d", min(m.fileCursor+1, len(m.files)), len(m.files)))
	if lipgloss.Width(title)+lipgloss.Width(totals+selection)+8 <= m.leftWidth() {
		return title, totals + selection
	}
	room := max(m.leftWidth()-lipgloss.Width(totals)-8, 0)
	return ansi.Truncate(title, room, "…"), totals
}

func (m Model) commitLines() []string {
	inner := m.leftWidth() - 2
	choices := m.commitChoices()
	lines := make([]string, len(choices))
	for i, choice := range choices {
		var entry string
		switch choice {
		case -1:
			entry = "uncommitted changes"
		case 0:
			entry = "all changes"
		default:
			c := m.commits[choice-1]
			date := relativeDate(c.Date)
			subject := ansi.Truncate(c.Short()+" "+c.Subject, max(inner-lipgloss.Width(date)-4, 1), "…")
			entry = subject + " · " + date
		}
		if choice == m.commit {
			style := lipgloss.NewStyle().Background(colorCursorline).Foreground(colorForeground)
			if m.focus == focusCommits {
				style = style.Foreground(colorPrimary)
			}
			lines[i] = fit(style.Render(" "+entry), inner, style)
			continue
		}
		lines[i] = fit(" "+dimStyle.Render(entry), inner, lipgloss.NewStyle())
	}
	selected := slices.Index(choices, m.commit)
	start := max(selected-(m.commitsHeight()-2)+1, 0)
	return lines[start:]
}

func (m Model) fileOrder() []int {
	var order, reviewed []int
	for i, f := range m.files {
		if m.viewed[f.Path] {
			reviewed = append(reviewed, i)
		} else {
			order = append(order, i)
		}
	}
	return append(order, reviewed...)
}

func (m *Model) selectNextUnreviewed() {
	var before, after []int
	seen := false
	for _, i := range m.fileOrder() {
		switch {
		case i == m.fileCursor:
			seen = true
		case m.viewed[m.files[i].Path]:
		case seen:
			after = append(after, i)
		default:
			before = append(before, i)
		}
	}
	switch {
	case len(after) > 0:
		m.selectFile(after[0])
	case len(before) > 0:
		m.selectFile(before[len(before)-1])
	}
}

func (m *Model) stepFile(step int) {
	order := m.fileOrder()
	if pos := slices.Index(order, m.fileCursor); pos >= 0 {
		m.selectFile(order[min(max(pos+step, 0), len(order)-1)])
	}
}

func (m Model) fileLines() ([]string, []int) {
	if m.loading {
		return []string{dimStyle.Render(" loading…")}, nil
	}
	if len(m.files) == 0 {
		return []string{dimStyle.Render(" no changes")}, nil
	}
	inner := m.leftWidth() - 2
	var lines []string
	var files []int
	selected, lastDir, inReview := 0, "", false
	for _, i := range m.fileOrder() {
		f := m.files[i]
		dir, name, indent := path.Dir(f.Path), f.Path, " "
		switch {
		case m.viewed[f.Path]:
			if !inReview {
				lines = append(lines, "", " "+primaryStyle.Render("Reviewed"))
				files = append(files, -1, -1)
				inReview = true
			}
		case dir != ".":
			name, indent = path.Base(f.Path), "   "
			if dir != lastDir {
				lines = append(lines, " "+dimStyle.Render(dir+"/"))
				files = append(files, -1)
			}
			lastDir = dir
		default:
			lastDir = dir
		}
		base := lipgloss.NewStyle()
		if i == m.fileCursor {
			base = base.Background(colorCursorline)
			selected = len(lines)
		}
		mark := " "
		if m.viewed[f.Path] {
			mark = iconCheck
		}
		bar, nameColor := base.Render(indent), colorForeground
		if i == m.fileCursor {
			bar, nameColor = base.Foreground(colorPrimary).Render("▌"+indent[1:]), colorPrimary
		}
		left := bar + statusStyle(f.Status).Inherit(base).Render(statusLetter(f.Status)) + base.Foreground(nameColor).Render(" "+name)
		right := base.Render(" ") + counts(f.Additions, f.Deletions, base) + base.Foreground(colorAdd).Render(" "+mark+" ")
		gap := inner - lipgloss.Width(left) - lipgloss.Width(right)
		lines = append(lines, fit(left+base.Render(strings.Repeat(" ", max(gap, 0))), inner-lipgloss.Width(right), base)+right)
		files = append(files, i)
	}
	start := max(selected-max(m.panesHeight()-m.commitsHeight()-2, 1)+1, 0)
	return lines[start:], files[start:]
}

func (m Model) diffLines() []string {
	switch {
	case m.loading:
		return []string{dimStyle.Render(" loading…")}
	case m.err != nil && len(m.files) == 0:
		return []string{errorStyle.Render(" " + m.err.Error())}
	case len(m.files) == 0:
		return []string{dimStyle.Render(" no changes between " + m.base + " and " + m.svc.Branch())}
	}
	width := m.diffWidth()
	end := min(m.offset+m.diffHeight(), len(m.rows))
	lines := make([]string, 0, end-m.offset)
	from, to := -1, -1
	if m.anchor >= 0 {
		from, to = min(m.anchor, m.cursor), max(m.anchor, m.cursor)
	}
	var editor []string
	for i := m.offset; i < end; i++ {
		r := m.rows[i]
		cursor := i == m.cursor && m.focus == focusDiff
		if r.part > 0 {
			line := i - r.part
			selected := line >= from && line <= to && r.file == m.rows[m.cursor].file
			lines = append(lines, renderLine(m.lines[r.file][r.line], markMatches(m.tokens[r.file][r.line], m.query), width, r.part, line == m.cursor && m.focus == focusDiff, selected))
			continue
		}
		switch r.kind {
		case rowFile:
			p := m.files[r.file].Path
			lines = append(lines, renderFileHeader(m.files[r.file], m.viewed[p], m.viewed[p] || m.collapsed[p], cursor, width))
		case rowHunk:
			lines = append(lines, renderHunk(m.lines[r.file][r.line].Text, width, cursor))
		case rowLine:
			selected := i >= from && i <= to && r.file == m.rows[m.cursor].file
			lines = append(lines, renderLine(m.lines[r.file][r.line], markMatches(m.tokens[r.file][r.line], m.query), width, 0, cursor, selected))
		case rowText:
			if r.editor == 0 {
				lines = append(lines, r.text)
				continue
			}
			if editor == nil {
				editor = m.editorLines()
			}
			lines = append(lines, editor[min(r.editor, len(editor))-1])
		}
	}
	return lines
}

func (m Model) modeChip() string {
	name, c := "NORMAL", colorPrimary
	switch {
	case m.editing && m.editor.visual, m.modal.open && m.modal.mode() == "visual":
		name, c = "VISUAL", colorThread
	case (m.tab == tabSessions || m.sessionPaneVisible()) && m.sessions.typing, m.editing && !m.editor.normal, m.modal.open && (m.modal.mode() == "insert" || m.modal.mode() == "" && m.modal.field() >= 0 && !m.modal.normal):
		name, c = "INSERT", colorAdd
	case m.searching:
		name, c = "SEARCH", colorNote
	case m.anchor >= 0:
		name, c = "VISUAL", colorThread
	}
	return lipgloss.NewStyle().Foreground(colorOnPrimary).Background(c).Render(" " + name + " ")
}

func (m Model) statusLine() string {
	left := m.modeChip() + " " + primaryStyle.Render(iconBranch+" ") + m.svc.Branch()
	if m.searching || m.query != "" {
		count := dimStyle.Render(fmt.Sprintf("  %d/%d", m.matchPosition(), len(m.matches)))
		if len(m.matches) == 0 && m.query != "" {
			count = errorStyle.Render("  no matches")
		}
		cursor := ""
		if m.searching {
			cursor = primaryStyle.Render("▌")
		}
		left += "  " + primaryStyle.Render(label(m.keys.Search)) + m.query + cursor + count
	}
	viewed := 0
	for _, f := range m.files {
		if m.viewed[f.Path] {
			viewed++
		}
	}
	counts := dimStyle.Render(fmt.Sprintf("%d comments · %d/%d viewed ", len(m.comments), viewed, len(m.files)))
	return statusBar(left, m.statusMessage(m.width-lipgloss.Width(left)-lipgloss.Width(counts)-5), counts, m.width)
}

func statusBar(left, message, right string, width int) string {
	if message != "" {
		right = message + "   " + right
	}
	line := ansiFit(left, width)
	if gap := width - lipgloss.Width(left) - lipgloss.Width(right); gap > 0 {
		line = left + strings.Repeat(" ", gap) + right
	}
	bar := lipgloss.NewStyle().Background(colorRule).Foreground(colorForeground)
	on := bar.Render(" ")
	on = on[:strings.Index(on, " ")]
	return bar.Width(width).Render(strings.ReplaceAll(line, "\x1b[m", "\x1b[m"+on))
}

func (m Model) footer() string {
	switch {
	case m.modal.open:
		return hints(m.modalHints())
	case m.editing:
		return hints(m.keys.editorHints(m.editor.mode()))
	case m.searching:
		return hints(m.keys.searchHints())
	case m.anchor >= 0:
		return hints(m.keys.rangeHints())
	case m.commitInfo:
		return hints([]hint{{desc: "close", keys: []key.Binding{m.keys.Cancel}}})
	case m.focus == focusComments:
		return hints(m.withEdit(m.keys.listHints()))
	}
	main := m.keys.mainHints()
	if m.diffBranches != nil || m.pr.Number > 0 {
		desc := "base"
		if m.pr.Number > 0 {
			desc = "target"
		}
		main = append(main, hint{desc: desc, keys: []key.Binding{m.keys.ChangeBase}})
	}
	if m.pr.Number > 0 {
		main = append(main, hint{desc: "actions", keys: []key.Binding{m.keys.Actions}})
	}
	return hints(m.withEdit(main))
}

func (m Model) helpLines() []string {
	var lines []string
	var breaks []int
	for i, sec := range m.keys.helpSections() {
		if i > 0 {
			breaks = append(breaks, len(lines))
			lines = append(lines, "")
		}
		lines = append(lines, "  "+dimStyle.Render(sec.title))
		for _, h := range sec.hints {
			keys := h.text(true)
			if keys == "" {
				continue
			}
			lines = append(lines, "  "+primaryStyle.Render(keys)+strings.Repeat(" ", max(12-lipgloss.Width(keys), 1))+h.desc)
		}
	}
	if len(lines) <= m.panesHeight()-2 || len(breaks) == 0 {
		return lines
	}
	split := breaks[0]
	for _, b := range breaks {
		if max(b, len(lines)-b-1) < max(split, len(lines)-split-1) {
			split = b
		}
	}
	left, right := lines[:split], lines[split+1:]
	if max(len(left), len(right)) > m.panesHeight()-2 {
		left = slices.DeleteFunc(slices.Clone(left), func(line string) bool { return line == "" })
		right = slices.DeleteFunc(slices.Clone(right), func(line string) bool { return line == "" })
	}
	half := (m.width - 2) / 2
	out := make([]string, max(len(left), len(right)))
	for i := range out {
		if i < len(left) {
			out[i] = fit(left[i], half, lipgloss.NewStyle())
		} else {
			out[i] = strings.Repeat(" ", half)
		}
		if i < len(right) {
			out[i] += right[i]
		}
	}
	return out
}
