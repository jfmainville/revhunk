package tui

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/jfmainville/revhunk/internal/review"
)

type panesMsg struct {
	panes []review.AgentPane
	send  bool
	err   error
}

func (m Model) WithAgentManager(manager func(string) review.Agent) Model {
	m.svc = m.svc.WithAgent(manager(m.root))
	return m
}

func (m Model) WithAgentReview(open func(context.Context, string, string) (Model, error)) Model {
	m.agentManager.openReview = open
	return m
}

type agentReviewMsg struct {
	model      Model
	pane       review.AgentPane
	generation uint64
	err        error
}

type agentManagerState struct {
	panes      []review.AgentPane
	available  []review.AgentKind
	selected   int
	loading    bool
	refreshing bool
	generation uint64
	openReview func(context.Context, string, string) (Model, error)
}

type agentListMsg struct {
	panes      []review.AgentPane
	generation uint64
	err        error
}

type agentTickMsg uint64

type agentStartedMsg struct {
	pane review.AgentPane
	err  error
}

type agentPromptMsg struct {
	pane    review.AgentPane
	panes   []review.AgentPane
	text    string
	name    string
	missing bool
	err     error
}

type agentPromptPanesMsg struct {
	panes []review.AgentPane
	err   error
}

func (m Model) WithAgent(name string, save func(string) error) Model {
	m.agent, m.saveAgent = name, save
	return m
}

func (m Model) listPanes(send bool) tea.Cmd {
	svc, root, target := m.svc, m.root, m.reviewPane
	return func() tea.Msg {
		panes, err := svc.AgentPanes(context.Background())
		panes = panesForRoot(panes, root)
		if err == nil && send && target.ID != "" {
			panes = slices.DeleteFunc(panes, func(p review.AgentPane) bool { return p.ID != target.ID || p.Session != target.Session })
			if len(panes) == 0 {
				err = fmt.Errorf("selected agent %s is no longer active; nothing was sent", target.Name)
			}
		}
		return panesMsg{panes: panes, send: send, err: err}
	}
}

func panesForRoot(panes []review.AgentPane, root string) []review.AgentPane {
	return slices.DeleteFunc(slices.Clone(panes), func(p review.AgentPane) bool {
		if root == "" {
			return false
		}
		if p.Worktree != "" {
			return p.Worktree != root
		}
		return p.Directory != "" && p.Directory != root && !strings.HasPrefix(p.Directory, root+string(filepath.Separator))
	})
}

func (m Model) promptAgentPanes() tea.Cmd {
	svc := m.svc
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		panes, err := svc.AgentPanes(ctx)
		return agentPromptPanesMsg{panes: panes, err: err}
	}
}

func (m *Model) openAgentPrompt(panes []review.AgentPane) tea.Cmd {
	if len(panes) == 0 {
		m.warning = "no agent is open in this session, start one with N in the Agents tab"
		return nil
	}
	cmd := m.openModal(modalAgentPrompt, review.PullRequest{})
	choices := make([]string, len(panes))
	for i, pane := range panes {
		name, state, title := pane.Name, pane.State, pane.Title
		if name == "" {
			name = pane.ID
		}
		if state == "" {
			state = "unknown"
		}
		if title == "" {
			title = pane.ID
		}
		choices[i] = name + " · " + state + " · " + ansi.Truncate(title, 34, "…")
	}
	m.modal.panes = slices.Clone(panes)
	m.modal.drops = []drop{{name: "agent", choices: choices, searchable: true}}
	m.modal.title = "send a prompt"
	m.modal.area.Placeholder = "what should the agent do?"
	m.modal.area.SetHeight(max(min(6, m.panesHeight()-10), 1))
	selected := -1
	if m.tab == tabAgents && m.agentManager.selected >= 0 && m.agentManager.selected < len(m.agentManager.panes) {
		current := m.agentManager.panes[m.agentManager.selected]
		selected = slices.IndexFunc(panes, func(pane review.AgentPane) bool { return pane.ID == current.ID && pane.Session == current.Session })
	}
	if selected < 0 {
		selected = slices.IndexFunc(panes, func(pane review.AgentPane) bool { return pane.Name != "" && strings.EqualFold(pane.Name, m.agent) })
	}
	if selected >= 0 {
		m.modal.drops[0].choice = selected
	}
	m.modal.setFocus(1)
	return cmd
}

func (m *Model) showAgents() tea.Cmd {
	m.tab = tabAgents
	m.agentManager.generation++
	m.agentManager.loading, m.agentManager.refreshing = true, false
	return tea.Batch(m.refreshAgents(), m.listAvailableAgents(), m.agentTick())
}

