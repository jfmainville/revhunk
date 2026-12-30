package tui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/jfmainville/revhunk/internal/review"
)

func TestApplyPanes_removesPaneWithoutID(t *testing.T) {
	m := Model{agentManager: agentManagerState{panes: []review.AgentPane{{ID: "old", Name: "Claude Code"}}}}
	m.applyPanes(panesMsg{panes: []review.AgentPane{{Name: "opencode"}}})
	if len(m.agentManager.panes) != 0 {
		t.Fatalf("pane without an active ID remained: %+v", m.agentManager.panes)
	}
}

func TestApplyPanes_filtersPaneWithoutID(t *testing.T) {
	m := Model{}
	m.applyPanes(panesMsg{panes: []review.AgentPane{{Name: "Claude Code"}, {ID: "active", Name: "Codex"}}})
	if len(m.agentManager.panes) != 1 || m.agentManager.panes[0].ID != "active" {
		t.Fatalf("active panes = %+v", m.agentManager.panes)
	}
}

type dashboardAgent struct {
	fakeAgent
	focused     review.AgentPane
	interrupted review.AgentPane
	started     review.AgentKind
	dir         string
}

func (a *dashboardAgent) Focus(_ context.Context, pane review.AgentPane) error {
	a.focused = pane
	return a.err
}

func (a *dashboardAgent) Interrupt(_ context.Context, pane review.AgentPane) error {
	a.interrupted = pane
	return a.err
}

func (a *dashboardAgent) Start(_ context.Context, kind review.AgentKind, dir, _ string) (review.AgentPane, error) {
	a.started, a.dir = kind, dir
	return review.AgentPane{ID: "new", Name: kind.Name}, a.err
}

func TestAgentStatusBadges(t *testing.T) {
	for _, tc := range []struct {
		state, label string
		style        lipgloss.Style
	}{
		{"working", "working", lipgloss.NewStyle().Background(colorPrimary).Foreground(colorOnPrimary)},
		{"idle", "idle", lipgloss.NewStyle().Background(colorAdd).Foreground(colorOnPrimary)},
		{"done", "done", lipgloss.NewStyle().Background(colorAdd).Foreground(colorOnPrimary)},
		{"needs_input", "needs input", lipgloss.NewStyle().Background(colorError).Foreground(colorOnPrimary)},
		{"blocked", "blocked", lipgloss.NewStyle().Background(colorError).Foreground(colorOnPrimary)},
		{"errored", "errored", lipgloss.NewStyle().Background(colorDel).Foreground(colorOnPrimary)},
		{"", "unknown", lipgloss.NewStyle().Background(colorDim).Foreground(colorOnPrimary)},
		{"custom", "custom", lipgloss.NewStyle().Background(colorDim).Foreground(colorOnPrimary)},
	} {
		t.Run(tc.state, func(t *testing.T) {
			if got, want := agentStatus(tc.state), tc.style.Render(" "+tc.label+" "); got != want {
				t.Fatalf("badge = %q, want %q", got, want)
			}
		})
	}
}

