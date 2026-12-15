package tui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/textarea"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/jfmainville/revhunk/internal/harness"
	"github.com/jfmainville/revhunk/internal/review"
)

type sessionsState struct {
	connect                                                         func(context.Context) (harness.Client, error)
	worktrees                                                       func(context.Context) ([]string, error)
	createWorktree                                                  func(context.Context, string, string) (string, error)
	review                                                          func(context.Context, string, string, string) (Model, error)
	reference                                                       func(context.Context, string) (string, error)
	resolve                                                         func(context.Context, string, string) (string, error)
	fallback                                                        func(string) review.Agent
	client                                                          harness.Client
	trees                                                           []string
	directory                                                       string
	list                                                            []harness.Session
	selected                                                        string
	messages                                                        []harness.Message
	changes                                                         []harness.Change
	permissions                                                     []harness.Permission
	forms                                                           []harness.Form
	choices                                                         []harness.Agent
	choice                                                          int
	input                                                           textarea.Model
	drafts                                                          map[string]string
	typing, binding, creatingTree, loading, detailsLoading, sending bool
	conversationFocus                                               bool
	scroll                                                          int
	generation                                                      uint64
}

type sessionsLoadedMsg struct {
	generation uint64
	client     harness.Client
	trees      []string
	list       []harness.Session
	err        error
}

type sessionDetailsMsg struct {
	generation  uint64
	id          string
	messages    []harness.Message
	changes     []harness.Change
	changeErr   error
	permissions []harness.Permission
	forms       []harness.Form
	err         error
}

type sessionAgentsMsg struct {
	generation uint64
	id         string
	agents     []harness.Agent
	err        error
}

type sessionTickMsg uint64

type sessionActionMsg struct {
	generation       uint64
	id, text, notice string
	boundRef         string
	worktree         string
	created          harness.Session
	err              error
}

type worktreeReviewMsg struct {
	directory, owner, sessionID, ref string
	model                            Model
	err                              error
}

type reviewConnectMsg struct {
	directory string
	client    harness.Client
	err       error
}

func (m Model) WithHarness(connect func(context.Context) (harness.Client, error), worktrees func(context.Context) ([]string, error), createWorktree func(context.Context, string, string) (string, error), reference func(context.Context, string) (string, error), resolve func(context.Context, string, string) (string, error), openReview func(context.Context, string, string, string) (Model, error), fallback func(string) review.Agent) Model {
	m.sessions.connect, m.sessions.worktrees, m.sessions.review, m.sessions.createWorktree = connect, worktrees, openReview, createWorktree
	m.sessions.reference, m.sessions.resolve, m.sessions.fallback = reference, resolve, fallback
	m.sessions.directory = m.root
	m.sessions.input = newTextarea()
	m.sessions.input.Placeholder = "Ask the agent, or type /skill <name>"
	m.sessions.input.SetHeight(3)
	return m
}

func (m Model) sessionReviewAgent(client harness.Client, dir, ref string) review.Agent {
	var fallback review.Agent
	if m.sessions.fallback != nil {
		fallback = m.sessions.fallback(dir)
	}
	return harness.ReviewAgent{Client: client, Directory: dir, Ref: ref, Reference: m.sessions.reference, Fallback: fallback}
}

func (m *Model) showSessions() tea.Cmd {
	m.tab = tabSessions
	m.resizeSessionInput()
	m.sessions.generation++
	m.sessions.loading, m.sessions.detailsLoading = false, false
	return tea.Batch(m.loadSessions(), m.sessionsTick())
}

func (m *Model) showReview() tea.Cmd {
	m.tab = tabAgent
	m.leaveSessionInput()
	if m.reviewRef == "" {
		return nil
	}
	m.sessions.generation++
	m.sessions.loading, m.sessions.detailsLoading = false, false
	m.resizeSessionInput()
	m.rendered = map[int][]string{}
	m.relayout()
	return tea.Batch(m.loadSessions(), m.sessionsTick())
}

func (m Model) sessionsTick() tea.Cmd {
	generation := m.sessions.generation
	return tea.Tick(2*time.Second, func(time.Time) tea.Msg { return sessionTickMsg(generation) })
}

func (m *Model) loadSessions() tea.Cmd {
	if m.sessions.loading || m.sessions.connect == nil || m.sessions.worktrees == nil {
		return nil
	}
	m.sessions.loading = true
	generation, client, connect, worktrees, root := m.sessions.generation, m.sessions.client, m.sessions.connect, m.sessions.worktrees, m.root
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		msg := sessionsLoadedMsg{generation: generation, client: client}
		if msg.client == nil {
			msg.client, msg.err = connect(ctx)
			if msg.err != nil {
				return msg
			}
		}
		msg.trees, msg.err = worktrees(ctx)
		if msg.err != nil {
			return msg
		}
		msg.list, msg.err = msg.client.ProjectSessions(ctx, root)
		return msg
	}
}