func (m *Model) refreshAgents() tea.Cmd {
	if m.agentManager.refreshing {
		return nil
	}
	m.agentManager.refreshing = true
	svc, generation := m.svc, m.agentManager.generation
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		panes, err := svc.AgentPanes(ctx)
		return agentListMsg{panes: panes, generation: generation, err: err}
	}
}

func (m Model) agentTick() tea.Cmd {
	generation := m.agentManager.generation
	return tea.Tick(2*time.Second, func(time.Time) tea.Msg { return agentTickMsg(generation) })
}

func (m *Model) applyAgentList(msg agentListMsg) {
	if msg.generation != m.agentManager.generation || m.tab != tabAgents {
		return
	}
	m.agentManager.loading, m.agentManager.refreshing = false, false
	if msg.err != nil {
		m.err = msg.err
		return
	}
	var selected review.AgentPane
	if m.agentManager.selected < len(m.agentManager.panes) {
		selected = m.agentManager.panes[m.agentManager.selected]
	}
	incoming := review.DeduplicateAgentPanes(msg.panes)
	previous := m.agentManager.panes
	merged := make([]review.AgentPane, 0, len(incoming))
	for _, pane := range incoming {
		if i := slices.IndexFunc(previous, func(old review.AgentPane) bool {
			return old.ID == pane.ID && old.Session == pane.Session
		}); i >= 0 {
			if pane.Title == "" {
				pane.Title = previous[i].Title
			}
			if pane.State == "" {
				pane.State = previous[i].State
			}
			if pane.Model == "" {
				pane.Model = previous[i].Model
			}
		}
		merged = append(merged, pane)
	}
	m.agentManager.panes = merged
	if i := slices.IndexFunc(m.agentManager.panes, func(p review.AgentPane) bool {
		return p.ID == selected.ID && p.Session == selected.Session
	}); i >= 0 {
		m.agentManager.selected = i
	} else {
		m.agentManager.selected = min(m.agentManager.selected, max(len(m.agentManager.panes)-1, 0))
	}
}

func (m Model) listAvailableAgents() tea.Cmd {
	svc := m.svc
	return func() tea.Msg {
		kinds, err := svc.AgentKinds(context.Background())
		return agentKindsMsg{kinds: kinds, err: err}
	}
}

type agentKindsMsg struct {
	kinds []review.AgentKind
	err   error
}

func (m *Model) applyAgentKinds(msg agentKindsMsg) {
	if msg.err != nil {
		m.err = msg.err
		return
	}
	m.agentManager.available = msg.kinds
}

func (m *Model) applyPanes(msg panesMsg) tea.Cmd {
	m.notice = ""
	if msg.err != nil {
		m.err = msg.err
		return nil
	}
	if m.tab == tabAgents {
		m.agentManager.loading = false
		active := make([]review.AgentPane, 0, len(msg.panes))
		for _, pane := range msg.panes {
			if pane.ID != "" {
				active = append(active, pane)
			}
		}
		m.agentManager.panes = active
		m.agentManager.selected = min(m.agentManager.selected, max(len(active)-1, 0))
	}
	pane, ok := review.PreferredPane(msg.panes, m.agent)
	if msg.send && len(msg.panes) <= 1 {
		if len(msg.panes) == 1 {
			pane = msg.panes[0]
		} else {
			pane = review.AgentPane{}
		}
		ok = true
	}
	switch {
	case msg.send && ok:
		return m.sendTo(pane)
	case len(msg.panes) == 0:
		m.warning = "no agent is open in this session"
		if m.agent != "" {
			m.warning = fmt.Sprintf("the default agent %s is not open in this session", m.agent)
		}
		if msg.send {
			m.warning += ", nothing was sent"
		}
		return nil
	}
	d := modalState{open: true, kind: modalAgents, panes: msg.panes, send: msg.send, title: "default agent for comments"}
	d.normal = true
	if msg.send {
		d.title = fmt.Sprintf("send %d comments to", m.unsent())
	}
	if m.agent != "" && !ok {
		d.warning = fmt.Sprintf("the default agent %s is not open, pick another", m.agent)
	}
	d.cursor = max(slices.IndexFunc(msg.panes, func(p review.AgentPane) bool { return strings.EqualFold(p.Name, m.agent) }), 0)
	m.modal = d
	return nil
}

func agentWorktree(pane review.AgentPane) string {
	if pane.Worktree != "" {
		return pane.Worktree
	}
	return pane.Directory
}

