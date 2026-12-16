package tui

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/jfmainville/revhunk/internal/harness"
	"github.com/jfmainville/revhunk/internal/review"
)

type fakeHarness struct {
	list                                         []harness.Session
	hostList                                     []harness.Session
	agents                                       []harness.Agent
	skills                                       []harness.Skill
	skillsDirs                                   []string
	skillsErr                                    error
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
func (f *fakeHarness) AllSessions(context.Context) ([]harness.Session, error) {
	if f.hostList != nil {
		return slices.Clone(f.hostList), f.err
	}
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
func (f *fakeHarness) Remove(_ context.Context, dir, id string) error {
	for i := range f.list {
		if f.list[i].Directory == dir && f.list[i].ID == id {
			f.list = append(f.list[:i], f.list[i+1:]...)
			break
		}
	}
	return f.err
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
func (f *fakeHarness) Skills(_ context.Context, dir string) ([]harness.Skill, error) {
	f.skillsDirs = append(f.skillsDirs, dir)
	if f.skillsErr != nil {
		return nil, f.skillsErr
	}
	if f.skills != nil {
		return f.skills, f.err
	}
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
		func(_ context.Context, _, _, _ string, _ bool) ([]review.File, error) {
			var files []review.File
			for _, change := range client.changes {
				files = append(files, review.File{Additions: change.Additions, Deletions: change.Deletions})
			}
			return files, client.err
		},
		nil,
	)
	m = update(t, m, tea.WindowSizeMsg{Width: 120, Height: 40})
	return pressRun(t, m, "1")
}

func TestSessionsShowsTableColumns(t *testing.T) {
	f := &fakeHarness{list: []harness.Session{{ID: "one", Title: "Investigate", Directory: "/repo", Ref: "refs/heads/feature", Running: true}}, changes: []harness.Change{{File: "a.go", Additions: 2, Deletions: 1, Patch: "-old\n+new"}}}
	m := sessionsModel(t, f)
	out := screen(m)
	for _, want := range []string{"Agents", "Review", "Pull Request", "Investigate", "desc", "product", "repository", "branch", "tokens", "cost", "feature"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if m.sessions.selected != "one" || m.tab != tabSessions {
		t.Fatalf("selected=%q tab=%d", m.sessions.selected, m.tab)
	}
}

func TestAgentsHostFilterShowsOtherProjects(t *testing.T) {
	f := &fakeHarness{
		list:     []harness.Session{{ID: "one", Directory: "/repo", Ref: "refs/heads/feature"}},
		hostList: []harness.Session{{ID: "one", Directory: "/repo", Ref: "refs/heads/feature"}, {ID: "other", Directory: "/another-project", Ref: "refs/heads/main"}},
	}
	m := sessionsModel(t, f)
	if strings.Contains(screen(m), "another-project") {
		t.Fatal("repository filter included another project")
	}
	m = pressRun(t, m, "s")
	if !m.sessions.allHost || !strings.Contains(screen(m), "all projects") || !strings.Contains(screen(m), "another-p") {
		t.Fatalf("host filter did not show other projects:\n%s", screen(m))
	}
}

func TestNewAgentOptionIsUnavailable(t *testing.T) {
	f := &fakeHarness{list: []harness.Session{{ID: "one", Directory: "/repo", Ref: "refs/heads/feature"}}}
	m, err := sessionsModel(t, f).WithKeys(map[string][]string{"session-new": {"ctrl+p"}})
	if err != nil {
		t.Fatalf("existing key configuration should remain valid: %v", err)
	}
	m = pressRun(t, m, "n", "ctrl+p")
	if m.modal.open || f.createdDir != "" || strings.Contains(screen(m), "new session") {
		t.Fatal("new-agent option should not be available")
	}
	m = pressRun(t, m, "?")
	if strings.Contains(screen(m), "new session") {
		t.Fatal("help should not advertise the removed option")
	}
}

func TestWorktreeAndChildSessionCreationRemainAvailable(t *testing.T) {
	t.Run("child", func(t *testing.T) {
		f := &fakeHarness{list: []harness.Session{{ID: "parent", Directory: "/repo", Ref: "refs/heads/feature"}}}
		m := pressRun(t, sessionsModel(t, f), "N")
		if f.parent != "parent" || f.createdAgent != "general" || m.sessions.selected != "new" {
			t.Fatalf("child session was not created: %+v", f)
		}
	})
	t.Run("worktree", func(t *testing.T) {
		f := &fakeHarness{list: []harness.Session{{ID: "one", Directory: "/repo", Ref: "refs/heads/feature"}}}
		m := pressRun(t, sessionsModel(t, f), "ctrl+n")
		m = typeText(t, m, "topic")
		m = pressRun(t, m, "ctrl+s")
		if f.createdDir != "/repo-worktrees/topic" || m.sessions.selected != "new" {
			t.Fatalf("worktree session was not created: directory=%q selected=%q", f.createdDir, m.sessions.selected)
		}
	})
}

func TestAgentTableLayoutAndMouseRows(t *testing.T) {
	f := &fakeHarness{list: []harness.Session{
		{ID: "one", Agent: "builder", Title: "A longer description", Product: "Another", Model: "vendor/model", Directory: "/repo", Ref: "refs/heads/feature", Running: true, UsageKnown: true, Usage: harness.Usage{Input: 1100, Output: 200, Cost: 1.2345}},
		{ID: "two", Agent: "planner", Title: "Second description", Directory: "/repo", Ref: "refs/heads/feature"},
	}, changes: []harness.Change{{Additions: 12, Deletions: 3}}}
	m := sessionsModel(t, f)
	lines := m.sessionLines()
	if len(lines) != 7 || strings.TrimSpace(ansi.Strip(lines[1])) != "" || strings.TrimSpace(ansi.Strip(lines[3])) != "" {
		t.Fatalf("rows should have centered content: %q", lines)
	}
	header, row := ansi.Strip(lines[0]), ansi.Strip(lines[2])
	if got, want := strings.Fields(header), []string{"agent", "description", "repository", "branch", "+", "-", "product", "model", "tokens", "cost"}; !slices.Equal(got, want) {
		t.Fatalf("column order = %v, want %v", got, want)
	}
	for _, pair := range [][2]string{{"agent", "builder"}, {"description", "A longer description"}, {"product", "Another"}, {"model", "vendor/model"}} {
		if lipgloss.Width(header[:strings.Index(header, pair[0])]) != lipgloss.Width(row[:strings.Index(row, pair[1])]) {
			t.Errorf("%s column is misaligned: %q / %q", pair[0], header, row)
		}
	}
	for _, pair := range [][2]string{{"+", "+12"}, {"-", "-3"}} {
		headerEnd := strings.Index(header, pair[0]) + len(pair[0])
		rowEnd := strings.Index(row, pair[1]) + len(pair[1])
		if headerEnd < len(pair[0]) || rowEnd < len(pair[1]) || lipgloss.Width(header[:headerEnd]) != lipgloss.Width(row[:rowEnd]) {
			t.Errorf("%s column is misaligned: %q / %q", pair[0], header, row)
		}
	}
	if lipgloss.Width(row) != m.width-2 || !strings.Contains(row, spinnerFrames[m.spin%len(spinnerFrames)]) || !strings.HasSuffix(row, "$1.23") {
		t.Fatalf("table row width, activity or cost is incorrect: %q", row)
	}
	next := update(t, m, statusTickMsg{})
	if !strings.Contains(ansi.Strip(next.sessionLines()[2]), spinnerFrames[next.spin%len(spinnerFrames)]) || strings.Contains(ansi.Strip(next.sessionsStatus()), spinnerFrames[next.spin%len(spinnerFrames)]) {
		t.Fatal("activity animation should appear in the table, not the status line")
	}
	clicked, cmd := m.sessionsMouse(tea.MouseClickMsg{X: 3, Y: paneTop + 6, Button: tea.MouseLeft})
	m = drainCmd(t, clicked.(Model), cmd)
	if m.sessions.selected != "two" {
		t.Fatalf("click in second three-line row selected %q", m.sessions.selected)
	}
}

func TestAgentDescriptionWidthIsLimited(t *testing.T) {
	f := &fakeHarness{list: []harness.Session{{ID: "one", Title: strings.Repeat("long description ", 20), Directory: "/repo", Ref: "refs/heads/feature"}}}
	m := sessionsModel(t, f)
	for _, width := range []int{120, 200} {
		m.width = width
		lines := m.sessionLines()
		header := ansi.Strip(lines[0])
		description := strings.Index(header, "description")
		repository := strings.Index(header, "repository")
		if description < 0 || repository < 0 || lipgloss.Width(header[description:repository]) > min(32, width/5)+2 {
			t.Fatalf("description column too wide at %d: %q", width, header)
		}
		if got := lipgloss.Width(lines[2]); got != width-2 {
			t.Fatalf("row width = %d, want %d", got, width-2)
		}
	}
}

func TestSessionBranchFallsBackOnlyForSingleWorktree(t *testing.T) {
	f := &fakeHarness{list: []harness.Session{{ID: "old", Directory: "/repo"}, {ID: "other", Directory: "/elsewhere"}}}
	m := sessionsModel(t, f)
	m.sessions.worktrees = func(context.Context) ([]string, error) { return []string{"/repo"}, nil }
	m.sessions.loading = false
	m = drainCmd(t, m, m.loadSessions())
	if got := m.sessionBranch(m.sessions.list[0]); got != "feature" || m.sessions.list[0].Ref != "" {
		t.Fatalf("fallback branch = %q, recorded ref = %q", got, m.sessions.list[0].Ref)
	}
	if got := m.sessionBranch(m.sessions.list[1]); got != "branch unknown" {
		t.Fatalf("unrelated session branch = %q", got)
	}
	m.sessions.list[0].Ref = "refs/heads/recorded"
	if got := m.sessionBranch(m.sessions.list[0]); got != "recorded" {
		t.Fatalf("recorded branch replaced by fallback: %q", got)
	}
	m.sessions.list[0].Ref = ""
	m.sessions.trees = append(m.sessions.trees, "/linked")
	if got := m.sessionBranch(m.sessions.list[0]); got != "branch unknown" {
		t.Fatalf("fallback used with linked worktrees: %q", got)
	}
}

func TestSessionMetricsUseBranchDiffAndKeepLastSuccess(t *testing.T) {
	f := &fakeHarness{list: []harness.Session{
		{ID: "one", Directory: "/repo", Ref: "refs/heads/feature", Running: true},
		{ID: "two", Directory: "/repo", Ref: "refs/heads/feature"},
	}, changes: []harness.Change{{Additions: 99, Deletions: 99}}}
	m := sessionsModel(t, f)
	calls, fail := 0, false
	additions := 7
	m.sessions.diff = func(_ context.Context, dir, base, ref string, live bool) ([]review.File, error) {
		calls++
		if dir != "/repo" || base != m.base || ref != "refs/heads/feature" || !live {
			t.Errorf("unexpected diff: %q %q %q %v", dir, base, ref, live)
		}
		if fail {
			return nil, errors.New("temporary failure")
		}
		return []review.File{{Additions: additions, Deletions: 2}}, nil
	}
	m.sessions.metrics = map[string]sessionMetrics{"one": {known: true, additions: 3, deletions: 1}, "two": {known: true, additions: 3, deletions: 1}}
	cmd := m.loadSessionMetrics()
	if cmd == nil || m.sessions.metrics["one"].additions != 3 || m.loadSessionMetrics() != nil {
		t.Fatal("refresh should retain previous totals and avoid overlapping requests")
	}
	m.applySessionMetrics(cmd().(sessionMetricsMsg))
	if calls != 1 || m.sessions.metrics["one"].additions != 7 || m.sessions.metrics["two"].additions != 7 {
		t.Fatalf("branch totals not shared: calls=%d metrics=%+v", calls, m.sessions.metrics)
	}
	fail = true
	m.applySessionMetrics(m.loadSessionMetrics()().(sessionMetricsMsg))
	if m.sessions.metrics["one"].additions != 7 {
		t.Fatal("failed refresh should not erase the last totals")
	}
	fail, additions = false, 11
	m.applySessionMetrics(m.loadSessionMetrics()().(sessionMetricsMsg))
	if m.sessions.metrics["one"].additions != 11 || m.sessions.metrics["one"].deletions != 2 {
		t.Fatalf("updated branch totals = %+v", m.sessions.metrics["one"])
	}
}

func TestSessionMetricsChooseWorktreeOrHistoricalBranch(t *testing.T) {
	for _, tc := range []struct {
		name, dir, ref, wantDir, wantRef string
		trees                            []string
		allHost, live, wantRequest       bool
	}{
		{name: "checked out worktree", dir: "/linked", ref: "refs/heads/topic", trees: []string{"/repo", "/linked"}, wantDir: "/linked", wantRef: "refs/heads/topic", live: true, wantRequest: true},
		{name: "removed worktree", dir: "/removed", ref: "refs/heads/topic", trees: []string{"/repo"}, wantDir: "/repo", wantRef: "refs/heads/topic", wantRequest: true},
		{name: "single worktree fallback", dir: "/repo", trees: []string{"/repo"}, wantDir: "/repo", wantRef: "refs/heads/feature", live: true, wantRequest: true},
		{name: "unknown with linked worktree", dir: "/repo", trees: []string{"/repo", "/linked"}},
		{name: "unrelated host project", dir: "/other", ref: "refs/heads/topic", trees: []string{"/repo"}, allHost: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := sessionsModel(t, &fakeHarness{})
			m.sessions.list = []harness.Session{{ID: "one", Directory: tc.dir, Ref: tc.ref}}
			m.sessions.trees, m.sessions.currentBranch, m.sessions.allHost = tc.trees, "refs/heads/feature", tc.allHost
			called := false
			m.sessions.diff = func(_ context.Context, dir, _ string, ref string, live bool) ([]review.File, error) {
				called = true
				if dir != tc.wantDir || ref != tc.wantRef || live != tc.live {
					t.Errorf("diff target = %q %q %v", dir, ref, live)
				}
				return []review.File{{Additions: 2}}, nil
			}
			cmd := m.loadSessionMetrics()
			if (cmd != nil) != tc.wantRequest {
				t.Fatalf("request = %v, want %v", cmd != nil, tc.wantRequest)
			}
			if cmd != nil {
				m.applySessionMetrics(cmd().(sessionMetricsMsg))
				if !called || m.sessions.metrics["one"].additions != 2 {
					t.Fatal("diff totals were not applied")
				}
			}
		})
	}
}

func TestFormatUsageRoundsWholeUnits(t *testing.T) {
	for n, want := range map[int]string{0: "0", 999: "999", 1200: "1k", 1500: "2k", 999500: "1M", 1_500_000: "2M"} {
		if got := formatUsage(n); got != want {
			t.Errorf("formatUsage(%d) = %q, want %q", n, got, want)
		}
	}
}

func TestAgentStatusShowsPendingQuestionAndPermission(t *testing.T) {
	f := &fakeHarness{list: []harness.Session{
		{ID: "one", Directory: "/repo", Ref: "refs/heads/feature"},
		{ID: "two", Directory: "/repo", Ref: "refs/heads/feature"},
	}}
	m := sessionsModel(t, f)
	m.err, m.warning, m.notice = nil, "", ""
	m = update(t, m, sessionDetailsMsg{generation: m.sessions.generation, id: "one", forms: []harness.Form{{ID: "form"}}})
	if got := screen(m); !strings.Contains(got, "agent waiting for an answer") {
		t.Fatalf("missing question notification:\n%s", got)
	}
	m.shownAt = now().Add(-2 * statusFor)
	m = update(t, m, statusTickMsg{})
	if _, message := m.status(); message != "agent waiting for an answer" {
		t.Fatalf("question notification expired: %q", message)
	}
	m = update(t, m, sessionDetailsMsg{generation: m.sessions.generation, id: "one", forms: []harness.Form{{ID: "form"}}, permissions: []harness.Permission{{ID: "permission"}}})
	if got := screen(m); !strings.Contains(got, "agent blocked: permission required") {
		t.Fatalf("missing permission notification:\n%s", got)
	}
	m.err = errors.New("connection failed")
	if _, message := m.status(); message != "connection failed" {
		t.Fatalf("errors should take precedence: %q", message)
	}
	m.err = nil
	m = update(t, m, sessionDetailsMsg{generation: m.sessions.generation, id: "one"})
	if _, message := m.status(); message != "" {
		t.Fatalf("notification did not clear: %q", message)
	}
	m = update(t, m, sessionDetailsMsg{generation: m.sessions.generation, id: "one", forms: []harness.Form{{ID: "form"}}})
	m = pressRun(t, m, "j")
	if m.sessions.selected != "two" {
		t.Fatal("did not select the other agent")
	}
	if _, message := m.status(); message != "" {
		t.Fatalf("previous agent's notification leaked: %q", message)
	}
	m = update(t, m, sessionDetailsMsg{generation: m.sessions.generation, id: "one", permissions: []harness.Permission{{ID: "stale"}}})
	if _, message := m.status(); message != "" {
		t.Fatalf("stale notification leaked: %q", message)
	}
}

func TestAgentStatusAppearsInMatchingReview(t *testing.T) {
	f := &fakeHarness{list: []harness.Session{{ID: "one", Directory: "/repo", Ref: "refs/heads/feature"}}}
	m := sessionsModel(t, f)
	m.err, m.warning, m.notice = nil, "", ""
	m.tab, m.reviewRef, m.reviewSessionDir = tabAgent, "refs/heads/feature", "/repo"
	m.sessions.forms = []harness.Form{{ID: "form"}}
	if got := ansi.Strip(m.statusLine()); !strings.Contains(got, "agent waiting for an answer") {
		t.Fatalf("missing review notification: %q", got)
	}
	m.reviewRef = "refs/heads/other"
	if _, message := m.status(); message != "" {
		t.Fatalf("unrelated review shows notification: %q", message)
	}
	m.tab = tabPulls
	if _, message := m.status(); message != "" {
		t.Fatalf("pull request tab shows notification: %q", message)
	}
}

func TestAgentPromptModalSendsToSelectedSession(t *testing.T) {
	f := &fakeHarness{list: []harness.Session{{ID: "one", Title: "Build", Directory: "/repo", Ref: "refs/heads/feature"}, {ID: "two", Title: "Plan", Directory: "/repo-other", Ref: "refs/heads/other"}}}
	m := sessionsModel(t, f)
	m = pressRun(t, m, "j", "p")
	if !m.modal.open || m.modal.kind != modalSessionPrompt || !strings.Contains(screen(m), "prompt · Plan") {
		t.Fatal("p should open the prompt modal for the selected session")
	}
	m = typeText(t, m, "Please fix **this**")
	m = pressRun(t, m, "ctrl+s")
	if m.modal.open || !slices.Contains(f.prompts, "/repo-other|two|Please fix **this**") {
		t.Fatalf("prompt was not sent to selected session: prompts=%v modal=%v", f.prompts, m.modal.open)
	}
}

func TestAgentPromptModalRejectsEmptyAndCancels(t *testing.T) {
	f := &fakeHarness{list: []harness.Session{{ID: "one", Directory: "/repo", Ref: "refs/heads/feature"}}}
	m := pressRun(t, sessionsModel(t, f), "p", "ctrl+s")
	if !m.modal.open || len(f.prompts) != 0 || !strings.Contains(m.warning, "write something") {
		t.Fatal("empty prompt should remain open and not send")
	}
	m = typeText(t, m, "do not send")
	m = pressRun(t, m, "esc", "esc")
	if m.modal.open || len(f.prompts) != 0 {
		t.Fatal("canceling the prompt should not send")
	}
}

func TestAgentPromptFailurePreservesText(t *testing.T) {
	f := &fakeHarness{list: []harness.Session{{ID: "one", Directory: "/repo", Ref: "refs/heads/feature"}}}
	m := pressRun(t, sessionsModel(t, f), "p")
	m = typeText(t, m, "Keep this prompt")
	f.err = errors.New("agent unavailable")
	m = pressRun(t, m, "ctrl+s")
	if !m.modal.open || m.modal.area.Value() != "Keep this prompt" || !strings.Contains(m.modal.warning, "agent unavailable") {
		t.Fatalf("failed prompt lost text: modal=%v text=%q warning=%q", m.modal.open, m.modal.area.Value(), m.modal.warning)
	}
}

func TestAgentPromptWorksWithoutBranchMetadata(t *testing.T) {
	f := &fakeHarness{list: []harness.Session{{ID: "one", Directory: "/repo"}}}
	m := pressRun(t, sessionsModel(t, f), "p")
	m = typeText(t, m, "fix it")
	m = pressRun(t, m, "ctrl+s")
	if m.modal.open || !slices.Contains(f.prompts, "/repo|one|fix it") {
		t.Fatal("a direct session prompt should not require review branch metadata")
	}
	m, _ = loaded(t)
	m.tab = tabSessions
	m = pressRun(t, m, "p")
	if m.modal.open || !strings.Contains(m.warning, "select an agent session") {
		t.Fatal("p without selection should show an actionable warning")
	}
}

func TestAgentPromptBindingCanBeChanged(t *testing.T) {
	f := &fakeHarness{list: []harness.Session{{ID: "one", Directory: "/repo"}}}
	m := sessionsModel(t, f)
	m.keys.SessionPrompt.SetKeys("ctrl+p")
	m = pressRun(t, m, "p")
	if m.modal.open {
		t.Fatal("default prompt key should stop working after rebinding")
	}
	m = pressRun(t, m, "ctrl+p")
	if !m.modal.open || m.modal.kind != modalSessionPrompt {
		t.Fatal("rebound prompt key should open the modal")
	}
}

func TestAgentTableRefreshKeepsRowsVisible(t *testing.T) {
	f := &fakeHarness{list: []harness.Session{{ID: "one", Title: "Build", Directory: "/repo", Ref: "refs/heads/feature"}}}
	m := sessionsModel(t, f)
	m.sessions.loading = true
	out := screen(m)
	if !strings.Contains(out, "Build") || strings.Contains(out, " loading…") || strings.Contains(out, "OpenCode terminal") {
		t.Fatal("background refresh should keep table rows without a terminal preview")
	}
}

func TestSessionBranchUsesOnlyRecordedBranch(t *testing.T) {
	f := &fakeHarness{list: []harness.Session{
		{ID: "legacy", Directory: "/repo"},
		{ID: "old", Directory: "/repo", Ref: "refs/heads/old"},
		{ID: "feature", Directory: "/repo", Ref: "refs/heads/feature"},
		{ID: "missing", Directory: "/removed"},
	}}
	m := sessionsModel(t, f)
	for i, want := range []string{"branch unknown", "old", "feature", "branch unknown"} {
		if got := m.sessionBranch(m.sessions.list[i]); got != want {
			t.Errorf("branch for %s = %q, want %q", m.sessions.list[i].ID, got, want)
		}
	}
	if out := screen(m); strings.Contains(out, "(unbound)") || strings.Contains(out, "worktree: ") || m.sessions.list[0].Ref != "" {
		t.Fatal("session without a recorded branch should not be assigned the worktree branch")
	}
}

func TestSessionDeleteRequiresConfirmation(t *testing.T) {
	f := &fakeHarness{list: []harness.Session{{ID: "one", Directory: "/repo", Ref: "refs/heads/feature"}, {ID: "two", Directory: "/repo", Ref: "refs/heads/feature"}}}
	m := sessionsModel(t, f)
	m = pressRun(t, m, "d")
	if !m.sessions.deleteConfirm || !strings.Contains(m.warning, "press dd again") || len(f.list) != 2 {
		t.Fatal("first dd key should only ask for confirmation")
	}
	m = pressRun(t, m, "d")
	if len(f.list) != 1 || slices.ContainsFunc(f.list, func(s harness.Session) bool { return s.ID == "one" }) {
		t.Fatalf("session was not deleted: %+v", f.list)
	}
	m = pressRun(t, m, "d")
	m = pressRun(t, m, "d")
	if len(f.list) != 0 {
		t.Fatalf("all selected sessions should be deletable: %+v", f.list)
	}
}

func TestSessionUsageAndFileTotals(t *testing.T) {
	f := &fakeHarness{list: []harness.Session{{ID: "one", Directory: "/repo", Ref: "refs/heads/feature", Model: "anthropic/claude-sonnet", UsageKnown: true, Usage: harness.Usage{Input: 1200, Output: 300, Cost: 0.0242}}}, messages: map[string][]harness.Message{"one": {{Role: "assistant", Text: "working"}}}}
	m := sessionsModel(t, f)
	if got := screen(m); !strings.Contains(got, "anthropic/claude-sonnet") || !strings.Contains(got, "2k") || !strings.Contains(got, "$0.02") {
		t.Fatalf("usage table = %q", got)
	}
	if got := m.sessionsStatus(); strings.Contains(got, "anthropic/") || strings.Contains(got, "$0.02") {
		t.Fatalf("usage should not appear in status: %q", got)
	}
	m.sessions.changes = []harness.Change{{File: "a.go", Additions: 3, Deletions: 2, Patch: "-old\n+new"}}
	transcript := strings.Join(m.sessionTranscript(m.width-m.sessionWidth()-2), "\n")
	if !strings.Contains(transcript, "a.go") || strings.Contains(transcript, "-old") || strings.Contains(transcript, "+new") {
		t.Fatalf("conversation should show totals only: %q", transcript)
	}
}

func TestSessionTableNavigation(t *testing.T) {
	f := &fakeHarness{list: []harness.Session{{ID: "one", Directory: "/repo", Ref: "refs/heads/feature"}, {ID: "two", Directory: "/repo", Ref: "refs/heads/feature"}}}
	m := sessionsModel(t, f)
	m = pressRun(t, m, "j")
	if m.sessions.selected != "two" {
		t.Fatalf("table down should select two: %q", m.sessions.selected)
	}
	m = pressRun(t, m, "k")
	if m.sessions.selected != "one" {
		t.Fatalf("table up should select one: %q", m.sessions.selected)
	}
	m, _ = wheel(t, m, 3, paneTop+3, tea.MouseWheelDown)
	if m.sessions.selected != "two" {
		t.Fatalf("mouse wheel should select table row: %q", m.sessions.selected)
	}
}

func TestRemovedConversationHighlighting(t *testing.T) {
	f := &fakeHarness{list: []harness.Session{{ID: "one", Directory: "/repo", Ref: "refs/heads/feature"}}}
	m := sessionsModel(t, f)
	if strings.Contains(screen(m), "conversation") {
		t.Fatal("Agents table should not render a conversation pane")
	}
}