func (m *Model) applySessions(msg sessionsLoadedMsg) tea.Cmd {
	if msg.generation != m.sessions.generation {
		return nil
	}
	m.sessions.loading = false
	if msg.err != nil {
		m.err = msg.err
		return nil
	}
	m.sessions.client, m.sessions.trees, m.sessions.list = msg.client, msg.trees, msg.list
	if !slices.Contains(msg.trees, m.sessions.directory) && len(msg.trees) > 0 {
		m.sessions.directory = msg.trees[0]
	}
	if m.sessions.selected != "" && !slices.ContainsFunc(msg.list, func(s harness.Session) bool { return s.ID == m.sessions.selected }) {
		m.sessions.drafts = maps.Clone(m.sessions.drafts)
		if m.sessions.drafts == nil {
			m.sessions.drafts = map[string]string{}
		}
		m.sessions.drafts[m.sessions.selected] = m.sessions.input.Value()
		m.sessions.input.Reset()
		m.sessions.selected = ""
		m.sessions.messages, m.sessions.changes, m.sessions.permissions, m.sessions.forms = nil, nil, nil, nil
	}
	if m.sessions.selected == "" {
		for _, s := range msg.list {
			if s.Directory == m.sessions.directory {
				m.sessions.selected = s.ID
				m.sessions.input.SetValue(m.sessions.drafts[s.ID])
				break
			}
		}
		if m.sessions.selected == "" && len(msg.list) > 0 {
			m.sessions.selected = msg.list[0].ID
			m.sessions.input.SetValue(m.sessions.drafts[msg.list[0].ID])
		}
	}
	m.svc = m.svc.WithAgent(m.sessionReviewAgent(msg.client, m.root, m.reviewRef))
	return m.loadSessionDetails()
}

func (m Model) selectedSession() (harness.Session, bool) {
	for _, session := range m.sessions.list {
		if session.ID == m.sessions.selected {
			return session, true
		}
	}
	return harness.Session{}, false
}

func (m *Model) loadSessionDetails() tea.Cmd {
	session, ok := m.selectedSession()
	if !ok || m.sessions.client == nil || m.sessions.detailsLoading {
		return nil
	}
	m.sessions.detailsLoading = true
	client, generation := m.sessions.client, m.sessions.generation
	available := slices.Contains(m.sessions.trees, session.Directory)
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		msg := sessionDetailsMsg{generation: generation, id: session.ID}
		if msg.messages, msg.err = client.Messages(ctx, session.Directory, session.ID); msg.err != nil {
			return msg
		}
		if available {
			if msg.permissions, msg.err = client.Permissions(ctx, session.Directory, session.ID); msg.err != nil {
				return msg
			}
			msg.forms, msg.err = client.Forms(ctx, session.Directory, session.ID)
		}
		if msg.err == nil && slices.ContainsFunc(msg.messages, func(m harness.Message) bool { return m.Role == "user" }) {
			msg.changes, msg.changeErr = client.Changes(ctx, session.Directory, session.ID)
		}
		return msg
	}
}

func (m *Model) applySessionDetails(msg sessionDetailsMsg) {
	if msg.generation != m.sessions.generation || msg.id != m.sessions.selected {
		return
	}
	m.sessions.detailsLoading = false
	if msg.err != nil {
		m.err = msg.err
		return
	}
	width := m.width - m.sessionWidth() - 2
	if m.sessionPaneVisible() {
		width = m.width - m.reviewWidth() - 2
	}
	before := len(m.sessionTranscript(width))
	m.sessions.messages, m.sessions.changes, m.sessions.permissions, m.sessions.forms = msg.messages, msg.changes, msg.permissions, msg.forms
	if m.sessions.scroll > 0 {
		m.sessions.scroll = max(m.sessions.scroll+len(m.sessionTranscript(width))-before, 0)
		m.scrollSession(0)
	}
	if msg.changeErr != nil {
		m.warning = "could not load session changes: " + msg.changeErr.Error()
	}
}

func (m *Model) selectSession(delta int) tea.Cmd {
	if len(m.sessions.list) == 0 {
		return nil
	}
	i := slices.IndexFunc(m.sessions.list, func(s harness.Session) bool { return s.ID == m.sessions.selected })
	i = min(max(i+delta, 0), len(m.sessions.list)-1)
	id := m.sessions.list[i].ID
	if id == m.sessions.selected {
		return nil
	}
	m.sessions.drafts = maps.Clone(m.sessions.drafts)
	if m.sessions.drafts == nil {
		m.sessions.drafts = map[string]string{}
	}
	m.sessions.drafts[m.sessions.selected] = m.sessions.input.Value()
	m.sessions.input.SetValue(m.sessions.drafts[id])
	m.sessions.selected, m.sessions.scroll = id, 0
	m.sessions.messages, m.sessions.changes, m.sessions.permissions, m.sessions.forms = nil, nil, nil, nil
	m.sessions.detailsLoading = false
	return m.loadSessionDetails()
}

func (m *Model) listSubagents() tea.Cmd {
	session, ok := m.selectedSession()
	if !ok || m.sessions.client == nil || m.sessions.sending {
		return nil
	}
	if session.Ref == "" {
		m.warning = "associate the parent session with a branch first using r"
		return nil
	}
	client, generation := m.sessions.client, m.sessions.generation
	m.sessions.sending = true
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		agents, err := client.Agents(ctx, session.Directory)
		return sessionAgentsMsg{generation: generation, id: session.ID, agents: agents, err: err}
	}
}