func TestAgentColumnsAlignAndFit(t *testing.T) {
	for _, width := range []int{160, 120, 100, 80, 48, 25} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			m := Model{width: width, height: 30, agentManager: agentManagerState{panes: []review.AgentPane{
				{ID: "id-1", Name: "Codex", Title: "restore agent dashboard controls and improve layout", State: "working", Worktree: "/repo/tree-one", Branch: "feature/agent-dashboard", Model: "model-a"},
				{ID: "id-2", Name: "Claude Code", Title: "second task", State: "needs_input", Worktree: "/repo/second", Branch: "beta", Model: "model-b"},
			}}}
			lines := m.agentLines()
			if len(lines) < 6 {
				t.Fatalf("lines = %q", lines)
			}
			header, first, second := ansi.Strip(lines[0]), ansi.Strip(lines[2]), ansi.Strip(lines[5])
			position := func(line, text string) int {
				i := strings.Index(line, text)
				if i < 0 {
					t.Fatalf("%q not in %q", text, line)
				}
				return lipgloss.Width(line[:i])
			}
			if position(header, "status") != 2 {
				t.Fatalf("status must be the first column: %q", header)
			}
			if strings.Contains(header, "description") && strings.Contains(header, "agent") {
				if position(header, "description") >= position(header, "agent") {
					t.Fatalf("agent must follow description: %q", header)
				}
			}
			if strings.Contains(header, "agent") {
				if got, want := position(first, "Codex"), position(header, "agent"); got != want {
					t.Fatalf("agent at %d, header at %d", got, want)
				}
			}
			if got, want := position(first, "working")-1, position(header, "status"); got != want {
				t.Fatalf("status at %d, header at %d", got, want)
			}
			if got, want := position(second, "needs input")-1, position(header, "status"); got != want {
				t.Fatalf("second status at %d, header at %d", got, want)
			}
			for _, line := range lines {
				if lipgloss.Width(line) > width-2 {
					t.Fatalf("line exceeds pane at width %d: %q", width, ansi.Strip(line))
				}
			}
			if width >= 100 && !strings.Contains(first, "feature/agent-dashboard") {
				t.Fatalf("branch was truncated at width %d: %s", width, first)
			}
			if width == 160 && !strings.Contains(first, "restore agent dashboard controls and improve") {
				t.Fatalf("description was truncated too early: %s", first)
			}
			if width == 120 && !strings.Contains(first, "restore agent dashboard controls") {
				t.Fatalf("description was truncated too early: %s", first)
			}
			if agentColumnStyle(1).GetForeground() != agentColumnStyle(2).GetForeground() {
				t.Fatal("description and agent should use the same foreground color")
			}
			if width == 160 {
				for _, pair := range [][2]string{{"restore agent dashboard controls", "description"}, {"Codex", "agent"}, {"tree-one", "worktree"}, {"feature/agent-dashboard", "branch"}, {"model-a", "model / pane"}} {
					if got, want := position(first, pair[0]), position(header, pair[1]); got != want {
						t.Errorf("%s at %d, header at %d", pair[0], got, want)
					}
				}
			}
		})
	}
}

func TestAgentDashboardUpdatesStatusBadge(t *testing.T) {
	m := Model{width: 80, height: 30, tab: tabAgents}
	m.applyAgentList(agentListMsg{panes: []review.AgentPane{{ID: "p1", Name: "Codex", State: "working"}}})
	if line := m.agentLines()[2]; !strings.Contains(line, agentStatus("working")) {
		t.Fatalf("working badge missing from %q", line)
	}
	m.applyAgentList(agentListMsg{panes: []review.AgentPane{{ID: "p1", Name: "Codex", State: "needs_input"}}})
	if line := m.agentLines()[2]; !strings.Contains(line, agentStatus("needs_input")) || strings.Contains(ansi.Strip(line), "working") {
		t.Fatalf("updated badge missing from %q", line)
	}
}

func TestAgentDashboardSelectsPromptsAndFocuses(t *testing.T) {
	a := &dashboardAgent{fakeAgent: fakeAgent{panes: []review.AgentPane{{ID: "one", Name: "Claude Code", State: "working", Directory: "/repo"}, {ID: "two", Name: "Codex", State: "done", Directory: "/repo/sub", Model: "o5"}}}}
	m := New(review.NewService(sample, &fakeStore{}, a, "feature"), "/repo", "main").WithAgentsTab()
	m = update(t, m, tea.WindowSizeMsg{Width: 120, Height: 30})
	m = update(t, m, agentListMsg{panes: []review.AgentPane{{ID: "one", Name: "Claude Code", State: "working", Directory: "/repo"}, {ID: "two", Name: "Codex", State: "done", Directory: "/repo/sub", Model: "o5"}}})
	if out := screen(m); !strings.Contains(out, "working") || !strings.Contains(out, "Codex") || !strings.Contains(out, "o5") || !strings.Contains(out, "Agents") {
		t.Fatalf("dashboard missing rows: %s", out)
	}
	m, _ = press(t, m, "j")
	m, cmd := press(t, m, "enter")
	m = run(t, m, cmd)
	if a.focused.ID != "two" {
		t.Fatalf("focused %+v", a.focused)
	}
	m, cmd = press(t, m, "ctrl+x")
	m = run(t, m, cmd)
	if a.interrupted.ID != "two" {
		t.Fatalf("interrupted %+v", a.interrupted)
	}
	m, _ = press(t, m, "p")
	if !m.modal.open || m.modal.title != "prompt · Codex" || len(m.modal.drops) != 0 {
		t.Fatal("prompt editor did not open for the selected agent")
	}
	m = typeText(t, m, "hello agent")
	m, cmd = press(t, m, "ctrl+s")
	m = run(t, m, cmd)
	if len(a.prompts) != 1 || a.prompts[0] != "hello agent" || a.sent[0].ID != "two" || !strings.Contains(m.notice, "Codex") {
		t.Fatalf("prompt = %q, sent = %+v, notice = %s", a.prompts, a.sent, m.notice)
	}
}

