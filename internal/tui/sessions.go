package tui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/textarea"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/jfmainville/revhunk/internal/harness"
	"github.com/jfmainville/revhunk/internal/review"
)

type sessionMetrics struct {
	additions, deletions int
	known                bool
}

type sessionContext struct {
	tokens    int
	updatedAt int64
	running   bool
}

type promptActivity struct {
	after uint64
	until time.Time
}

type sessionsState struct {
	connect                                                                                         func(context.Context) (harness.Client, error)
	worktrees                                                                                       func(context.Context) ([]string, error)
	createWorktree                                                                                  func(context.Context, string, string) (string, error)
	review                                                                                          func(context.Context, string, string, string) (Model, error)
	reference                                                                                       func(context.Context, string) (string, error)
	diff                                                                                            func(context.Context, string, string, string, bool) ([]review.File, error)
	resolve                                                                                         func(context.Context, string, string) (string, error)
	fallback                                                                                        func(string) review.Agent
	client                                                                                          harness.Client
	trees                                                                                           []string
	transcripts                                                                                     map[int][]string
	markdown                                                                                        map[int]map[string][]string
	directory                                                                                       string
	currentBranch                                                                                   string
	list                                                                                            []harness.Session
	metrics                                                                                         map[string]sessionMetrics
	contexts                                                                                        map[string]sessionContext
	selected                                                                                        string
	promptID                                                                                        string
	promptRefresh                                                                                   map[string]promptActivity
	loadRequest                                                                                     uint64
	messages                                                                                        []harness.Message
	changes                                                                                         []harness.Change
	permissions                                                                                     []harness.Permission
	forms                                                                                           []harness.Form
	choices                                                                                         []harness.Agent
	choice                                                                                          int
	skills                                                                                          []harness.Skill
	skillsDir                                                                                       string
	skillsRequest                                                                                   uint64
	skillsLoading                                                                                   bool
	skillChoice                                                                                     int
	input                                                                                           textarea.Model
	drafts                                                                                          map[string]string
	typing, binding, creatingTree, loading, detailsLoading, metricsLoading, contextLoading, sending bool
	deleteConfirm                                                                                   bool
	allHost                                                                                         bool
	scroll                                                                                          int
	generation                                                                                      uint64
	basePrefix                                                                                      bool
}

type sessionsLoadedMsg struct {
	generation    uint64
	request       uint64
	client        harness.Client
	trees         []string
	currentBranch string
	list          []harness.Session
	err           error
}

type sessionMetricsMsg struct {
	generation uint64
	base       string
	metrics    map[string]sessionMetrics
}