func (m *Model) applySubagents(msg sessionAgentsMsg) tea.Cmd {
	m.sessions.sending = false
	if msg.generation != m.sessions.generation {
		return nil
	}
	if msg.id != m.sessions.selected {
		return nil
	}
	if msg.err != nil {
		m.err = msg.err
		return nil
	}
	if len(msg.agents) == 0 {
		m.warning = "no subagents are available in this worktree"
		return nil
	}
	if len(msg.agents) == 1 {
		return m.createSession(true, msg.agents[0].ID)
	}
	m.sessions.choices, m.sessions.choice, m.sessions.scroll = msg.agents, 0, 0
	return nil
}

func (m *Model) createSession(child bool, agent string) tea.Cmd {
	if m.sessions.client == nil || m.sessions.reference == nil || m.sessions.sending {
		return nil
	}
	dir, parent, parentRef := m.sessions.directory, "", ""
	if child {
		session, ok := m.selectedSession()
		if !ok {
			m.warning = "select a session first"
			return nil
		}
		dir, parent, parentRef = session.Directory, session.ID, session.Ref
		if parentRef == "" {
			m.warning = "associate the parent session with a branch first using r"
			return nil
		}
	}
	if !slices.Contains(m.sessions.trees, dir) {
		m.warning = "select an available worktree first"
		return nil
	}
	client, generation, reference := m.sessions.client, m.sessions.generation, m.sessions.reference
	m.sessions.sending = true
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		ref, err := reference(ctx, dir)
		if err != nil {
			return sessionActionMsg{generation: generation, err: err}
		}
		if parentRef != "" && parentRef != ref {
			return sessionActionMsg{generation: generation, err: errors.New("the parent session's branch is not checked out in its worktree")}
		}
		created, err := client.Create(ctx, dir, parent, ref, agent)
		return sessionActionMsg{generation: generation, created: created, err: err}
	}
}

func (m *Model) startWorktree() tea.Cmd {
	if m.sessions.client == nil || m.sessions.createWorktree == nil || m.sessions.sending || !slices.Contains(m.sessions.trees, m.sessions.directory) {
		return nil
	}
	m.sessions.drafts = maps.Clone(m.sessions.drafts)
	if m.sessions.drafts == nil {
		m.sessions.drafts = map[string]string{}
	}
	if m.sessions.selected != "" {
		m.sessions.drafts[m.sessions.selected] = m.sessions.input.Value()
	}
	m.sessions.input.Reset()
	m.sessions.input.Placeholder = "Enter a branch name for the new worktree"
	m.sessions.creatingTree, m.sessions.typing = true, true
	return m.sessions.input.Focus()
}

func (m *Model) sendSessionInput() tea.Cmd {
	text := strings.TrimSpace(m.sessions.input.Value())
	if m.sessions.client == nil || m.sessions.sending || text == "" {
		return nil
	}
	if m.sessions.creatingTree {
		create, dir, generation := m.sessions.createWorktree, m.sessions.directory, m.sessions.generation
		if create == nil {
			return nil
		}
		m.sessions.sending = true
		return func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			worktree, err := create(ctx, dir, text)
			return sessionActionMsg{generation: generation, worktree: worktree, err: err}
		}
	}
	session, ok := m.selectedSession()
	if !ok {
		return nil
	}
	client, generation := m.sessions.client, m.sessions.generation
	reference, resolve, binding := m.sessions.reference, m.sessions.resolve, m.sessions.binding
	resolveDir := session.Directory
	if !slices.Contains(m.sessions.trees, resolveDir) {
		resolveDir = m.root
	}
	forms := slices.Clone(m.sessions.forms)
	m.sessions.sending = true
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		msg := sessionActionMsg{generation: generation, id: session.ID, text: text, notice: "prompt queued"}
		if binding {
			if resolve == nil {
				msg.err = errors.New("branch lookup is unavailable")
				return msg
			}
			msg.boundRef, msg.err = resolve(ctx, resolveDir, text)
			if msg.err == nil {
				msg.err = client.Bind(ctx, session.Directory, session.ID, msg.boundRef)
			}
			msg.notice = "session associated with branch"
			return msg
		}
		if session.Ref == "" {
			msg.err = errors.New("associate this session with its branch using r before sending")
			return msg
		}
		if reference == nil {
			msg.err = errors.New("worktree branch lookup is unavailable")
			return msg
		}
		ref, err := reference(ctx, session.Directory)
		if err != nil {
			msg.err = err
			return msg
		}
		if ref != session.Ref {
			msg.err = errors.New("the session's branch is not checked out in its worktree")
			return msg
		}
		if len(forms) > 0 {
			var answer map[string]any
			answer, msg.err = formAnswer(forms[0], text)
			if msg.err == nil {
				msg.err = client.ReplyForm(ctx, session.Directory, session.ID, forms[0].ID, answer)
			}
			msg.notice = "question answered"
		} else if name, ok := strings.CutPrefix(text, "/skill "); ok {
			name = strings.TrimSpace(name)
			skills, err := client.Skills(ctx, session.Directory)
			if err != nil {
				msg.err = err
				return msg
			}
			i := slices.IndexFunc(skills, func(s harness.Skill) bool { return s.ID == name || s.Name == name })
			if i < 0 {
				msg.err = fmt.Errorf("skill %q not found in this worktree", name)
				return msg
			}
			msg.err = client.ActivateSkill(ctx, session.Directory, session.ID, skills[i].ID)
			msg.notice = "skill activated"
		} else {
			msg.err = client.Prompt(ctx, session.Directory, session.ID, text)
		}
		return msg
	}
}

