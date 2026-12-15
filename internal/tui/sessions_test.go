package tui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/jfmainville/revhunk/internal/harness"
	"github.com/jfmainville/revhunk/internal/review"
)

type fakeHarness struct {
	list                                         []harness.Session
	agents                                       []harness.Agent
	messages                                     map[string][]harness.Message
	changes                                      []harness.Change
	permissions                                  []harness.Permission
	forms                                        []harness.Form
	prompts                                      []string
	parent, createdDir, createdRef, createdAgent string
	permissionDecision, formID, skillID          string
	answers                                      map[string]any
	interrupted                                  bool
	err                                          error
}

func (f *fakeHarness) Sessions(_ context.Context, dir string) ([]harness.Session, error) {
	var result []harness.Session
	for _, s := range f.list {
		if s.Directory == dir {
			result = append(result, s)
		}
	}
	return result, f.err
}
func (f *fakeHarness) ProjectSessions(context.Context, string) ([]harness.Session, error) {
	return slices.Clone(f.list), f.err
}
func (f *fakeHarness) Create(_ context.Context, dir, parent, ref, agent string) (harness.Session, error) {
	f.createdDir, f.parent, f.createdRef, f.createdAgent = dir, parent, ref, agent
	s := harness.Session{ID: "new", Title: "new", Directory: dir, ParentID: parent, Ref: ref}
	if f.err == nil {
		f.list = append(f.list, s)
	}
	return s, f.err
}
func (f *fakeHarness) Agents(context.Context, string) ([]harness.Agent, error) {
	if f.agents != nil {
		return f.agents, f.err
	}
	return []harness.Agent{{ID: "general", Name: "General"}}, f.err
}
func (f *fakeHarness) Bind(_ context.Context, dir, id, ref string) error {
	for i := range f.list {
		if f.list[i].Directory == dir && f.list[i].ID == id {
			f.list[i].Ref = ref
		}
	}
	return f.err
}
func (f *fakeHarness) Messages(_ context.Context, _, id string) ([]harness.Message, error) {
	return f.messages[id], f.err
}
func (f *fakeHarness) Changes(context.Context, string, string) ([]harness.Change, error) {
	return f.changes, f.err
}
func (f *fakeHarness) Prompt(_ context.Context, dir, id, text string) error {
	f.prompts = append(f.prompts, dir+"|"+id+"|"+text)
	return f.err
}
func (f *fakeHarness) Skills(context.Context, string) ([]harness.Skill, error) {
	return []harness.Skill{{ID: "skill-id", Name: "review"}}, f.err
}
func (f *fakeHarness) ActivateSkill(_ context.Context, _, _, id string) error {
	f.skillID = id
	return f.err
}
func (f *fakeHarness) Forms(context.Context, string, string) ([]harness.Form, error) {
	return f.forms, f.err
}
func (f *fakeHarness) ReplyForm(_ context.Context, _, _, id string, values map[string]any) error {
	f.formID, f.answers = id, values
	return f.err
}
func (f *fakeHarness) Permissions(context.Context, string, string) ([]harness.Permission, error) {
	return f.permissions, f.err
}
func (f *fakeHarness) ReplyPermission(_ context.Context, _, _, _, decision string) error {
	f.permissionDecision = decision
	return f.err
}
func (f *fakeHarness) Interrupt(context.Context, string, string) error {
	f.interrupted = true
	return f.err
}

func sessionsModel(t *testing.T, client *fakeHarness) Model {
	t.Helper()
	m, _ := loaded(t)
	m.root = "/repo"
	m = m.WithHarness(
		func(context.Context) (harness.Client, error) { return client, nil },
		func(context.Context) ([]string, error) { return []string{"/repo", "/repo-other"}, nil },
		func(_ context.Context, dir, branch string) (string, error) { return dir + "-worktrees/" + branch, nil },
		func(_ context.Context, dir string) (string, error) {
			if dir == "/repo-other" {
				return "refs/heads/other", nil
			}
			return "refs/heads/feature", nil
		},
		func(_ context.Context, _ string, name string) (string, error) {
			if name == "old" {
				return "refs/heads/old", nil
			}
			return "", errors.New("unknown branch")
		},
		func(_ context.Context, dir, owner, ref string) (Model, error) {
			st := &fakeStore{viewed: map[string]string{}}
			next := New(review.NewService(sample, st, nil, strings.TrimPrefix(ref, "refs/heads/")), dir, "main")
			return next, nil
		},
		nil,
	)
	m = update(t, m, tea.WindowSizeMsg{Width: 120, Height: 40})
	return pressRun(t, m, "1")
}