func TestAgentDashboardDeduplicatesAndRemovesInactivePanes(t *testing.T) {
	m := Model{tab: tabAgents, agentManager: agentManagerState{generation: 1, panes: []review.AgentPane{{ID: "p1", Session: "session-one", Name: "opencode", State: "idle", Title: "OpenCode"}}}}
	m.applyAgentList(agentListMsg{generation: 1, panes: []review.AgentPane{
		{ID: "p1", Session: "session-one", Name: "opencode"},
		{ID: "p1", Session: "session-one", Name: "opencode", State: "working"},
	}})
	if len(m.agentManager.panes) != 1 {
		t.Fatalf("duplicate pane count = %d, want 1", len(m.agentManager.panes))
	}
	pane := m.agentManager.panes[0]
	if pane.Title != "OpenCode" || pane.State != "working" {
		t.Fatalf("cleared session metadata = %+v", pane)
	}

	m.applyAgentList(agentListMsg{generation: 1, panes: []review.AgentPane{{ID: "p2", Session: "session-one", Name: "Codex", State: "done"}}})
	if len(m.agentManager.panes) != 1 || m.agentManager.panes[0].ID != "p2" || m.agentManager.panes[0].State != "done" {
		t.Fatalf("inactive pane retained or done agent removed: %+v", m.agentManager.panes)
	}
	m.applyAgentList(agentListMsg{generation: 1, panes: nil})
	if len(m.agentManager.panes) != 0 {
		t.Fatalf("inactive pane retained: %+v", m.agentManager.panes)
	}
}

func TestAgentDashboardPreservesSelectionAcrossSessions(t *testing.T) {
	m := Model{tab: tabAgents, agentManager: agentManagerState{
		panes:    []review.AgentPane{{ID: "shared", Session: "one"}, {ID: "shared", Session: "two"}},
		selected: 1,
	}}
	m.applyAgentList(agentListMsg{panes: []review.AgentPane{{ID: "shared", Session: "two"}, {ID: "shared", Session: "one"}}})
	if m.agentManager.selected != 0 || m.agentManager.panes[0].Session != "two" {
		t.Fatalf("selection = %d, panes = %+v", m.agentManager.selected, m.agentManager.panes)
	}
}

func TestPromptAgentModalOpensFromEverySection(t *testing.T) {
	for _, tab := range []int{tabReview, tabAgents, tabPullRequest} {
		t.Run(fmt.Sprint(tab), func(t *testing.T) {
			agent := &fakeAgent{panes: []review.AgentPane{{ID: "one", Name: "Claude Code"}}}
			m := New(review.NewService(sample, &fakeStore{}, agent, "feature"), "/repo", "main")
			m.tab = tab
			if tab == tabAgents {
				m.agentManager.panes = agent.panes
			}
			m, cmd := press(t, m, "P")
			if cmd != nil {
				m = run(t, m, cmd)
			}
			if !m.modal.open || len(m.modal.panes) != 1 || m.modal.title != "send a prompt" {
				t.Fatalf("prompt modal not open from section %d: %+v", tab, m.modal)
			}
			m = typeText(t, m, "prompt from this section")
			m, cmd = press(t, m, "ctrl+s")
			m = run(t, m, cmd)
			if len(agent.prompts) != 1 || agent.prompts[0] != "prompt from this section" || agent.sent[0].ID != "one" {
				t.Fatalf("prompt = %q, sent = %+v", agent.prompts, agent.sent)
			}
		})
	}
}