func optionValue(field map[string]any, text string) string {
	options, ok := field["options"].([]any)
	if !ok {
		return text
	}
	for _, option := range options {
		if item, ok := option.(map[string]any); ok {
			value, _ := item["value"].(string)
			label, _ := item["label"].(string)
			if text == value || strings.EqualFold(text, label) {
				return value
			}
		}
	}
	if n, err := strconv.Atoi(text); err == nil && n > 0 && n <= len(options) {
		if item, ok := options[n-1].(map[string]any); ok {
			if value, ok := item["value"].(string); ok {
				return value
			}
		}
	}
	return text
}

func formAnswer(form harness.Form, text string) (map[string]any, error) {
	if len(form.Fields) != 1 {
		var answer map[string]any
		if err := json.Unmarshal([]byte(text), &answer); err != nil || answer == nil {
			return nil, errors.New("answer this form with a JSON object of field names and values")
		}
		return answer, nil
	}
	field := form.Fields[0]
	key, _ := field["key"].(string)
	kind, _ := field["type"].(string)
	if key == "" {
		return nil, errors.New("question has no field name")
	}
	var value any = text
	switch kind {
	case "string":
		value = optionValue(field, text)
	case "number":
		n, err := strconv.ParseFloat(text, 64)
		if err != nil {
			return nil, errors.New("enter a number")
		}
		value = n
	case "integer":
		n, err := strconv.ParseInt(text, 10, 64)
		if err != nil {
			return nil, errors.New("enter a whole number")
		}
		value = n
	case "boolean":
		b, err := strconv.ParseBool(text)
		if err != nil {
			return nil, errors.New("enter true or false")
		}
		value = b
	case "multiselect":
		var values []string
		for part := range strings.SplitSeq(text, ",") {
			values = append(values, optionValue(field, strings.TrimSpace(part)))
		}
		value = values
	default:
		return nil, fmt.Errorf("unsupported question field type %q", kind)
	}
	return map[string]any{key: value}, nil
}

func (m *Model) sessionPermission(decision string) tea.Cmd {
	session, ok := m.selectedSession()
	if !ok || len(m.sessions.permissions) == 0 || m.sessions.sending {
		return nil
	}
	client, permission, generation, reference := m.sessions.client, m.sessions.permissions[0], m.sessions.generation, m.sessions.reference
	m.sessions.sending = true
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		msg := sessionActionMsg{generation: generation, id: session.ID, notice: "permission answered"}
		if decision == "reject" {
			msg.err = client.ReplyPermission(ctx, session.Directory, session.ID, permission.ID, decision)
			return msg
		}
		if session.Ref == "" || reference == nil {
			msg.err = errors.New("associate this session with its branch using r before allowing permissions")
			return msg
		}
		ref, err := reference(ctx, session.Directory)
		if err != nil {
			msg.err = err
		} else if ref != session.Ref {
			msg.err = errors.New("the session's branch is not checked out in its worktree")
		} else {
			msg.err = client.ReplyPermission(ctx, session.Directory, session.ID, permission.ID, decision)
		}
		return msg
	}
}

func (m *Model) interruptSession() tea.Cmd {
	session, ok := m.selectedSession()
	if !ok || m.sessions.sending {
		return nil
	}
	client, generation := m.sessions.client, m.sessions.generation
	m.sessions.sending = true
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		return sessionActionMsg{generation: generation, id: session.ID, notice: "agent interrupted", err: client.Interrupt(ctx, session.Directory, session.ID)}
	}
}

func (m *Model) openSessionReview() tea.Cmd {
	if m.sessions.sending {
		m.warning = "wait for the current agent request"
		return nil
	}
	session, ok := m.selectedSession()
	if !ok || m.sessions.review == nil {
		m.warning = "select a session to review"
		return nil
	}
	directory := session.Directory
	if !slices.Contains(m.sessions.trees, directory) {
		directory = m.root
		if !slices.Contains(m.sessions.trees, directory) {
			m.warning = "no worktree is available to review this session"
			return nil
		}
	}
	if session.Ref == "" {
		m.sessions.drafts = maps.Clone(m.sessions.drafts)
		if m.sessions.drafts == nil {
			m.sessions.drafts = map[string]string{}
		}
		m.sessions.drafts[session.ID] = m.sessions.input.Value()
		m.sessions.input.Reset()
		m.sessions.input.Placeholder = "Enter the branch or full commit ID for this session"
		m.sessions.binding, m.sessions.typing = true, true
		m.warning = "this older session has no recorded branch; enter its branch and press ctrl+s"
		return m.sessions.input.Focus()
	}
	open := m.sessions.review
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		model, err := open(ctx, directory, session.Directory, session.Ref)
		return worktreeReviewMsg{directory: directory, owner: session.Directory, sessionID: session.ID, ref: session.Ref, model: model, err: err}
	}
}