func TestSessionsShowsConversationAndChanges(t *testing.T) {
	f := &fakeHarness{list: []harness.Session{{ID: "one", Title: "Investigate", Directory: "/repo", Ref: "refs/heads/feature", Running: true}}, messages: map[string][]harness.Message{"one": {{ID: "u", Role: "user", Text: "question"}, {ID: "a", Role: "assistant", Text: "running tests\nall passed"}}}, changes: []harness.Change{{File: "a.go", Additions: 2, Deletions: 1, Patch: "-old\n+new"}}}
	m := sessionsModel(t, f)
	out := screen(m)
	for _, want := range []string{"Agents", "Review", "Pull Request", "Investigate", "question", "running tests", "a.go", "+2", "-1", "+new", "-old"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if m.sessions.selected != "one" || m.tab != tabSessions {
		t.Fatalf("selected=%q tab=%d", m.sessions.selected, m.tab)
	}
	m = pressRun(t, m, "i")
	m = typeText(t, m, "hello")
	m = pressRun(t, m, "ctrl+s")
	if !slices.Contains(f.prompts, "/repo|one|hello") || m.sessions.input.Value() != "" {
		t.Fatalf("prompts=%v input=%q", f.prompts, m.sessions.input.Value())
	}
	m = typeText(t, m, "/skill review")
	m = pressRun(t, m, "ctrl+s")
	if f.skillID != "skill-id" {
		t.Fatalf("skill = %q", f.skillID)
	}
}

func TestSessionConversationScrollsWithVimAndMouse(t *testing.T) {
	var lines []string
	for i := range 80 {
		lines = append(lines, fmt.Sprintf("message-%02d", i))
	}
	f := &fakeHarness{list: []harness.Session{{ID: "one", Directory: "/repo", Ref: "refs/heads/feature"}, {ID: "two", Directory: "/repo", Ref: "refs/heads/feature"}}, messages: map[string][]harness.Message{"one": {{Role: "user", Text: strings.Join(lines, "\n")}}}}
	m := sessionsModel(t, f)
	if !strings.Contains(screen(m), "message-79") || strings.Contains(screen(m), "message-00") {
		t.Fatal("conversation should start at the newest message")
	}
	m = pressRun(t, m, "tab", "k")
	if !m.sessions.conversationFocus || m.sessions.scroll != 1 || m.sessions.selected != "one" {
		t.Fatalf("vim scrolling changed selection or focus: %+v", m.sessions)
	}
	m = pressRun(t, m, "j")
	if m.sessions.scroll != 0 {
		t.Fatal("j should scroll back toward the latest message")
	}
	m, _ = wheel(t, m, m.sessionWidth()+3, paneTop+2, tea.MouseWheelUp)
	if m.sessions.scroll != 3 || !m.sessions.conversationFocus {
		t.Fatalf("wheel did not scroll conversation: %d", m.sessions.scroll)
	}
	m, _ = wheel(t, m, m.sessionWidth()+3, paneTop+2, tea.MouseWheelDown)
	if m.sessions.scroll != 0 {
		t.Fatalf("wheel down = %d", m.sessions.scroll)
	}
	m, cmd := click(t, m, 3, paneTop+3)
	m = drainCmd(t, m, cmd)
	if m.sessions.selected != "two" || m.sessions.conversationFocus {
		t.Fatalf("click did not select the second session: %q", m.sessions.selected)
	}
}

func TestSessionRefreshKeepsScrolledPosition(t *testing.T) {
	var lines []string
	for i := range 60 {
		lines = append(lines, fmt.Sprintf("line %d", i))
	}
	f := &fakeHarness{list: []harness.Session{{ID: "one", Directory: "/repo", Ref: "refs/heads/feature"}}, messages: map[string][]harness.Message{"one": {{Role: "user", Text: strings.Join(lines, "\n")}}}}
	m := sessionsModel(t, f)
	m = pressRun(t, m, "tab", "k", "k")
	before := m.sessions.scroll
	messages := append(slices.Clone(m.sessions.messages), harness.Message{Role: "assistant", Text: "new message"})
	m.applySessionDetails(sessionDetailsMsg{generation: m.sessions.generation, id: "one", messages: messages})
	if m.sessions.scroll <= before {
		t.Fatalf("new messages moved the scrolled view: before=%d after=%d", before, m.sessions.scroll)
	}
}

func TestSessionDiffUsesReviewThemeBackgrounds(t *testing.T) {
	m, _ := loaded(t)
	m.sessions.changes = []harness.Change{{File: "a.go", Patch: "-before\n+after"}}
	lines := strings.Join(m.sessionTranscript(30), "\n")
	add := lipgloss.NewStyle().Foreground(colorAdd).Background(colorAddBg).Width(30).Render(" +after")
	del := lipgloss.NewStyle().Foreground(colorDel).Background(colorDelBg).Width(30).Render(" -before")
	if !strings.Contains(lines, add) || !strings.Contains(lines, del) {
		t.Fatalf("diff rows do not use the review theme backgrounds: %q", lines)
	}
}

func TestSessionsKeepDraftsSeparateAndCreateSubagent(t *testing.T) {
	f := &fakeHarness{list: []harness.Session{{ID: "one", Directory: "/repo", Ref: "refs/heads/feature"}, {ID: "two", Directory: "/repo-other", Ref: "refs/heads/other"}}}
	m := sessionsModel(t, f)
	m = pressRun(t, m, "i")
	m = typeText(t, m, "draft one")
	m = pressRun(t, m, "esc", "j", "i")
	if m.sessions.input.Value() != "" {
		t.Fatalf("draft leaked to another session: %q", m.sessions.input.Value())
	}
	m = typeText(t, m, "draft two")
	m = pressRun(t, m, "esc", "k")
	if m.sessions.input.Value() != "draft one" {
		t.Fatalf("original draft = %q", m.sessions.input.Value())
	}
	m = pressRun(t, m, "N")
	if f.parent != "one" || f.createdDir != "/repo" || f.createdRef != "refs/heads/feature" || f.createdAgent != "general" || m.sessions.selected != "new" || !m.sessions.typing {
		t.Fatalf("subagent parent=%q dir=%q ref=%q selected=%q", f.parent, f.createdDir, f.createdRef, m.sessions.selected)
	}
	m = pressRun(t, m, "esc", "ctrl+t", "n")
	if f.parent != "" || f.createdDir != "/repo-other" || f.createdRef != "refs/heads/other" {
		t.Fatalf("new session dir=%q ref=%q parent=%q", f.createdDir, f.createdRef, f.parent)
	}
}

func TestCreateWorktreeStartsAnIsolatedSession(t *testing.T) {
	f := &fakeHarness{list: []harness.Session{{ID: "parent", Directory: "/repo", Ref: "refs/heads/feature"}}}
	m := sessionsModel(t, f)
	trees := []string{"/repo"}
	m.sessions.worktrees = func(context.Context) ([]string, error) { return slices.Clone(trees), nil }
	m.sessions.createWorktree = func(_ context.Context, dir, branch string) (string, error) {
		if dir != "/repo" || branch != "agent/task" {
			return "", errors.New("wrong worktree request")
		}
		path := "/repo-worktrees/agent/task"
		trees = append(trees, path)
		return path, nil
	}
	m.sessions.reference = func(_ context.Context, dir string) (string, error) {
		if dir == "/repo-worktrees/agent/task" {
			return "refs/heads/agent/task", nil
		}
		return "refs/heads/feature", nil
	}
	m = pressRun(t, m, "ctrl+n")
	if !m.sessions.creatingTree || !m.sessions.typing {
		t.Fatal("new worktree should ask for a branch name")
	}
	m = typeText(t, m, "agent/task")
	m = pressRun(t, m, "ctrl+s")
	if f.createdDir != "/repo-worktrees/agent/task" || f.createdRef != "refs/heads/agent/task" || m.sessions.selected != "new" {
		t.Fatalf("new session dir=%q ref=%q selected=%q", f.createdDir, f.createdRef, m.sessions.selected)
	}
}

func TestChooseSubagentWhenSeveralAreAvailable(t *testing.T) {
	f := &fakeHarness{list: []harness.Session{{ID: "parent", Directory: "/repo", Ref: "refs/heads/feature"}}, agents: []harness.Agent{{ID: "general", Name: "General"}, {ID: "explore", Name: "Explore"}}}
	m := sessionsModel(t, f)
	m = pressRun(t, m, "N")
	if len(m.sessions.choices) != 2 || !strings.Contains(screen(m), "Explore") {
		t.Fatal("should offer the available subagents")
	}
	m = pressRun(t, m, "j", "enter")
	if f.parent != "parent" || f.createdAgent != "explore" {
		t.Fatalf("created parent=%q agent=%q", f.parent, f.createdAgent)
	}
}

func TestSessionReviewUsesStoredBranchAndBindsOlderSessions(t *testing.T) {
	f := &fakeHarness{list: []harness.Session{{ID: "old", Directory: "/repo", Ref: "refs/heads/old"}}}
	m := sessionsModel(t, f)
	m = pressRun(t, m, "r")
	if m.tab != tabAgent || m.reviewRef != "refs/heads/old" || m.svc.Branch() != "old" {
		t.Fatalf("review tab=%d ref=%q branch=%q", m.tab, m.reviewRef, m.svc.Branch())
	}
	f = &fakeHarness{list: []harness.Session{{ID: "legacy", Directory: "/repo"}}}
	m = sessionsModel(t, f)
	m = pressRun(t, m, "r")
	if !m.sessions.binding || !strings.Contains(screen(m), "no recorded branch") {
		t.Fatal("legacy session should ask for its branch")
	}
	m = typeText(t, m, "old")
	m = pressRun(t, m, "ctrl+s")
	if m.tab != tabAgent || m.reviewRef != "refs/heads/old" || f.list[0].Ref != "refs/heads/old" {
		t.Fatalf("binding not saved: tab=%d ref=%q session=%+v", m.tab, m.reviewRef, f.list[0])
	}
}

func TestPastSessionWithRemovedWorktreeReviewsItsOwnBranch(t *testing.T) {
	f := &fakeHarness{list: []harness.Session{{ID: "old", Title: "Past", Directory: "/removed", Ref: "refs/heads/old"}}, messages: map[string][]harness.Message{"old": {{Role: "user", Text: "earlier conversation"}}}}
	m := sessionsModel(t, f)
	if m.sessions.selected != "old" || !strings.Contains(screen(m), "worktree missing") || !strings.Contains(screen(m), "earlier conversation") {
		t.Fatalf("past session missing:\n%s", screen(m))
	}
	owner := ""
	m.sessions.review = func(_ context.Context, dir, sessionDir, ref string) (Model, error) {
		owner = sessionDir
		return New(review.NewService(sample, &fakeStore{viewed: map[string]string{}}, nil, strings.TrimPrefix(ref, "refs/heads/")), dir, "main"), nil
	}
	m = pressRun(t, m, "r")
	if m.tab != tabAgent || m.svc.Branch() != "old" || m.root != "/repo" || owner != "/removed" || m.reviewSessionDir != "/removed" {
		t.Fatalf("wrong past review root=%q owner=%q branch=%q", m.root, owner, m.svc.Branch())
	}
	m = pressRun(t, m, "S")
	if !strings.Contains(m.warning, "worktree is unavailable") || len(f.prompts) != 0 {
		t.Fatal("should not send comments to another worktree")
	}
}

func TestSessionReviewShowsConversationBesideDiff(t *testing.T) {
	f := &fakeHarness{list: []harness.Session{{ID: "one", Title: "Agent", Directory: "/repo", Ref: "refs/heads/feature"}}, messages: map[string][]harness.Message{"one": {{Role: "user", Text: "please fix this"}, {Role: "assistant", Text: "working on it"}}}}
	m := sessionsModel(t, f)
	m = pressRun(t, m, "r")
	if !m.sessionPaneVisible() || !strings.Contains(screen(m), "diff") || !strings.Contains(screen(m), "working on it") {
		t.Fatalf("review and agent are not both visible:\n%s", screen(m))
	}
	for range 6 {
		if m.focus == focusSession {
			break
		}
		m = pressRun(t, m, "tab")
	}
	if m.focus != focusSession {
		t.Fatal("could not focus the agent pane")
	}
	m = pressRun(t, m, "i")
	m = typeText(t, m, "follow up")
	m = pressRun(t, m, "ctrl+s")
	if !slices.Contains(f.prompts, "/repo|one|follow up") {
		t.Fatalf("prompt was not sent: %v", f.prompts)
	}
	m = pressRun(t, m, "esc", "P")
	if m.sessionPaneVisible() || m.focus != focusDiff {
		t.Fatal("P should hide the pane and return focus to the diff")
	}
	m = pressRun(t, m, "P")
	if !m.sessionPaneVisible() {
		t.Fatal("P should restore the agent pane")
	}
}

func TestReviewConnectsAndSendsToTheNativeSession(t *testing.T) {
	f := &fakeHarness{list: []harness.Session{{ID: "one", Title: "Task", Directory: "/repo", Ref: "refs/heads/feature"}}}
	base := sessionsModel(t, f)
	m := withComment(t, &fakeAgent{})
	m.root, m.sessions = "/repo", base.sessions
	m.sessions.client = nil
	m = pressRun(t, m, "S")
	if len(f.prompts) != 1 || !strings.HasPrefix(f.prompts[0], "/repo|one|") || len(m.comments) == 0 || !m.comments[0].Sent {
		t.Fatalf("review comment not sent to native session: prompts=%v comments=%+v", f.prompts, m.comments)
	}
	if cmd := m.applyReviewConnect(reviewConnectMsg{directory: "/other", client: f}); cmd != nil {
		t.Fatal("accepted stale connection")
	}
}

func TestReviewFallsBackWhenOpenCodeIsUnavailable(t *testing.T) {
	external := &fakeAgent{panes: []review.AgentPane{{ID: "w1", Name: "Claude Code"}}}
	m := withComment(t, external)
	m.root = "/repo"
	m.sessions.connect = func(context.Context) (harness.Client, error) { return nil, errors.New("not installed") }
	m = pressRun(t, m, "S")
	if len(external.sent) != 1 || external.sent[0].ID != "w1" {
		t.Fatalf("external session did not receive comment: %+v", external.sent)
	}
}

func TestReviewAgentPaneMouseScrollAndFocus(t *testing.T) {
	var lines []string
	for i := range 70 {
		lines = append(lines, fmt.Sprintf("line %d", i))
	}
	f := &fakeHarness{list: []harness.Session{{ID: "one", Directory: "/repo", Ref: "refs/heads/feature"}}, messages: map[string][]harness.Message{"one": {{Role: "user", Text: strings.Join(lines, "\n")}}}}
	m := pressRun(t, sessionsModel(t, f), "r")
	m, _ = wheel(t, m, m.reviewWidth()+2, paneTop+2, tea.MouseWheelUp)
	if m.focus != focusSession || m.sessions.scroll != 3 {
		t.Fatalf("review agent scroll=%d focus=%d", m.sessions.scroll, m.focus)
	}
	m, _ = wheel(t, m, m.reviewWidth()+2, paneTop+2, tea.MouseWheelDown)
	if m.sessions.scroll != 0 {
		t.Fatal("mouse wheel did not scroll toward the bottom")
	}
	m, _ = click(t, m, m.reviewWidth()+2, paneTop+m.panesHeight()-3)
	if !m.sessions.typing {
		t.Fatal("clicking the agent input should focus it")
	}
}

func TestSessionPermissionAndForms(t *testing.T) {
	f := &fakeHarness{list: []harness.Session{{ID: "one", Directory: "/repo", Ref: "refs/heads/feature"}}, permissions: []harness.Permission{{ID: "p1", Action: "shell", Resources: []string{"git status"}}}}
	m := sessionsModel(t, f)
	if !strings.Contains(screen(m), "git status") {
		t.Fatal("permission details missing")
	}
	m = pressRun(t, m, "a")
	if f.permissionDecision != "once" {
		t.Fatalf("permission decision = %q", f.permissionDecision)
	}
	m = pressRun(t, m, "A")
	if f.permissionDecision != "always" {
		t.Fatalf("permission decision = %q", f.permissionDecision)
	}
	m = pressRun(t, m, "d")
	if f.permissionDecision != "reject" {
		t.Fatalf("permission decision = %q", f.permissionDecision)
	}
	f.forms = []harness.Form{{ID: "f1", SessionID: "one", Title: "Continue?", Fields: []map[string]any{{"key": "answer", "type": "string"}}}}
	m.sessions.forms = f.forms
	m = pressRun(t, m, "i")
	m = typeText(t, m, "yes")
	m = pressRun(t, m, "ctrl+s")
	if f.formID != "f1" || f.answers["answer"] != "yes" {
		t.Fatalf("form answer = %q %v", f.formID, f.answers)
	}
	m = pressRun(t, m, "esc", "ctrl+x")
	if !f.interrupted {
		t.Fatal("interrupt not sent")
	}
}

func TestHistoricalReviewDoesNotOpenTheWrongWorktreeFile(t *testing.T) {
	m, _ := loaded(t)
	m.root = t.TempDir()
	if err := os.WriteFile(filepath.Join(m.root, "README.md"), []byte("other branch"), 0o644); err != nil {
		t.Fatal(err)
	}
	m.reviewRef = "refs/heads/old"
	m.sessions.reference = func(context.Context, string) (string, error) { return "refs/heads/current", nil }
	cmd := m.openFile()
	if cmd == nil {
		t.Fatal("expected branch validation")
	}
	updated, next := m.Update(cmd())
	m = updated.(Model)
	if next != nil || !strings.Contains(m.warning, "not checked out") {
		t.Fatalf("opened wrong file or omitted warning: %q", m.warning)
	}
	m.sessions.reference = func(context.Context, string) (string, error) { return "refs/heads/old", nil }
	cmd = m.openFile()
	updated, next = m.Update(cmd())
	if updated.(Model).warning != m.warning || next == nil {
		t.Fatal("matching worktree should allow opening the editor")
	}
}

func TestFormAnswer(t *testing.T) {
	for _, tc := range []struct {
		kind, input, want string
		bad               bool
	}{
		{"string", "yes", "yes", false}, {"integer", "42", "42", false}, {"number", "1.5", "1.5", false}, {"boolean", "true", "true", false}, {"integer", "x", "", true}, {"boolean", "maybe", "", true}, {"external", "x", "", true},
	} {
		t.Run(tc.kind+tc.input, func(t *testing.T) {
			got, err := formAnswer(harness.Form{Fields: []map[string]any{{"key": "x", "type": tc.kind}}}, tc.input)
			if (err != nil) != tc.bad || !tc.bad && fmt.Sprint(got["x"]) != tc.want {
				t.Fatalf("answer=%v err=%v", got, err)
			}
		})
	}
	if _, err := formAnswer(harness.Form{Fields: []map[string]any{{"type": "string"}}}, "x"); err == nil {
		t.Fatal("accepted missing field key")
	}
	options := []any{map[string]any{"value": "yes", "label": "Approve"}, map[string]any{"value": "no", "label": "Reject"}}
	single := harness.Form{Fields: []map[string]any{{"key": "choice", "type": "string", "options": options}}}
	if a, err := formAnswer(single, "2"); err != nil || a["choice"] != "no" {
		t.Fatalf("option answer=%v err=%v", a, err)
	}
	if a, err := formAnswer(single, "approve"); err != nil || a["choice"] != "yes" {
		t.Fatalf("label answer=%v err=%v", a, err)
	}
	multi := harness.Form{Fields: []map[string]any{{"key": "choices", "type": "multiselect", "options": options}}}
	if a, err := formAnswer(multi, "1, Reject"); err != nil || !slices.Equal(a["choices"].([]string), []string{"yes", "no"}) {
		t.Fatalf("multiple answer=%v err=%v", a, err)
	}
	form := harness.Form{Fields: []map[string]any{{"key": "a"}, {"key": "b"}}}
	if a, err := formAnswer(form, `{"a":"x","b":2}`); err != nil || a["a"] != "x" {
		t.Fatalf("JSON answer=%v err=%v", a, err)
	}
	if _, err := formAnswer(form, `x`); err == nil {
		t.Fatal("accepted invalid JSON")
	}
}