func TestPromptModalDoesNotSendToAnAgentThatClosed(t *testing.T) {
	agent := &fakeAgent{}
	m := New(review.NewService(sample, &fakeStore{}, agent, "feature"), "/repo", "main")
	m.width, m.height = 100, 30
	m.openAgentPrompt([]review.AgentPane{{ID: "closed", Name: "Codex"}})
	m.modal.area.SetValue("do the work")
	m, cmd := press(t, m, "ctrl+s")
	m = run(t, m, cmd)
	if m.modal.open || m.warning != "no agent is open in this session anymore, nothing was sent" || len(agent.prompts) != 0 {
		t.Fatalf("closed agent state = modal %t, warning %q, prompts %q", m.modal.open, m.warning, agent.prompts)
	}
}

func TestPromptModalValidatesAgentFilterAndPrompt(t *testing.T) {
	m := New(review.NewService(sample, &fakeStore{}, &fakeAgent{}, "feature"), "/repo", "main")
	m.width, m.height = 100, 30
	m.openAgentPrompt([]review.AgentPane{{ID: "one", Name: "Claude Code", State: "idle"}})
	m.modal.area.SetValue("  \n ")
	updated, _ := m.saveModal()
	m = updated.(Model)
	if m.modal.warning != "write a prompt before sending" {
		t.Fatalf("empty prompt warning = %q", m.modal.warning)
	}
	m.modal.area.SetValue("do the work")
	m.modal.drops[0].query = "missing"
	updated, _ = m.saveModal()
	m = updated.(Model)
	if m.modal.warning != "no agents match, clear the filter to pick one" {
		t.Fatalf("empty agent filter warning = %q", m.modal.warning)
	}
}

func TestPromptAgentModalReportsMissingAgentsAndListErrors(t *testing.T) {
	m := New(review.NewService(sample, &fakeStore{}, &fakeAgent{}, "feature"), "/repo", "main")
	updated, _ := m.Update(agentPromptPanesMsg{})
	m = updated.(Model)
	if m.modal.open || m.warning != "no agent is open in this session, start one with N in the Agents tab" {
		t.Fatalf("empty agents state = modal %+v, warning %q", m.modal, m.warning)
	}

	updated, _ = m.Update(agentPromptPanesMsg{err: errors.New("offline")})
	m = updated.(Model)
	if m.modal.open || m.err == nil || m.warning != "couldn't list active agents" {
		t.Fatalf("agent listing error = modal %+v, err %v, warning %q", m.modal, m.err, m.warning)
	}
}

func TestAgentDashboardPreservesSelectionAndFailedPrompt(t *testing.T) {
	a := &dashboardAgent{fakeAgent: fakeAgent{panes: []review.AgentPane{{ID: "one"}, {ID: "two", Name: "Codex"}}, err: errors.New("blocked")}}
	m := New(review.NewService(sample, &fakeStore{}, a, "feature"), "/repo", "main").WithAgentsTab()
	m = update(t, m, tea.WindowSizeMsg{Width: 120, Height: 30})
	m = update(t, m, agentListMsg{panes: []review.AgentPane{{ID: "one"}, {ID: "two", Name: "Codex"}}})
	m, _ = press(t, m, "j")
	m = update(t, m, agentListMsg{panes: []review.AgentPane{{ID: "two", Name: "Codex"}, {ID: "one"}}})
	if m.agentManager.selected != 0 {
		t.Fatal("selection moved to another agent")
	}
	m, _ = press(t, m, "p")
	m = typeText(t, m, "try again")
	m, cmd := press(t, m, "ctrl+s")
	m = run(t, m, cmd)
	if !m.modal.open || m.modal.area.Value() != "try again" || !strings.Contains(m.modal.warning, "blocked") {
		t.Fatalf("failed prompt lost: %+v", m.modal)
	}
}