func (m *Model) applySessionAction(msg sessionActionMsg) tea.Cmd {
	if msg.generation != m.sessions.generation {
		m.sessions.sending = false
		if msg.err != nil {
			m.err = msg.err
		} else if msg.text != "" && strings.TrimSpace(m.sessions.drafts[msg.id]) == msg.text {
			m.sessions.drafts = maps.Clone(m.sessions.drafts)
			delete(m.sessions.drafts, msg.id)
			if msg.id == m.sessions.selected && strings.TrimSpace(m.sessions.input.Value()) == msg.text {
				m.sessions.input.Reset()
			}
		}
		return nil
	}
	m.sessions.sending = false
	if msg.err != nil {
		m.err = msg.err
		return nil
	}
	m.notice = msg.notice
	if msg.worktree != "" {
		m.sessions.trees = append(slices.Clone(m.sessions.trees), msg.worktree)
		m.sessions.directory = msg.worktree
		m.sessions.creatingTree, m.sessions.typing = false, false
		m.sessions.input.Placeholder = "Ask the agent, or type /skill <name>"
		m.sessions.input.SetValue(m.sessions.drafts[m.sessions.selected])
		m.sessions.input.Blur()
		m.notice = "worktree created"
		return m.createSession(false, "")
	}
	if msg.boundRef != "" && msg.id == m.sessions.selected {
		m.sessions.list = slices.Clone(m.sessions.list)
		if i := slices.IndexFunc(m.sessions.list, func(s harness.Session) bool { return s.ID == msg.id }); i >= 0 {
			m.sessions.list[i].Ref = msg.boundRef
		}
		m.sessions.binding, m.sessions.typing = false, false
		m.sessions.input.Placeholder = "Ask the agent, or type /skill <name>"
		m.sessions.input.SetValue(m.sessions.drafts[msg.id])
		m.sessions.input.Blur()
		return m.openSessionReview()
	}
	if msg.created.ID != "" {
		m.sessions.drafts = maps.Clone(m.sessions.drafts)
		if m.sessions.drafts == nil {
			m.sessions.drafts = map[string]string{}
		}
		m.sessions.drafts[m.sessions.selected] = m.sessions.input.Value()
		m.sessions.input.SetValue(m.sessions.drafts[msg.created.ID])
		m.sessions.list = append([]harness.Session{msg.created}, m.sessions.list...)
		m.sessions.selected, m.sessions.directory = msg.created.ID, msg.created.Directory
		m.sessions.messages, m.sessions.changes, m.sessions.permissions, m.sessions.forms = nil, nil, nil, nil
		m.sessions.detailsLoading = false
		m.sessions.typing = true
		return tea.Batch(m.sessions.input.Focus(), m.loadSessions())
	}
	if msg.text != "" {
		if msg.id == m.sessions.selected && strings.TrimSpace(m.sessions.input.Value()) == msg.text {
			m.sessions.input.Reset()
		} else if strings.TrimSpace(m.sessions.drafts[msg.id]) == msg.text {
			m.sessions.drafts = maps.Clone(m.sessions.drafts)
			delete(m.sessions.drafts, msg.id)
		}
	}
	if msg.id == m.sessions.selected {
		m.sessions.detailsLoading = false
		return m.loadSessionDetails()
	}
	return nil
}

func (m Model) applyWorktreeReview(msg worktreeReviewMsg) (tea.Model, tea.Cmd) {
	session, ok := m.selectedSession()
	if !ok || session.ID != msg.sessionID || session.Directory != msg.owner || session.Ref != msg.ref || !slices.Contains(m.sessions.trees, msg.directory) {
		return m, nil
	}
	if msg.err != nil {
		m.err = msg.err
		return m, nil
	}
	next := msg.model
	if m.sessions.client != nil {
		next.svc = next.svc.WithAgent(m.sessionReviewAgent(m.sessions.client, msg.directory, session.Ref))
	}
	next.sessions, next.keys, next.register = m.sessions, m.keys, m.register
	next.sessions.typing = false
	next.sessions.input.Blur()
	next.agent, next.saveAgent = m.agent, m.saveAgent
	next.width, next.height, next.baseGeneration = m.width, m.height, m.baseGeneration+1
	next.reviewRef, next.reviewSessionDir, next.reviewSessions = session.Ref, session.Directory, true
	if session.Directory != msg.directory {
		next.warning = "session worktree is unavailable; showing its branch without sending to the agent"
	}
	next.tab = tabAgent
	next.sessions.generation++
	next.sessions.loading, next.sessions.detailsLoading = false, false
	next.resizeSessionInput()
	next.relayout()
	load := next.loadSessions()
	return next, tea.Batch(next.Init(), load, next.sessionsTick())
}

func (m Model) connectReviewAgent() tea.Cmd {
	connect, dir := m.sessions.connect, m.root
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		client, err := connect(ctx)
		return reviewConnectMsg{directory: dir, client: client, err: err}
	}
}

func (m *Model) applyReviewConnect(msg reviewConnectMsg) tea.Cmd {
	if msg.directory != m.root {
		return nil
	}
	if msg.err != nil {
		m.warning, m.notice = "OpenCode unavailable; checking external agents", ""
		return m.listPanes(true)
	}
	m.sessions.client = msg.client
	m.svc = m.svc.WithAgent(m.sessionReviewAgent(msg.client, m.root, m.reviewRef))
	return m.listPanes(true)
}