func agentStatus(state string) string {
	state = strings.Join(strings.Fields(ansi.Strip(state)), " ")
	if state == "" {
		state = "unknown"
	}
	color := colorDim
	switch strings.ToLower(state) {
	case "working", "running":
		color = colorPrimary
	case "idle", "done", "completed":
		color = colorAdd
	case "blocked", "needs_input", "waiting":
		color = colorError
	case "error", "errored", "failed":
		color = colorDel
	}
	state = strings.ReplaceAll(state, "_", " ")
	return lipgloss.NewStyle().Background(color).Foreground(colorOnPrimary).Render(" " + ansi.Truncate(state, 11, "…") + " ")
}

func agentColumnStyle(index int) lipgloss.Style {
	if index == 1 || index == 2 {
		return lipgloss.NewStyle().Foreground(colorForeground)
	}
	return dimStyle
}

func (m Model) agentLines() []string {
	widths := []int{13, 48, 16, 14, 32, 16}
	minimum := []int{13, 22, 8, 8, 18, 12}
	available := max(m.width-4, 0)
	total := func() int {
		n, columns := 0, 0
		for _, width := range widths {
			if width > 0 {
				n += width
				columns++
			}
		}
		return n + max(columns-1, 0)*2
	}
	for _, i := range []int{5, 3, 2, 1, 4} {
		for total() > available && widths[i] > minimum[i] {
			widths[i]--
		}
	}
	for _, i := range []int{5, 1, 3, 2, 4} {
		if total() > available {
			widths[i] = 0
		}
	}
	for total() > available && widths[1] > 1 {
		widths[1]--
	}
	columns := func(values []string, header bool) string {
		var cells []string
		for i, value := range values {
			if widths[i] == 0 {
				continue
			}
			style := dimStyle
			if !header {
				style = agentColumnStyle(i)
			}
			cells = append(cells, cell(value, widths[i], false, style))
		}
		return strings.Join(cells, "  ")
	}
	lines := []string{"  " + columns([]string{"status", "description", "agent", "worktree", "branch", "model / pane"}, true)}
	rows := max((m.panesHeight()-3)/3, 1)
	first := max(m.agentManager.selected-rows+1, 0)
	for i := first; i < min(first+rows, len(m.agentManager.panes)); i++ {
		pane := m.agentManager.panes[i]
		bar := "  "
		if i == m.agentManager.selected {
			bar = primaryStyle.Render("▌ ")
		}
		dir, detail, title, branch := pane.Worktree, pane.Model, pane.Title, pane.Branch
		if dir == "" {
			dir = pane.Directory
		}
		if dir == "" {
			dir = "—"
		} else {
			dir = filepath.Base(dir)
		}
		if detail == "" {
			detail = pane.ID
		}
		if title == "" {
			title = "—"
		}
		if branch == "" {
			branch = "—"
		}
		values := []string{agentStatus(pane.State), ansi.Strip(title), ansi.Strip(pane.Name), ansi.Strip(dir), ansi.Strip(branch), ansi.Strip(detail)}
		lines = append(lines, "", bar+columns(values, false), "")
	}
	return lines
}

func (m Model) renderAgents() string {
	var lines []string
	switch {
	case m.help:
		lines = m.helpLines()
	case m.agentManager.loading && len(m.agentManager.panes) == 0:
		lines = []string{dimStyle.Render(" loading active agents…")}
	case len(m.agentManager.panes) == 0:
		lines = []string{dimStyle.Render(" no active agents in this repository")}
	default:
		lines = m.agentLines()
	}
	title := "agents"
	if m.help {
		title = "help · " + label(m.keys.Cancel) + " closes"
	}
	pane := box(title, fmt.Sprint(len(m.agentManager.panes)), lines, m.width, m.panesHeight(), colorPrimary)
	if m.modal.open {
		pane = m.renderModal(pane)
	}
	footer := hints([]hint{{desc: "move", keys: []key.Binding{m.keys.Down, m.keys.Up}}, {desc: "prompt", keys: []key.Binding{m.keys.AgentPrompt}}, {desc: "prompt any", keys: []key.Binding{m.keys.PromptAnyAgent}}, {desc: "start", keys: []key.Binding{m.keys.AgentStart}}, {desc: "focus", keys: []key.Binding{m.keys.Open}}, {desc: "interrupt", keys: []key.Binding{m.keys.AgentInterrupt}}, {desc: "review", keys: []key.Binding{m.keys.AgentReview}}, {desc: "help", keys: []key.Binding{m.keys.Help}}})
	if m.modal.open {
		footer = hints(m.modalHints())
	}
	return lipgloss.JoinVertical(lipgloss.Left, m.tabBar(), pane, m.statusLine(), ansiFit(footer, m.width))
}

