package agent

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/jfmainville/revhunk/internal/review"
)

func fakeBinary(t *testing.T, name, body string) string {
	t.Helper()
	bin := t.TempDir()
	log := filepath.Join(bin, "log")
	script := "#!/bin/sh\necho \"$*\" >> " + log + "\n" + body + "\n"
	if err := os.WriteFile(filepath.Join(bin, name), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	t.Setenv("HERDR_PANE_ID", "")
	t.Setenv("REX_BLOCK", "")
	t.Setenv("TERM_PROGRAM", "")
	return log
}

func calls(t *testing.T, log string) []string {
	t.Helper()
	out, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSpace(string(out)), "\n")
}

func listing(agents string) string {
	return "if [ \"$2\" = list ]; then printf '%s' '{\"result\":{\"agents\":[" + agents + "]}}'; exit 0; fi"
}

func prompt(t *testing.T, pane review.AgentPane) (string, error) {
	t.Helper()
	return Agent{Dir: "/repo"}.Prompt(context.Background(), pane, "fix it")
}

func TestPanesListsKnownAgentsInRepoExceptSelf(t *testing.T) {
	fakeBinary(t, "herdr", listing(`{"agent":"nano","cwd":"/repo","pane_id":"p1"},
{"agent":"claude","cwd":"/repo-other","pane_id":"p2"},
{"agent":"claude","cwd":"/repo","pane_id":"self"},
{"agent":"opencode","cwd":"/repo/sub","pane_id":"p4","agent_status":"working"},
{"agent":"claude","cwd":"/repo","pane_id":"p5","agent_status":"blocked"}`))
	t.Setenv("HERDR_PANE_ID", "self")

	panes, err := Agent{Dir: "/repo"}.Panes(context.Background())

	want := []review.AgentPane{{ID: "p4", Name: "opencode", Directory: "/repo/sub", Worktree: "/repo", State: "working"}, {ID: "p5", Name: "Claude Code", Directory: "/repo", Worktree: "/repo", State: "blocked"}}
	if err != nil || !reflect.DeepEqual(panes, want) {
		t.Fatalf("Panes = %+v, %v, want %+v", panes, err, want)
	}
}

func TestPanesReportsListErrors(t *testing.T) {
	fakeBinary(t, "herdr", "printf 'not json'")
	if _, err := (Agent{Dir: "/repo"}).Panes(context.Background()); err == nil || !strings.Contains(err.Error(), "read herdr agents") {
		t.Fatalf("bad list error = %v", err)
	}
	t.Setenv("PATH", t.TempDir())
	if _, err := (Agent{Dir: "/repo"}).Panes(context.Background()); err == nil || !strings.Contains(err.Error(), "herdr agent list") {
		t.Fatalf("missing herdr error = %v", err)
	}
}

func TestPromptSendsToThePane(t *testing.T) {
	log := fakeBinary(t, "herdr", "")

	name, err := prompt(t, review.AgentPane{ID: "p4", Name: "opencode"})

	if err != nil || name != "opencode" {
		t.Fatalf("Prompt = %q, %v", name, err)
	}
	if got := calls(t, log); strings.Join(got, "\n") != "agent prompt p4 fix it" {
		t.Fatalf("calls = %q", got)
	}
}

func TestPromptReportsPromptErrors(t *testing.T) {
	fakeBinary(t, "herdr", "echo agent_blocked; exit 1")
	if name, err := prompt(t, review.AgentPane{ID: "p1", Name: "Claude Code"}); name != "Claude Code" || err == nil || !strings.Contains(err.Error(), "herdr agent prompt") || !strings.Contains(err.Error(), "agent_blocked") {
		t.Fatalf("Prompt = %q, %v", name, err)
	}
}

func TestPromptOutsideHerdrWithoutPaneFails(t *testing.T) {
	fakeBinary(t, "herdr", "")
	if _, err := prompt(t, review.AgentPane{}); err == nil || !strings.Contains(err.Error(), "no agent session open in /repo") {
		t.Fatalf("error = %v", err)
	}
}

func TestPromptStartsNewPaneInsideHerdr(t *testing.T) {
	log := fakeBinary(t, "herdr", "if [ \"$2\" = split ]; then printf '{\"result\":{\"pane\":{\"pane_id\":\"w1:p9\"}}}'; fi")
	t.Setenv("HERDR_PANE_ID", "w1:p1")

	name, err := prompt(t, review.AgentPane{})

	if err != nil || name != "Claude Code" {
		t.Fatalf("Prompt = %q, %v", name, err)
	}
	want := []string{"pane split --current --direction down --cwd /repo --no-focus", "agent start revhunk-w1-p9 --kind claude --pane w1:p9", "agent prompt w1:p9 fix it"}
	if got := calls(t, log); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("calls = %q", got)
	}
}

func TestHerdrStartPlacement(t *testing.T) {
	for _, tc := range []struct{ placement, create, extra string }{
		{"below", "pane split --current --direction down --cwd /repo --no-focus", ""},
		{"above", "pane split --current --direction down --cwd /repo --no-focus", "pane swap --source-pane w1:p9 --target-pane w1:p1\n"},
		{"left", "pane split --current --direction right --cwd /repo --no-focus", "pane swap --source-pane w1:p9 --target-pane w1:p1\n"},
		{"right", "pane split --current --direction right --cwd /repo --no-focus", ""},
		{"tab", "tab create --cwd /repo --no-focus --workspace w1", ""},
	} {
		t.Run(tc.placement, func(t *testing.T) {
			log := fakeBinary(t, "herdr", `if [ "$2" = split ]; then printf '{"result":{"pane":{"pane_id":"w1:p9"}}}'; fi
if [ "$2" = create ]; then printf '{"result":{"root_pane":{"pane_id":"w1:p9"}}}'; fi`)
			t.Setenv("HERDR_PANE_ID", "w1:p1")
			t.Setenv("HERDR_WORKSPACE_ID", "w1")
			pane, err := (Agent{Placement: tc.placement}).Start(context.Background(), review.AgentKind{ID: "codex"}, "/repo", "")
			if err != nil || pane.ID != "w1:p9" {
				t.Fatalf("Start = %+v, %v", pane, err)
			}
			want := tc.create + "\n" + tc.extra + "agent start revhunk-w1-p9 --kind codex --pane w1:p9"
			if got := strings.Join(calls(t, log), "\n"); got != want {
				t.Fatalf("calls = %q, want %q", got, want)
			}
		})
	}
}