func (m *Model) leaveSessionInput() {
	if m.sessions.binding || m.sessions.creatingTree {
		m.sessions.input.SetValue(m.sessions.drafts[m.sessions.selected])
		m.sessions.binding, m.sessions.creatingTree = false, false
		m.sessions.input.Placeholder = "Ask the agent, or type /skill <name>"
	}
	if m.sessions.selected != "" {
		m.sessions.drafts = maps.Clone(m.sessions.drafts)
		if m.sessions.drafts == nil {
			m.sessions.drafts = map[string]string{}
		}
		m.sessions.drafts[m.sessions.selected] = m.sessions.input.Value()
	}
	m.sessions.typing = false
	m.sessions.input.Blur()
}

func (m Model) reviewSessionMouse(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.MouseWheelMsg:
		if msg.Y < paneTop || msg.Y >= paneTop+m.panesHeight() {
			return m, nil
		}
		m.focus = focusSession
		switch msg.Button {
		case tea.MouseWheelUp:
			m.scrollSession(3)
		case tea.MouseWheelDown:
			m.scrollSession(-3)
		}
	case tea.MouseClickMsg:
		if msg.Button != tea.MouseLeft || msg.Y <= paneTop || msg.Y >= paneTop+m.panesHeight()-1 {
			return m, nil
		}
		m.focus = focusSession
		if msg.Y >= paneTop+m.panesHeight()-5 {
			m.sessions.typing = true
			return m, m.sessions.input.Focus()
		}
		if m.sessions.typing {
			m.leaveSessionInput()
		}
	}
	return m, nil
}

func (m Model) sessionsMouse(msg tea.Msg) (tea.Model, tea.Cmd) {
	if m.help || m.modal.open || len(m.sessions.choices) > 0 {
		return m, nil
	}
	width, height := m.sessionWidth(), m.panesHeight()
	switch msg := msg.(type) {
	case tea.MouseWheelMsg:
		if msg.Y < paneTop || msg.Y >= paneTop+height {
			return m, nil
		}
		if msg.X >= width {
			m.sessions.conversationFocus = true
			switch msg.Button {
			case tea.MouseWheelUp:
				m.scrollSession(3)
			case tea.MouseWheelDown:
				m.scrollSession(-3)
			}
			return m, nil
		}
		if m.sessions.typing {
			m.leaveSessionInput()
		}
		m.sessions.conversationFocus = false
		switch msg.Button {
		case tea.MouseWheelUp:
			return m, m.selectSession(-1)
		case tea.MouseWheelDown:
			return m, m.selectSession(1)
		}
	case tea.MouseClickMsg:
		if msg.Button != tea.MouseLeft || msg.Y <= paneTop || msg.Y >= paneTop+height-1 {
			return m, nil
		}
		if msg.X >= width {
			if msg.Y >= paneTop+height-5 {
				if _, ok := m.selectedSession(); ok {
					m.sessions.typing = true
					return m, m.sessions.input.Focus()
				}
				return m, nil
			}
			if m.sessions.typing {
				m.leaveSessionInput()
			}
			m.sessions.conversationFocus = true
			return m, nil
		}
		if m.sessions.typing {
			m.leaveSessionInput()
		}
		m.sessions.conversationFocus = false
		selected := slices.IndexFunc(m.sessions.list, func(s harness.Session) bool { return s.ID == m.sessions.selected })
		first := max(selected-max((height-2)/2, 1)+1, 0)
		target := first + (msg.Y-paneTop-1)/2
		if target >= 0 && target < len(m.sessions.list) {
			return m, m.selectSession(target - selected)
		}
	}
	return m, nil
}

func (m Model) updateSessions(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	key, k := msg.String(), m.keys
	if len(m.sessions.choices) > 0 {
		switch {
		case is(key, k.Cancel):
			m.sessions.choices = nil
		case is(key, k.Down), is(key, k.PickDown):
			m.sessions.choice = min(m.sessions.choice+1, len(m.sessions.choices)-1)
		case is(key, k.Up), is(key, k.PickUp):
			m.sessions.choice = max(m.sessions.choice-1, 0)
		case is(key, k.Open):
			agent := m.sessions.choices[m.sessions.choice].ID
			m.sessions.choices = nil
			return m, m.createSession(true, agent)
		}
		return m, nil
	}
	if m.sessions.typing {
		switch {
		case is(key, k.Save):
			return m, m.sendSessionInput()
		case is(key, k.Cancel):
			m.leaveSessionInput()
			return m, nil
		}
		var cmd tea.Cmd
		m.sessions.input, cmd = m.sessions.input.Update(msg)
		return m, cmd
	}
	switch {
	case is(key, k.Quit), is(key, k.ForceQuit):
		return m, tea.Quit
	case is(key, k.Help):
		m.help = true
	case is(key, k.NextFocus), is(key, k.PrevFocus):
		m.sessions.conversationFocus = !m.sessions.conversationFocus
	case is(key, k.Down):
		if m.sessions.conversationFocus {
			m.scrollSession(-1)
		} else {
			return m, m.selectSession(1)
		}
	case is(key, k.Up):
		if m.sessions.conversationFocus {
			m.scrollSession(1)
		} else {
			return m, m.selectSession(-1)
		}
	case is(key, k.SessionNew):
		return m, m.createSession(false, "")
	case is(key, k.SessionChild):
		return m, m.listSubagents()
	case is(key, k.SessionInput), is(key, k.Open):
		if _, ok := m.selectedSession(); ok {
			m.sessions.typing = true
			return m, m.sessions.input.Focus()
		}
	case is(key, k.SessionWorktree):
		return m, m.startWorktree()
	case is(key, k.SessionTree):
		if len(m.sessions.trees) > 0 {
			i := slices.Index(m.sessions.trees, m.sessions.directory)
			m.sessions.directory = m.sessions.trees[(i+1)%len(m.sessions.trees)]
		}
	case is(key, k.SessionReview):
		return m, m.openSessionReview()
	case is(key, k.SessionAllow):
		return m, m.sessionPermission("once")
	case is(key, k.SessionAlways):
		return m, m.sessionPermission("always")
	case is(key, k.SessionDeny):
		return m, m.sessionPermission("reject")
	case is(key, k.SessionStop):
		return m, m.interruptSession()
	case is(key, k.PageUp), is(key, k.HalfUp):
		m.sessions.conversationFocus = true
		m.scrollSession(max(m.panesHeight()/2, 1))
	case is(key, k.PageDown), is(key, k.HalfDown):
		m.sessions.conversationFocus = true
		m.scrollSession(-max(m.panesHeight()/2, 1))
	}
	return m, nil
}