func (m Model) agentsMouse(msg tea.Msg) (tea.Model, tea.Cmd) {
	if m.help || m.modal.open || len(m.agentManager.panes) == 0 {
		return m, nil
	}
	switch msg := msg.(type) {
	case tea.MouseWheelMsg:
		if msg.Y >= paneTop && msg.Y < paneTop+m.panesHeight() {
			if msg.Button == tea.MouseWheelDown {
				m.agentManager.selected = min(m.agentManager.selected+3, len(m.agentManager.panes)-1)
			}
			if msg.Button == tea.MouseWheelUp {
				m.agentManager.selected = max(m.agentManager.selected-3, 0)
			}
		}
	case tea.MouseClickMsg:
		if msg.Button == tea.MouseLeft && msg.Y >= paneTop+2 && msg.Y < paneTop+m.panesHeight()-1 {
			rows := max((m.panesHeight()-3)/3, 1)
			first := max(m.agentManager.selected-rows+1, 0)
			i := first + (msg.Y-paneTop-2)/3
			if i < len(m.agentManager.panes) {
				m.agentManager.selected = i
			}
		}
	}
	return m, nil
}

func (m Model) updateAgentList(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	key, k := msg.String(), m.keys
	if m.help {
		if is(key, k.Cancel) || is(key, k.Help) {
			m.help = false
		}
		return m, nil
	}
	switch {
	case is(key, k.Quit), is(key, k.ForceQuit):
		return m, tea.Quit
	case is(key, k.Help):
		m.help = true
	case is(key, k.Down):
		m.agentManager.selected = min(m.agentManager.selected+1, max(len(m.agentManager.panes)-1, 0))
	case is(key, k.Up):
		m.agentManager.selected = max(m.agentManager.selected-1, 0)
	case is(key, k.AgentStart):
		if len(m.agentManager.available) == 0 {
			m.warning = "no supported agent executables found"
			return m, nil
		}
		choices := make([]string, len(m.agentManager.available))
		for i, kind := range m.agentManager.available {
			choices[i] = kind.Name + " (" + kind.ID + ")"
		}
		m.modal = modalState{open: true, kind: modalStartAgent, title: "start an agent", drops: []drop{{name: "agent", choices: choices, searchable: true}}}
		return m, m.modal.setFocus(0)
	case is(key, k.AgentPrompt):
		if len(m.agentManager.panes) == 0 {
			m.warning = "select an active agent first"
			return m, nil
		}
		pane := m.agentManager.panes[m.agentManager.selected]
		cmd := m.openModal(modalAgentPrompt, review.PullRequest{})
		m.modal.panes = []review.AgentPane{pane}
		m.modal.title = "prompt · " + ansi.Strip(pane.Name)
		return m, cmd
	case is(key, k.AgentReview):
		if len(m.agentManager.panes) == 0 {
			m.warning = "select an active agent first"
			return m, nil
		}
		pane := m.agentManager.panes[m.agentManager.selected]
		dir := agentWorktree(pane)
		if dir == "" || m.agentManager.openReview == nil {
			m.warning = "the agent's worktree is unavailable"
			return m, nil
		}
		open, base, generation := m.agentManager.openReview, m.base, m.agentManager.generation
		return m, func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			model, err := open(ctx, dir, base)
			return agentReviewMsg{model: model, pane: pane, generation: generation, err: err}
		}
	case is(key, k.Open), is(key, k.AgentInterrupt):
		if len(m.agentManager.panes) == 0 {
			m.warning = "select an active agent first"
			return m, nil
		}
		pane := m.agentManager.panes[m.agentManager.selected]
		svc := m.svc
		interrupt := is(key, k.AgentInterrupt)
		return m, func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			if interrupt {
				return actionMsg{notice: "interrupted " + pane.Name, err: svc.InterruptAgent(ctx, pane)}
			}
			return actionMsg{err: svc.FocusAgent(ctx, pane)}
		}
	}
	return m, nil
}

func (m Model) updateAgents(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	key, k, d := msg.String(), m.keys, &m.modal
	switch {
	case is(key, k.PickDown), is(key, k.Down):
		d.cursor = min(d.cursor+1, len(d.panes)-1)
	case is(key, k.PickUp), is(key, k.Up):
		d.cursor = max(d.cursor-1, 0)
	case is(key, k.Open):
		pane, send := d.panes[d.cursor], d.send
		m.modal = modalState{}
		return m, m.pickAgent(pane, send)
	}
	return m, nil
}

func (m *Model) pickAgent(pane review.AgentPane, send bool) tea.Cmd {
	m.agent = pane.Name
	save := m.saveAgent
	remember := func() tea.Msg {
		if err := save(pane.Name); err != nil {
			return actionMsg{err: fmt.Errorf("save %s as the default agent: %w", pane.Name, err)}
		}
		return nil
	}
	if !send {
		m.notice = pane.Name + " is now the default agent for comments"
		return remember
	}
	return tea.Batch(remember, m.sendTo(pane))
}