func TestHerdrStartPlacementErrors(t *testing.T) {
	for _, tc := range []struct{ placement, body, want string }{
		{"tab", `printf '{}'`, "returned no pane"},
		{"tab", `printf invalid`, "read herdr new pane"},
		{"left", `if [ "$2" = split ]; then printf '{"result":{"pane":{"pane_id":"p9"}}}'; else echo denied; exit 1; fi`, "place new herdr pane p9"},
	} {
		t.Run(tc.want, func(t *testing.T) {
			fakeBinary(t, "herdr", tc.body)
			t.Setenv("HERDR_PANE_ID", "p1")
			if _, err := (Agent{Placement: tc.placement}).Start(context.Background(), review.AgentKind{ID: "codex"}, "/repo", ""); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestFocusTargetsAgentAndReportsErrors(t *testing.T) {
	log := fakeBinary(t, "herdr", `if [ "$2" = layout ]; then printf '{"result":{"layout":{"zoomed":false}}}'; fi`)
	if err := (Agent{}).Focus(context.Background(), review.AgentPane{ID: "p2"}); err != nil {
		t.Fatal(err)
	}
	if err := (Agent{}).Interrupt(context.Background(), review.AgentPane{ID: "p2"}); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(calls(t, log), "\n"); got != "pane layout --pane p2\nagent focus p2\nagent send-keys p2 ctrl+c" {
		t.Fatalf("calls = %s", got)
	}
	fakeBinary(t, "herdr", "echo missing; exit 1")
	if err := (Agent{}).Focus(context.Background(), review.AgentPane{ID: "p2"}); err == nil || !strings.Contains(err.Error(), "missing") {
		t.Fatalf("focus error = %v", err)
	}
}

func TestHerdrFocusHandlesZoom(t *testing.T) {
	for _, tc := range []struct {
		name, layout, failure, want string
		wantErr                     bool
	}{
		{"zoomed elsewhere", `{"result":{"layout":{"zoomed":true,"focused_pane_id":"p1"}}}`, "", "pane layout --pane p2\npane zoom --pane p2 --off\nagent focus p2", false},
		{"target zoomed", `{"result":{"layout":{"zoomed":true,"focused_pane_id":"p2"}}}`, "", "pane layout --pane p2\nagent focus p2", false},
		{"unzoomed", `{"result":{"layout":{"zoomed":false}}}`, "", "pane layout --pane p2\nagent focus p2", false},
		{"missing layout", `{}`, "", "pane layout --pane p2", true},
		{"malformed layout", `bad`, "", "pane layout --pane p2", true},
		{"unzoom fails", `{"result":{"layout":{"zoomed":true,"focused_pane_id":"p1"}}}`, `if [ "$2" = zoom ]; then exit 1; fi`, "pane layout --pane p2\npane zoom --pane p2 --off", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := `if [ "$2" = layout ]; then printf '%s' '` + tc.layout + `'; fi` + "\n" + tc.failure
			log := fakeBinary(t, "herdr", body)
			err := (Agent{}).Focus(context.Background(), review.AgentPane{ID: "p2"})
			if (err != nil) != tc.wantErr {
				t.Fatalf("error = %v", err)
			}
			if got := strings.Join(calls(t, log), "\n"); got != tc.want {
				t.Fatalf("calls = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestInstalledFiltersAndSortsExecutables(t *testing.T) {
	fakeBinary(t, "claude", "")
	got := installed(map[string]string{"claude-code": "Claude", "absent": "Absent"})
	if len(got) != 1 || got[0].ID != "claude-code" {
		t.Fatalf("installed = %+v", got)
	}
}

func TestInWorktreesUsesMostSpecificDirectory(t *testing.T) {
	tree, ok := inWorktrees("/repo/nested/src", []worktree{{dir: "/repo/nested", branch: "child"}, {dir: "/repo", branch: "main"}})
	if !ok || tree.branch != "child" {
		t.Fatalf("tree = %+v, %v", tree, ok)
	}
	if _, ok := inWorktrees("/repo-other", []worktree{{dir: "/repo"}}); ok {
		t.Fatal("matched unrelated directory")
	}
}

func TestStartErrors(t *testing.T) {
	split := "if [ \"$2\" = split ]; then printf '{\"result\":{\"pane\":{\"pane_id\":\"p\"}}}'; fi\n"
	cases := map[string]string{
		"down":             "if [ \"$2\" = split ]; then echo down; exit 1; fi",
		"returned no pane": "if [ \"$2\" = split ]; then printf '{}'; fi",
		"busy":             split + "if [ \"$2\" = start ]; then echo busy; exit 1; fi",
	}
	for want, body := range cases {
		fakeBinary(t, "herdr", body)
		t.Setenv("HERDR_PANE_ID", "w1:p1")
		if _, err := prompt(t, review.AgentPane{}); err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("%s error = %v", want, err)
		}
	}
}