func (m Model) sessionPaneVisible() bool {
	session, ok := m.selectedSession()
	return m.tab == tabAgent && m.pr.Number == 0 && m.reviewSessions && m.width >= 100 && ok && m.reviewRef != "" && session.Directory == m.root && session.Ref == m.reviewRef
}

func (m Model) reviewWidth() int {
	if m.sessionPaneVisible() {
		return m.width - max(m.width/3, 30)
	}
	return m.width
}

func (m *Model) resizeSessionInput() {
	width := m.width - m.sessionWidth()
	if m.sessionPaneVisible() {
		width = m.width - m.reviewWidth()
	}
	m.sessions.input.SetWidth(max(width-4, 1))
}

func (m Model) sessionWidth() int {
	return min(max(m.width/3, 24), max(m.width-20, 4))
}

func (m *Model) scrollSession(delta int) {
	width := m.width - m.sessionWidth() - 2
	if m.sessionPaneVisible() {
		width = m.width - m.reviewWidth() - 2
	}
	lines := m.sessionTranscript(width)
	limit := max(len(lines)-max(m.panesHeight()-7, 0), 0)
	m.sessions.scroll = min(max(m.sessions.scroll+delta, 0), limit)
}

func (m Model) sessionTranscript(width int) []string {
	if len(m.sessions.choices) > 0 {
		lines := []string{primaryStyle.Render(" select a subagent"), ""}
		for i, agent := range m.sessions.choices {
			mark := "  "
			if i == m.sessions.choice {
				mark = primaryStyle.Render("▌ ")
			}
			lines = append(lines, mark+ansi.Strip(agent.Name), dimStyle.Render("  "+ansi.Strip(agent.Description)))
		}
		return append(lines, "", " enter selects · esc cancels")
	}
	var lines []string
	for _, message := range m.sessions.messages {
		lines = append(lines, primaryStyle.Render(" "+ansi.Strip(message.Role)))
		for line := range strings.SplitSeq(ansi.Wrap(ansi.Strip(message.Text), max(width-2, 1), ""), "\n") {
			lines = append(lines, " "+line)
		}
		lines = append(lines, "")
	}
	if len(m.sessions.changes) > 0 {
		lines = append(lines, dimStyle.Render(" last turn changes"))
	}
	for _, change := range m.sessions.changes {
		lines = append(lines, primaryStyle.Render(" "+ansi.Strip(change.File))+"  "+counts(change.Additions, change.Deletions, lipgloss.NewStyle()))
		for line := range strings.SplitSeq(ansi.Strip(change.Patch), "\n") {
			style := lipgloss.NewStyle().Foreground(colorDim)
			if strings.HasPrefix(line, "+") && !strings.HasPrefix(line, "+++") {
				style = lipgloss.NewStyle().Foreground(colorAdd).Background(colorAddBg)
			} else if strings.HasPrefix(line, "-") && !strings.HasPrefix(line, "---") {
				style = lipgloss.NewStyle().Foreground(colorDel).Background(colorDelBg)
			}
			for wrapped := range strings.SplitSeq(ansi.Wrap(line, max(width-2, 1), ""), "\n") {
				lines = append(lines, style.Width(max(width, 0)).Render(" "+wrapped))
			}
		}
		if change.More {
			lines = append(lines, dimStyle.Render(" … patch truncated by OpenCode"))
		}
		lines = append(lines, "")
	}
	for _, p := range m.sessions.permissions {
		lines = append(lines, errorStyle.Render(" permission: "+ansi.Strip(p.Action)), " "+ansi.Strip(p.Message), " "+ansi.Strip(strings.Join(p.Resources, ", ")), " a allow once · A always · d deny", "")
	}
	for _, form := range m.sessions.forms {
		lines = append(lines, primaryStyle.Render(" question: "+ansi.Strip(form.Title)))
		for _, field := range form.Fields {
			lines = append(lines, ansi.Strip(fmt.Sprintf(" %v (%v)", field["title"], field["key"])))
			if options, ok := field["options"].([]any); ok {
				for i, option := range options {
					if o, ok := option.(map[string]any); ok {
						line := fmt.Sprintf("  %d. %v", i+1, o["label"])
						if desc, ok := o["description"].(string); ok && desc != "" {
							line += " · " + desc
						}
						lines = append(lines, ansi.Strip(line))
					}
				}
			}
		}
		lines = append(lines, " i to answer", "")
	}
	return lines
}