func TestAgentDashboardStartsAndReviewsSelectedWorktree(t *testing.T) {
	a := &dashboardAgent{}
	m := New(review.NewService(sample, &fakeStore{}, a, "feature"), "/repo", "main").WithAgentsTab()
	m = update(t, m, tea.WindowSizeMsg{Width: 120, Height: 30})
	m.agentManager.panes = []review.AgentPane{{ID: "p", Directory: "/other/tree/sub", Worktree: "/other/tree"}}
	m.agentManager.available = []review.AgentKind{{ID: "codex", Name: "Codex"}}
	m, _ = press(t, m, "N")
	m, cmd := press(t, m, "ctrl+s")
	m = run(t, m, cmd)
	if a.started.ID != "codex" || a.dir != "/other/tree" {
		t.Fatalf("start = %+v at %s", a.started, a.dir)
	}
	var reviewed string
	m.agentManager.openReview = func(_ context.Context, dir, base string) (Model, error) {
		reviewed = dir + ":" + base
		return New(review.NewService(sample, &fakeStore{}, a, "feature"), dir, base), nil
	}
	m, cmd = press(t, m, "r")
	m = run(t, m, cmd)
	if reviewed != "/other/tree:main" || m.tab != tabReview || m.root != "/other/tree" {
		t.Fatalf("review %s tab %d root %s", reviewed, m.tab, m.root)
	}
}

func TestAgentPickerOnlyTargetsReviewedWorktree(t *testing.T) {
	a := &dashboardAgent{fakeAgent: fakeAgent{panes: []review.AgentPane{
		{ID: "current", Directory: "/repo/sub", Worktree: "/repo"},
		{ID: "nested", Directory: "/repo/nested", Worktree: "/repo/nested"},
		{ID: "linked", Directory: "/linked", Worktree: "/linked"},
	}}}
	m := New(review.NewService(sample, &fakeStore{}, a, "feature"), "/repo", "main")
	msg := m.listPanes(false)().(panesMsg)
	if len(msg.panes) != 1 || msg.panes[0].ID != "current" {
		t.Fatalf("review targets = %+v", msg.panes)
	}
}

func TestSelectedReviewAgentDoesNotFallBackToAnotherPane(t *testing.T) {
	a := &dashboardAgent{fakeAgent: fakeAgent{panes: []review.AgentPane{{ID: "selected", Session: "one", Worktree: "/repo"}, {ID: "other", Session: "two", Worktree: "/repo"}}}}
	m := New(review.NewService(sample, &fakeStore{}, a, "feature"), "/repo", "main")
	m.reviewPane = review.AgentPane{ID: "selected", Session: "one", Name: "Codex"}
	msg := m.listPanes(true)().(panesMsg)
	if msg.err != nil || len(msg.panes) != 1 || msg.panes[0].ID != "selected" {
		t.Fatalf("targets = %+v, %v", msg.panes, msg.err)
	}
	a.panes = a.panes[1:]
	msg = m.listPanes(true)().(panesMsg)
	if msg.err == nil || !strings.Contains(msg.err.Error(), "nothing was sent") {
		t.Fatalf("missing agent error = %v", msg.err)
	}
}

func TestAgentsTabOpensAndRefreshes(t *testing.T) {
	m, _ := loaded(t)
	m, cmd := press(t, m, "1")
	if m.tab != tabAgents || !m.agentManager.loading || cmd == nil {
		t.Fatalf("tab %d, loading %v", m.tab, m.agentManager.loading)
	}
}

func TestAgentDashboardIgnoresOldRefreshAndKeepsRowsOnError(t *testing.T) {
	m := Model{tab: tabAgents, agentManager: agentManagerState{generation: 2, panes: []review.AgentPane{{ID: "old"}}}}
	m.applyAgentList(agentListMsg{generation: 1, panes: []review.AgentPane{{ID: "stale"}}})
	m.applyAgentList(agentListMsg{generation: 2, err: errors.New("offline")})
	if len(m.agentManager.panes) != 1 || m.agentManager.panes[0].ID != "old" || m.err == nil {
		t.Fatalf("state = %+v, %v", m.agentManager, m.err)
	}
}