type sessionContextsMsg struct {
	generation uint64
	contexts   map[string]sessionContext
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

type sessionSkillsMsg struct {
	request       uint64
	id, directory string
	skills        []harness.Skill
	err           error
}

type sessionTickMsg uint64

type sessionActionMsg struct {
	generation       uint64
	id, text, notice string
	boundRef         string
	worktree         string
	created          harness.Session
	prompt           bool
	startsAgent      bool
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

func (m Model) WithHarness(connect func(context.Context) (harness.Client, error), worktrees func(context.Context) ([]string, error), createWorktree func(context.Context, string, string) (string, error), reference func(context.Context, string) (string, error), resolve func(context.Context, string, string) (string, error), openReview func(context.Context, string, string, string) (Model, error), diff func(context.Context, string, string, string, bool) ([]review.File, error), fallback func(string) review.Agent) Model {
	m.sessions.connect, m.sessions.worktrees, m.sessions.review, m.sessions.createWorktree = connect, worktrees, openReview, createWorktree
	m.sessions.reference, m.sessions.resolve, m.sessions.diff, m.sessions.fallback = reference, resolve, diff, fallback
	m.sessions.directory = m.root
	m.sessions.transcripts = map[int][]string{}
	m.sessions.markdown = map[int]map[string][]string{}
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
	m.sessions.loading, m.sessions.detailsLoading, m.sessions.metricsLoading, m.sessions.contextLoading = false, false, false, false
	return tea.Batch(m.loadSessions(), m.sessionsTick())
}

func (m *Model) showReview() tea.Cmd {
	m.tab = tabAgent
	m.leaveSessionInput()
	if m.reviewRef == "" {
		return nil
	}
	m.sessions.generation++
	m.sessions.loading, m.sessions.detailsLoading, m.sessions.metricsLoading, m.sessions.contextLoading = false, false, false, false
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
	m.sessions.loadRequest++
	generation, request, client, connect, worktrees, reference, root, allHost := m.sessions.generation, m.sessions.loadRequest, m.sessions.client, m.sessions.connect, m.sessions.worktrees, m.sessions.reference, m.root, m.sessions.allHost
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		msg := sessionsLoadedMsg{generation: generation, request: request, client: client}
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
		if allHost {
			msg.list, msg.err = msg.client.AllSessions(ctx)
		} else {
			msg.list, msg.err = msg.client.ProjectSessions(ctx, root)
		}
		if msg.err == nil && reference != nil && len(msg.trees) == 1 && msg.trees[0] == root {
			branch, err := reference(ctx, root)
			if err == nil {
				msg.currentBranch = branch
			}
		}
		return msg
	}
}

func (m *Model) loadSessionMetrics() tea.Cmd {
	if m.sessions.diff == nil || m.sessions.metricsLoading {
		return nil
	}
	type target struct {
		dir, ref string
		live     bool
	}
	groups := map[target][]string{}
	for _, session := range m.sessions.list {
		dir, ref := session.Directory, session.Ref
		live := slices.Contains(m.sessions.trees, dir)
		if ref == "" && dir == m.root && len(m.sessions.trees) == 1 && live {
			ref = m.sessions.currentBranch
		}
		if ref == "" {
			continue
		}
		if !live {
			if m.sessions.allHost {
				continue
			}
			dir = m.root
		}
		key := target{dir: dir, ref: ref, live: live}
		groups[key] = append(groups[key], session.ID)
	}
	if len(groups) == 0 {
		return nil
	}
	m.sessions.metricsLoading = true
	diff, base, generation := m.sessions.diff, m.base, m.sessions.generation
	return func() tea.Msg {
		type result struct {
			ids     []string
			metrics sessionMetrics
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		results := make(chan result, len(groups))
		slots := make(chan struct{}, 8)
		var workers sync.WaitGroup
		for target, ids := range groups {
			workers.Go(func() {
				select {
				case slots <- struct{}{}:
					defer func() { <-slots }()
				case <-ctx.Done():
					return
				}
				var metric sessionMetrics
				if files, err := diff(ctx, target.dir, base, target.ref, target.live); err == nil {
					metric.known = true
					for _, file := range files {
						metric.additions += file.Additions
						metric.deletions += file.Deletions
					}
				}
				results <- result{ids: ids, metrics: metric}
			})
		}
		workers.Wait()
		close(results)
		metrics := make(map[string]sessionMetrics)
		for result := range results {
			for _, id := range result.ids {
				metrics[id] = result.metrics
			}
		}
		return sessionMetricsMsg{generation: generation, base: base, metrics: metrics}
	}
}

func (m *Model) applySessionMetrics(msg sessionMetricsMsg) {
	if msg.generation != m.sessions.generation {
		return
	}
	m.sessions.metricsLoading = false
	if msg.base != m.base {
		return
	}
	m.sessions.metrics = maps.Clone(m.sessions.metrics)
	if m.sessions.metrics == nil {
		m.sessions.metrics = make(map[string]sessionMetrics)
	}
	for id, metric := range msg.metrics {
		if metric.known && slices.ContainsFunc(m.sessions.list, func(s harness.Session) bool { return s.ID == id }) {
			m.sessions.metrics[id] = metric
		}
	}
}

func (m *Model) loadSessionContexts() tea.Cmd {
	if m.sessions.client == nil || m.sessions.contextLoading {
		return nil
	}
	var pending []harness.Session
	for _, session := range m.sessions.list {
		cached, ok := m.sessions.contexts[session.ID]
		if !ok || session.Running || cached.running || cached.updatedAt != session.UpdatedAt {
			pending = append(pending, session)
		}
	}
	if len(pending) == 0 {
		return nil
	}
	m.sessions.contextLoading = true
	client, generation := m.sessions.client, m.sessions.generation
	return func() tea.Msg {
		type result struct {
			id      string
			context sessionContext
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		results := make(chan result, len(pending))
		slots := make(chan struct{}, 8)
		var workers sync.WaitGroup
		for _, session := range pending {
			workers.Go(func() {
				select {
				case slots <- struct{}{}:
					defer func() { <-slots }()
				case <-ctx.Done():
					return
				}
				if tokens, err := client.ContextTokens(ctx, session.Directory, session.ID); err == nil {
					results <- result{id: session.ID, context: sessionContext{tokens: tokens, running: session.Running, updatedAt: session.UpdatedAt}}
				}
			})
		}
		workers.Wait()
		close(results)
		contexts := make(map[string]sessionContext, len(pending))
		for result := range results {
			contexts[result.id] = result.context
		}
		return sessionContextsMsg{generation: generation, contexts: contexts}
	}
}

func (m *Model) applySessionContexts(msg sessionContextsMsg) {
	if msg.generation != m.sessions.generation {
		return
	}
	m.sessions.contextLoading = false
	m.sessions.contexts = maps.Clone(m.sessions.contexts)
	if m.sessions.contexts == nil {
		m.sessions.contexts = make(map[string]sessionContext)
	}
	for id, usage := range msg.contexts {
		if slices.ContainsFunc(m.sessions.list, func(s harness.Session) bool { return s.ID == id }) {
			m.sessions.contexts[id] = usage
		}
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
	refresh := false
	if len(m.sessions.promptRefresh) > 0 {
		m.sessions.promptRefresh = maps.Clone(m.sessions.promptRefresh)
		for id, activity := range m.sessions.promptRefresh {
			i := slices.IndexFunc(msg.list, func(s harness.Session) bool { return s.ID == id })
			if msg.request > activity.after && (i < 0 || msg.list[i].Running || !now().Before(activity.until)) {
				delete(m.sessions.promptRefresh, id)
				continue
			}
			if msg.request <= activity.after {
				refresh = true
			}
			if i >= 0 {
				msg.list = slices.Clone(msg.list)
				msg.list[i].Running = true
			}
		}
	}
	m.sessions.client, m.sessions.trees, m.sessions.list, m.sessions.currentBranch = msg.client, msg.trees, msg.list, msg.currentBranch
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
		m.sessions.skillsRequest++
		m.sessions.skillsDir, m.sessions.skills, m.sessions.skillsLoading = "", nil, false
		m.sessions.messages, m.sessions.changes, m.sessions.permissions, m.sessions.forms = nil, nil, nil, nil
		m.sessions.transcripts = map[int][]string{}
		m.sessions.markdown = map[int]map[string][]string{}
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
	var reload tea.Cmd
	if refresh {
		reload = m.loadSessions()
	}
	return tea.Batch(m.loadSessionDetails(), m.loadSessionMetrics(), m.loadSessionContexts(), reload)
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
	width := m.width - m.agentListWidth() - 2
	if m.sessionPaneVisible() {
		width = m.width - m.reviewWidth() - 2
	}
	changed := !reflect.DeepEqual(m.sessions.messages, msg.messages) || !reflect.DeepEqual(m.sessions.changes, msg.changes) || !reflect.DeepEqual(m.sessions.permissions, msg.permissions) || !reflect.DeepEqual(m.sessions.forms, msg.forms)
	before := 0
	if changed && m.tab != tabSessions && m.sessions.scroll > 0 {
		before = len(m.sessionTranscript(width))
	}
	m.sessions.messages, m.sessions.changes, m.sessions.permissions, m.sessions.forms = msg.messages, msg.changes, msg.permissions, msg.forms
	if changed {
		m.sessions.transcripts = map[int][]string{}
		cached := make(map[int]map[string][]string, len(m.sessions.markdown))
		for width, rendered := range m.sessions.markdown {
			cached[width] = make(map[string][]string)
			for _, message := range msg.messages {
				if lines, ok := rendered[message.Text]; ok {
					cached[width][message.Text] = lines
				}
			}
		}
		m.sessions.markdown = cached
	}
	if changed && m.tab != tabSessions && m.sessions.scroll > 0 {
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
	m.sessions.skillsRequest++
	m.sessions.skillsDir, m.sessions.skills, m.sessions.skillsLoading = "", nil, false
	m.sessions.transcripts = map[int][]string{}
	m.sessions.markdown = map[int]map[string][]string{}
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

func (m *Model) loadSessionSkills() tea.Cmd {
	session, ok := m.selectedSession()
	if !ok || m.sessions.client == nil || !m.sessions.typing || m.sessions.binding || m.sessions.creatingTree || len(m.sessions.forms) > 0 || !strings.HasPrefix(m.sessions.input.Value(), "/skill ") || m.sessions.skillsDir == session.Directory {
		return nil
	}
	m.sessions.skillsRequest++
	m.sessions.skillsDir, m.sessions.skills, m.sessions.skillsLoading = session.Directory, nil, true
	m.sessions.skillChoice = 0
	client, request := m.sessions.client, m.sessions.skillsRequest
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		skills, err := client.Skills(ctx, session.Directory)
		return sessionSkillsMsg{request: request, id: session.ID, directory: session.Directory, skills: skills, err: err}
	}
}

func (m *Model) applySessionSkills(msg sessionSkillsMsg) {
	session, ok := m.selectedSession()
	if !ok || msg.request != m.sessions.skillsRequest || msg.id != session.ID || msg.directory != session.Directory {
		return
	}
	m.sessions.skillsLoading = false
	if msg.err != nil {
		m.sessions.skillsDir = ""
		m.warning = "could not load skills: " + msg.err.Error()
		return
	}
	m.sessions.skills = msg.skills
	m.sessions.skillChoice = 0
}

func (m Model) matchingSessionSkills() []harness.Skill {
	session, ok := m.selectedSession()
	if !ok || !m.sessions.typing || m.sessions.binding || m.sessions.creatingTree || len(m.sessions.forms) > 0 || m.sessions.skillsDir != session.Directory {
		return nil
	}
	query, ok := strings.CutPrefix(m.sessions.input.Value(), "/skill ")
	if !ok || strings.Contains(query, "\n") {
		return nil
	}
	query = strings.ToLower(strings.TrimSpace(query))
	var matches []harness.Skill
	for _, skill := range m.sessions.skills {
		if skill.ID != "" && (strings.Contains(strings.ToLower(skill.ID), query) || strings.Contains(strings.ToLower(skill.Name), query)) {
			matches = append(matches, skill)
		}
	}
	return matches
}

func (m Model) sessionPromptHint() string {
	matches := m.matchingSessionSkills()
	if len(matches) == 0 {
		if m.sessions.typing && !m.sessions.binding && !m.sessions.creatingTree && len(m.sessions.forms) == 0 && strings.HasPrefix(m.sessions.input.Value(), "/skill ") {
			if m.sessions.skillsLoading {
				return "loading skills…"
			}
			if m.sessions.skillsDir != "" {
				return "no matching skills"
			}
		}
		return "ctrl+s sends · esc leaves"
	}
	i := min(m.sessions.skillChoice, len(matches)-1)
	name := matches[i].Name
	if name == "" {
		name = matches[i].ID
	}
	return fmt.Sprintf("%s %s %d/%d %s/%s", label(m.keys.NextFocus), ansi.Strip(name), i+1, len(matches), label(m.keys.PickUp), label(m.keys.PickDown))
}

func (m *Model) openSessionPrompt() tea.Cmd {
	session, ok := m.selectedSession()
	if !ok || m.sessions.client == nil {
		m.warning = "select an agent session before sending a prompt"
		return nil
	}
	if m.sessions.sending {
		m.warning = "wait for the current agent request"
		return nil
	}
	cmd := m.openModal(modalSessionPrompt, review.PullRequest{})
	m.modal.session = session
	name := session.Title
	if name == "" {
		name = session.Agent
	}
	if name == "" {
		name = session.ID
	}
	m.modal.title = "prompt · " + ansi.Strip(name)
	m.modal.area.Placeholder = "Write a prompt for the selected agent"
	return cmd
}

func (m *Model) sendSessionPrompt(session harness.Session, text string) tea.Cmd {
	if m.sessions.client == nil || m.sessions.sending || strings.TrimSpace(text) == "" {
		return nil
	}
	client, generation := m.sessions.client, m.sessions.generation
	m.sessions.sending, m.err, m.sessions.promptID = true, nil, session.ID
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		return sessionActionMsg{
			generation: generation, id: session.ID, text: text, notice: "prompt queued", prompt: true, startsAgent: true,
			err: client.Prompt(ctx, session.Directory, session.ID, text),
		}
	}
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
	if !binding && len(forms) == 0 && !strings.HasPrefix(text, "/skill ") {
		m.sessions.promptID = session.ID
	}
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
			msg.startsAgent = true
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

func (m *Model) openSessionQuestion() tea.Cmd {
	if len(m.sessions.forms) == 0 {
		m.warning = "the agent has no question awaiting an answer"
		return nil
	}
	form := m.sessions.forms[0]
	m.modal = modalState{open: true, kind: modalSessionQuestion, title: form.Title, hasArea: true}
	m.modal.area = newTextarea()
	m.modal.area.KeyMap.InsertNewline = m.keys.Newline
	m.modal.area.SetWidth(max(m.modalWidth(modalSessionQuestion)-4, 1))
	m.modal.area.SetHeight(max(min(m.panesHeight()-8, 12), 1))
	m.modal.area.Placeholder = "answer the question"
	m.modal.setFocus(0)
	m.modal.vimState.normal = false
	return m.modal.area.Focus()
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

func (m *Model) deleteSession(confirm bool) tea.Cmd {
	session, ok := m.selectedSession()
	if !ok || m.sessions.sending {
		return nil
	}
	if !confirm {
		m.sessions.deleteConfirm = true
		m.warning = "press dd again to delete this session"
		return nil
	}
	m.sessions.deleteConfirm = false
	client, generation := m.sessions.client, m.sessions.generation
	m.sessions.sending = true
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		return sessionActionMsg{generation: generation, id: session.ID, notice: "session deleted", err: client.Remove(ctx, session.Directory, session.ID)}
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
	if msg.id != "" && msg.id == m.sessions.promptID {
		m.sessions.promptID = ""
	}
	if msg.startsAgent && msg.err == nil {
		if i := slices.IndexFunc(m.sessions.list, func(s harness.Session) bool { return s.ID == msg.id }); i >= 0 {
			m.sessions.list = slices.Clone(m.sessions.list)
			m.sessions.list[i].Running = true
			m.sessions.promptRefresh = maps.Clone(m.sessions.promptRefresh)
			if m.sessions.promptRefresh == nil {
				m.sessions.promptRefresh = map[string]promptActivity{}
			}
			m.sessions.promptRefresh[msg.id] = promptActivity{after: m.sessions.loadRequest, until: now().Add(2 * time.Second)}
		}
	}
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
		if msg.startsAgent && msg.err == nil && (m.tab == tabSessions || m.tab == tabAgent && m.reviewRef != "") {
			return m.loadSessions()
		}
		return nil
	}
	m.sessions.sending = false
	if msg.err != nil {
		m.err = msg.err
		if msg.prompt && msg.id == m.sessions.selected && !m.modal.open {
			cmd := m.openSessionPrompt()
			m.modal.area.SetValue(msg.text)
			m.modal.warning = msg.err.Error()
			return cmd
		}
		return nil
	}
	m.notice = msg.notice
	if msg.notice == "session deleted" {
		index := slices.IndexFunc(m.sessions.list, func(s harness.Session) bool { return s.ID == msg.id })
		if index >= 0 {
			m.sessions.list = append(slices.Clone(m.sessions.list[:index]), m.sessions.list[index+1:]...)
		}
		m.sessions.selected = ""
		m.sessions.scroll = 0
		m.sessions.messages, m.sessions.changes, m.sessions.permissions, m.sessions.forms = nil, nil, nil, nil
		m.sessions.transcripts = map[int][]string{}
		m.sessions.markdown = map[int]map[string][]string{}
		return m.loadSessions()
	}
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
		m.sessions.skillsRequest++
		m.sessions.skillsDir, m.sessions.skills, m.sessions.skillsLoading = "", nil, false
		m.sessions.scroll = 0
		m.sessions.transcripts = map[int][]string{}
		m.sessions.markdown = map[int]map[string][]string{}
		m.sessions.messages, m.sessions.changes, m.sessions.permissions, m.sessions.forms = nil, nil, nil, nil
		m.sessions.detailsLoading = false
		if m.tab == tabSessions {
			return tea.Batch(m.openSessionPrompt(), m.loadSessions())
		}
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
	var details tea.Cmd
	if msg.id == m.sessions.selected {
		m.sessions.detailsLoading = false
		details = m.loadSessionDetails()
	}
	if msg.startsAgent {
		return tea.Batch(details, m.loadSessions())
	}
	return details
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
	next.sessions.loading, next.sessions.detailsLoading, next.sessions.metricsLoading, next.sessions.contextLoading = false, false, false, false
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
		m.warning, m.notice = "agent service unavailable; checking external agents", ""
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
			return m, tea.Batch(m.sessions.input.Focus(), m.loadSessionSkills())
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
	switch msg := msg.(type) {
	case tea.MouseWheelMsg:
		if msg.Y < paneTop || msg.Y >= paneTop+m.panesHeight() {
			return m, nil
		}
		switch msg.Button {
		case tea.MouseWheelUp:
			return m, m.selectSession(-3)
		case tea.MouseWheelDown:
			return m, m.selectSession(3)
		}
	case tea.MouseClickMsg:
		if msg.Button != tea.MouseLeft || msg.Y <= paneTop+1 || msg.Y >= paneTop+m.panesHeight()-1 {
			return m, nil
		}
		selected := slices.IndexFunc(m.sessions.list, func(s harness.Session) bool { return s.ID == m.sessions.selected })
		target := m.firstSession() + (msg.Y-paneTop-2)/3
		if target >= 0 && target < len(m.sessions.list) {
			return m, m.selectSession(target - selected)
		}
	}
	return m, nil
}

func (m Model) updateSessions(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	key, k := msg.String(), m.keys
	if m.sessions.basePrefix {
		m.sessions.basePrefix = false
		if key == "b" {
			return m, m.changeLocalBase()
		}
	}
	if key == "g" {
		m.sessions.basePrefix = true
		return m, nil
	}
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
		matches := m.matchingSessionSkills()
		if len(matches) > 0 {
			switch {
			case is(key, k.PickDown):
				m.sessions.skillChoice = (m.sessions.skillChoice + 1) % len(matches)
				return m, nil
			case is(key, k.PickUp):
				m.sessions.skillChoice = (m.sessions.skillChoice + len(matches) - 1) % len(matches)
				return m, nil
			case is(key, k.NextFocus):
				i := min(m.sessions.skillChoice, len(matches)-1)
				m.sessions.input.SetValue("/skill " + matches[i].ID)
				m.sessions.input.CursorEnd()
				m.sessions.skillChoice = 0
				return m, nil
			}
		}
		before := m.sessions.input.Value()
		var cmd tea.Cmd
		m.sessions.input, cmd = m.sessions.input.Update(msg)
		if m.sessions.input.Value() != before {
			m.sessions.skillChoice = 0
		}
		return m, tea.Batch(cmd, m.loadSessionSkills())
	}
	switch {
	case is(key, k.ChangeBase):
		return m, m.changeLocalBase()
	case is(key, k.NextFilter):
		m.sessions.allHost = !m.sessions.allHost
		m.sessions.generation++
		m.sessions.loading, m.sessions.detailsLoading, m.sessions.metricsLoading, m.sessions.contextLoading = false, false, false, false
		m.sessions.selected = ""
		m.sessions.metrics = nil
		m.sessions.messages, m.sessions.changes, m.sessions.permissions, m.sessions.forms = nil, nil, nil, nil
		m.sessions.transcripts = map[int][]string{}
		m.sessions.markdown = map[int]map[string][]string{}
		return m, m.loadSessions()
	case is(key, k.Quit), is(key, k.ForceQuit):
		return m, tea.Quit
	case is(key, k.Help):
		m.help = true
	case is(key, k.Down):
		return m, m.selectSession(1)
	case is(key, k.Up):
		return m, m.selectSession(-1)
	case is(key, k.SessionPrompt):
		return m, m.openSessionPrompt()
	case is(key, k.SessionChild):
		return m, m.listSubagents()
	case is(key, k.Open):
		return m, m.openSessionReview()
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
	case is(key, k.SessionDeny) && len(m.sessions.permissions) > 0:
		return m, m.sessionPermission("reject")
	case is(key, k.SessionDeny):
		if m.sessions.deleteConfirm {
			return m, m.deleteSession(true)
		}
		return m, m.deleteSession(false)
	case is(key, k.SessionStop):
		return m, m.interruptSession()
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
	width := m.width - m.agentListWidth() - 2
	if m.sessionPaneVisible() {
		width = m.width - m.reviewWidth() - 2
	}
	lines := m.sessionTranscript(width)
	limit := max(len(lines)-max(m.panesHeight()-2, 0), 0)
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
	if lines, ok := m.sessions.transcripts[width]; ok {
		return lines
	}
	var lines []string
	cached := m.sessions.markdown[width]
	if cached == nil && m.sessions.markdown != nil {
		clear(m.sessions.markdown)
		cached = map[string][]string{}
		m.sessions.markdown[width] = cached
	}
	for _, message := range m.sessions.messages {
		role := ansi.Strip(message.Role)
		if role == "assistant" {
			role = "agent"
		}
		accent := lipgloss.NewStyle().Foreground(colorThread)
		if role == "user" {
			accent = primaryStyle
		}
		lines = append(lines, accent.Render("▌ ")+accent.Render(role))
		rendered, ok := cached[message.Text]
		if !ok {
			rendered = renderMarkdown(ansi.Strip(message.Text), max(width-2, 1), true)
			for i, line := range rendered {
				rendered[i] = ansi.Truncate(line, lipgloss.Width(strings.TrimRight(ansi.Strip(line), " ")), "")
			}
			if cached != nil {
				cached[message.Text] = rendered
			}
		}
		for _, line := range rendered {
			base := lipgloss.NewStyle().Background(colorPanel).Foreground(colorForeground)
			if role == "agent" {
				base = base.Foreground(colorThread)
			}
			lines = append(lines, accent.Render("▌ ")+base.Render(" "+line))
		}
		lines = append(lines, "")
	}
	if len(m.sessions.changes) > 0 {
		lines = append(lines, dimStyle.Render(" last turn changes"))
	}
	for _, change := range m.sessions.changes {
		lines = append(lines, primaryStyle.Render("▌ "+ansi.Strip(change.File))+"  "+counts(change.Additions, change.Deletions, lipgloss.NewStyle()), "")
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
	if m.sessions.transcripts != nil {
		clear(m.sessions.transcripts)
		m.sessions.transcripts[width] = lines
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
	input := box("prompt", ansi.Truncate(m.sessionPromptHint(), max(width-14, 0), "…"), strings.Split(m.sessions.input.View(), "\n"), width, min(5, height), focusColor(m.sessions.typing))
	return lipgloss.JoinVertical(lipgloss.Left, content, input)
}

func (m Model) sessionBranch(session harness.Session) string {
	ref := session.Ref
	if ref == "" && session.Directory == m.root && len(m.sessions.trees) == 1 && m.sessions.trees[0] == m.root {
		ref = m.sessions.currentBranch
	}
	if ref == "" {
		return "branch unknown"
	}
	return strings.TrimPrefix(ref, "refs/heads/")
}

func formatUsage(n int) string {
	for _, unit := range []struct {
		value  int
		suffix string
	}{{1_000_000_000, "B"}, {1_000_000, "M"}, {1_000, "k"}} {
		if n >= unit.value || n >= unit.value-unit.value/2000 {
			return fmt.Sprintf("%.0f%s", math.Round(float64(n)/float64(unit.value)), unit.suffix)
		}
	}
	return strconv.Itoa(n)
}

func (m Model) sessionsStatus() string {
	left := m.modeChip()
	if m.sessions.sending {
		left += " " + lipgloss.NewStyle().Foreground(colorPrimary).Render(spinnerFrames[m.spin%len(spinnerFrames)])
	}
	if session, ok := m.selectedSession(); ok && !m.sessions.binding {
		left += " " + primaryStyle.Render(iconBranch+" ") + ansi.Strip(m.sessionBranch(session))
	}
	right := m.statusMessage(m.width - lipgloss.Width(left) - 4)
	return statusBar(left, right, " ", m.width)
}

func (m Model) agentListWidth() int {
	return m.width
}

func (m Model) sessionRows() int {
	return max((m.panesHeight()-3)/3, 1)
}

func (m Model) firstSession() int {
	selected := slices.IndexFunc(m.sessions.list, func(s harness.Session) bool { return s.ID == m.sessions.selected })
	return max(selected-m.sessionRows()+1, 0)
}

func (m Model) sessionLines() []string {
	if m.sessions.loading && len(m.sessions.list) == 0 {
		return []string{dimStyle.Render(" loading…")}
	}
	if len(m.sessions.list) == 0 {
		return []string{dimStyle.Render(" no sessions")}
	}
	first := m.firstSession()
	visible := m.sessions.list[first:min(first+m.sessionRows(), len(m.sessions.list))]
	nameW, descW, productW, modelW, repoW, branchW, addW, delW, tokensW, costW := 5, 11, 7, 5, 10, 6, 1, 1, 6, 4
	for _, session := range visible {
		nameW = max(nameW, min(lipgloss.Width(ansi.Strip(session.Agent)), 18))
		descW = max(descW, min(lipgloss.Width(ansi.Strip(session.Title)), 48))
		productW = max(productW, min(lipgloss.Width(ansi.Strip(session.Product)), 12))
		modelW = max(modelW, min(lipgloss.Width(ansi.Strip(session.Model)), 24))
		repoW = max(repoW, min(lipgloss.Width(ansi.Strip(filepath.Base(session.Directory))), 32))
		branchW = max(branchW, min(lipgloss.Width(ansi.Strip(m.sessionBranch(session))), 36))
		if metric, ok := m.sessions.metrics[session.ID]; ok && metric.known {
			addW = max(addW, len(fmt.Sprintf("+%d", metric.additions)))
			delW = max(delW, len(fmt.Sprintf("-%d", metric.deletions)))
		}
		if usage, ok := m.sessions.contexts[session.ID]; ok {
			tokensW = max(tokensW, len(formatUsage(usage.tokens)))
		}
		if session.UsageKnown {
			costW = max(costW, len(fmt.Sprintf("$%.2f", session.Usage.Cost)))
		}
	}
	available := max(m.width-24, 0)
	total := func() int { return nameW + descW + productW + modelW + repoW + branchW + addW + delW + tokensW + costW }
	for total() > available && modelW > 12 {
		modelW--
	}
	for total() > available {
		reduced := false
		for _, column := range []struct {
			width *int
			min   int
		}{{&descW, 11}, {&repoW, 10}, {&branchW, 6}} {
			if total() > available && *column.width > column.min {
				*column.width--
				reduced = true
			}
		}
		if !reduced {
			break
		}
	}
	for _, column := range []struct {
		width *int
		min   int
	}{{&nameW, 5}, {&productW, 7}, {&tokensW, 6}, {&costW, 4}} {
		for total() > available && *column.width > column.min {
			*column.width--
		}
	}
	extra := max(available-total(), 0)
	descW += (extra + 2) / 3
	repoW += (extra + 1) / 3
	branchW += extra / 3
	columns := func(base lipgloss.Style, lead, name, description, repository, branch, add, del, product, model, tokens, cost string) string {
		dim, gap := base.Foreground(colorDim), base.Render("  ")
		return lead + cell(name, nameW, false, base) + gap + cell(description, descW, false, dim) + gap +
			cell(repository, repoW, false, dim) + gap + cell(branch, branchW, false, dim) + gap +
			cell(add, addW, true, base.Foreground(colorAdd)) + gap + cell(del, delW, true, base.Foreground(colorDel)) + gap +
			cell(product, productW, false, dim) + gap + cell(model, modelW, false, dim) + gap +
			cell(tokens, tokensW, true, dim) + gap + cell(cost, costW, true, dim)
	}
	lines := []string{columns(lipgloss.NewStyle(), "    ", "agent", "description", "repository", "branch", "+", "-", "product", "model", "tokens", "cost")}
	for _, session := range visible {
		base := lipgloss.NewStyle()
		bar := " "
		if session.ID == m.sessions.selected {
			base = base.Background(colorCursorline)
			bar = base.Foreground(colorPrimary).Render("▌")
		}
		name := session.Agent
		if name == "" {
			name = "agent"
		}
		description := session.Title
		if description == "" {
			description = session.ID
		}
		product, model := session.Product, session.Model
		if product == "" {
			product = "—"
		}
		if model == "" {
			model = "—"
		}
		branch := m.sessionBranch(session)
		if branch == "branch unknown" {
			branch = "unknown"
		}
		repository := filepath.Base(session.Directory)
		if !slices.Contains(m.sessions.trees, session.Directory) {
			repository += " · missing"
		}
		additions, deletions, tokens, cost := "—", "—", "—", "—"
		if metric, ok := m.sessions.metrics[session.ID]; ok && metric.known {
			additions, deletions = fmt.Sprintf("+%d", metric.additions), fmt.Sprintf("-%d", metric.deletions)
		}
		if usage, ok := m.sessions.contexts[session.ID]; ok {
			tokens = formatUsage(usage.tokens)
		}
		if session.UsageKnown {
			cost = fmt.Sprintf("$%.2f", session.Usage.Cost)
		}
		mark := "○"
		if session.Running || session.ID == m.sessions.promptID {
			mark = spinnerFrames[m.spin%len(spinnerFrames)]
		}
		blank := base.Render(strings.Repeat(" ", max(m.width-2, 0)))
		lines = append(lines, blank, columns(base, bar+base.Render(" ")+base.Foreground(colorPrimary).Render(mark)+base.Render(" "), name, description, repository, branch, additions, deletions, product, model, tokens, cost), blank)
	}
	return lines
}

func (m Model) renderSessions() string {
	if m.help {
		pane := box("help · "+label(m.keys.Cancel)+" closes", "", m.helpLines(), m.width, m.panesHeight(), colorPrimary)
		return lipgloss.JoinVertical(lipgloss.Left, m.tabBar(), pane, m.sessionsStatus(), ansiFit(m.footer(), m.width))
	}
	filter := "repository"
	if m.sessions.allHost {
		filter = "all projects"
	}
	pane := box("agents", filter+" · "+fmt.Sprint(len(m.sessions.list)), m.sessionLines(), m.width, m.panesHeight(), colorPrimary)
	footer := hints([]hint{{desc: "move", keys: []key.Binding{m.keys.Down, m.keys.Up}}, {desc: "prompt", keys: []key.Binding{m.keys.SessionPrompt}}, {desc: "review", keys: []key.Binding{m.keys.SessionReview}}, {desc: "delete", keys: []key.Binding{m.keys.SessionDelete}}, {desc: "target", keys: []key.Binding{m.keys.ChangeBase}}, {desc: "filter", keys: []key.Binding{m.keys.NextFilter}}})
	if m.modal.open {
		pane = m.renderModal(pane)
		footer = hints(m.modalHints())
	}
	return lipgloss.JoinVertical(lipgloss.Left, m.tabBar(), pane, m.sessionsStatus(), ansiFit(footer, m.width))
}