func (m Model) renderSessionPane(width, height int) string {
	lines := m.sessionTranscript(width - 2)
	rows := max(height-7, 0)
	end := max(len(lines)-m.sessions.scroll, 0)
	start := max(end-rows, 0)
	session, _ := m.selectedSession()
	title := session.Title
	if title == "" {
		title = session.Agent
	}
	content := box("agent", ansi.Strip(title), lines[start:end], width, max(height-5, 2), focusColor(m.focus == focusSession && !m.sessions.typing))
	input := box("prompt", "ctrl+s sends", strings.Split(m.sessions.input.View(), "\n"), width, min(5, height), focusColor(m.sessions.typing))
	return lipgloss.JoinVertical(lipgloss.Left, content, input)
}

func (m Model) sessionsStatus() string {
	left := m.modeChip()
	if session, ok := m.selectedSession(); ok {
		branch := strings.TrimPrefix(session.Ref, "refs/heads/")
		if branch == "" {
			branch = "branch unknown"
		}
		left += " " + primaryStyle.Render(iconBranch+" ") + ansi.Strip(branch)
	}
	return statusBar(left, m.statusMessage(m.width-lipgloss.Width(left)-4), " ", m.width)
}

func (m Model) renderSessions() string {
	if m.help {
		pane := box("help · "+label(m.keys.Cancel)+" closes", "", m.helpLines(), m.width, m.panesHeight(), colorPrimary)
		return lipgloss.JoinVertical(lipgloss.Left, m.tabBar(), pane, m.sessionsStatus(), ansiFit(m.footer(), m.width))
	}
	width := m.sessionWidth()
	height := m.panesHeight()
	var left []string
	selected := slices.IndexFunc(m.sessions.list, func(s harness.Session) bool { return s.ID == m.sessions.selected })
	visible := max((height-2)/2, 1)
	first := max(selected-visible+1, 0)
	last := min(first+visible, len(m.sessions.list))
	for _, s := range m.sessions.list[first:last] {
		mark := "  "
		if s.ID == m.sessions.selected {
			mark = primaryStyle.Render("▌ ")
		}
		status := "○"
		if s.Running {
			status = "●"
		}
		name := s.Title
		if name == "" {
			name = s.Agent
		}
		if name == "" {
			name = s.ID
		}
		if s.ParentID != "" {
			name = "↳ " + name
		}
		branch := strings.TrimPrefix(s.Ref, "refs/heads/")
		if branch == "" {
			branch = "branch unknown"
		}
		where := filepath.Base(s.Directory) + " · " + branch
		if !slices.Contains(m.sessions.trees, s.Directory) {
			where += " · worktree missing"
		}
		left = append(left, mark+status+" "+ansi.Strip(name), dimStyle.Render("    "+ansi.Strip(where)))
	}
	if len(left) == 0 {
		left = []string{dimStyle.Render(" no sessions · n starts one")}
	}
	lines := m.sessionTranscript(m.width - width - 2)
	rows := max(height-7, 0)
	end := max(len(lines)-m.sessions.scroll, 0)
	start := max(end-rows, 0)
	if end > len(lines) {
		end = len(lines)
	}
	content := box("conversation", "", lines[start:end], m.width-width, max(height-5, 2), focusColor(m.sessions.conversationFocus && !m.sessions.typing))
	input := box("prompt", "ctrl+s sends · esc leaves", strings.Split(m.sessions.input.View(), "\n"), m.width-width, min(5, height), focusColor(m.sessions.typing))
	panes := lipgloss.JoinHorizontal(lipgloss.Top, box("sessions", filepath.Base(m.sessions.directory), left, width, height, focusColor(!m.sessions.conversationFocus && !m.sessions.typing)), lipgloss.JoinVertical(lipgloss.Left, content, input))
	footer := hints([]hint{{desc: "move / scroll", keys: []key.Binding{m.keys.Down, m.keys.Up}}, {desc: "focus", keys: []key.Binding{m.keys.NextFocus}}, {desc: "new", keys: []key.Binding{m.keys.SessionNew}}, {desc: "subagent", keys: []key.Binding{m.keys.SessionChild}}, {desc: "prompt", keys: []key.Binding{m.keys.SessionInput}}, {desc: "worktree", keys: []key.Binding{m.keys.SessionTree}}, {desc: "new worktree", keys: []key.Binding{m.keys.SessionWorktree}}, {desc: "review", keys: []key.Binding{m.keys.SessionReview}}})
	return lipgloss.JoinVertical(lipgloss.Left, m.tabBar(), panes, m.sessionsStatus(), ansiFit(footer, m.width))
}
