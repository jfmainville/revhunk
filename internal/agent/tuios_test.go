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

func fakeTuios(t *testing.T, body string) string {
	t.Helper()
	return fakeBinary(t, "tuios", body)
}

func tuiosListing(agents string) string {
	return "if [ \"$1\" = list-agents ]; then printf '%s' '{\"agents\":[" + agents + "]}'; exit 0; fi"
}

func tuiosPrompt(t *testing.T, pane review.AgentPane) (string, error) {
	t.Helper()
	return Tuios{Dir: "/repo"}.Prompt(context.Background(), pane, "fix it")
}

func TestTuiosPanesListsKnownAgentsInRepoExceptSelf(t *testing.T) {
	fakeTuios(t, tuiosListing(`{"harness_id":"nano","cwd":"/repo","window_id":"w1"},
{"harness_id":"claude-code","cwd":"/repo-other","window_id":"w2"},
{"harness_id":"claude-code","cwd":"/repo","window_id":"self"},
{"harness_id":"opencode","cwd":"/repo/sub","window_id":"w4"},
{"harness_id":"claude-code","cwd":"/repo","window_id":"w5"}`))
	t.Setenv("TUIOS_PANE_ID", "self")

	panes, err := Tuios{Dir: "/repo"}.Panes(context.Background())

	want := []review.AgentPane{{ID: "w4", Name: "opencode", Directory: "/repo/sub", Worktree: "/repo"}, {ID: "w5", Name: "Claude Code", Directory: "/repo", Worktree: "/repo"}}
	if err != nil || !reflect.DeepEqual(panes, want) {
		t.Fatalf("Panes = %+v, %v, want %+v", panes, err, want)
	}
}

func TestTuiosPanesDeduplicatesSameWindowAndSession(t *testing.T) {
	fakeTuios(t, tuiosListing(`{"harness_id":"opencode","cwd":"/repo","window_id":"w4","session":"one","state":"working"},
{"harness_id":"opencode","cwd":"/repo","window_id":"w4","session":"one","state":"idle"}`))

	panes, err := (Tuios{Dir: "/repo"}).Panes(context.Background())
	if err != nil || len(panes) != 1 || panes[0].State != "idle" {
		t.Fatalf("Panes = %+v, %v", panes, err)
	}
}

func TestTuiosPanesReportsListErrors(t *testing.T) {
	fakeTuios(t, "printf 'not json'")
	if _, err := (Tuios{Dir: "/repo"}).Panes(context.Background()); err == nil || !strings.Contains(err.Error(), "read tuios agents") {
		t.Fatalf("bad list error = %v", err)
	}
	t.Setenv("PATH", t.TempDir())
	if _, err := (Tuios{Dir: "/repo"}).Panes(context.Background()); err == nil || !strings.Contains(err.Error(), "tuios list-agents") {
		t.Fatalf("missing tuios error = %v", err)
	}
}

func TestTuiosPromptQueuesToThePane(t *testing.T) {
	log := fakeTuios(t, "")

	name, err := tuiosPrompt(t, review.AgentPane{ID: "w4", Name: "opencode"})

	if err != nil || name != "opencode" {
		t.Fatalf("Prompt = %q, %v", name, err)
	}
	if got := calls(t, log); strings.Join(got, "\n") != "queue -w w4 fix it" {
		t.Fatalf("calls = %q", got)
	}
}

func TestTuiosPromptQueuesToDoneAgent(t *testing.T) {
	log := fakeTuios(t, tuiosListing(`{"harness_id":"opencode","cwd":"/repo","window_id":"w4","session":"other","state":"done"}`))
	panes, err := (Tuios{Dir: "/repo"}).Panes(context.Background())
	if err != nil || len(panes) != 1 || panes[0].State != "done" {
		t.Fatalf("Panes = %+v, %v", panes, err)
	}
	if _, err := tuiosPrompt(t, panes[0]); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(calls(t, log), "\n"); !strings.Contains(got, "queue -w w4 -s other fix it") {
		t.Fatalf("calls = %q", got)
	}
}

func TestTuiosPromptReportsQueueErrors(t *testing.T) {
	fakeTuios(t, "echo pane_gone; exit 1")
	if name, err := tuiosPrompt(t, review.AgentPane{ID: "w1", Name: "Claude Code"}); name != "Claude Code" || err == nil || !strings.Contains(err.Error(), "tuios queue") || !strings.Contains(err.Error(), "pane_gone") {
		t.Fatalf("Prompt = %q, %v", name, err)
	}
}

func TestTuiosPromptStartsClaudeWithoutPane(t *testing.T) {
	log := fakeTuios(t, `if [ "$1" = split-window ]; then printf '{"window_id":"w6"}'; fi`)
	t.Setenv("TUIOS_PANE_ID", "self")

	name, err := tuiosPrompt(t, review.AgentPane{})

	if err != nil || name != "Claude Code" {
		t.Fatalf("Prompt = %q, %v", name, err)
	}
	if got := strings.Join(calls(t, log), "\n"); got != "split-window down -w self --cwd /repo --no-focus --json -- claude\nwait-for agent-state -w w6 --until idle,done\nqueue -w w6 fix it" {
		t.Fatalf("calls = %q", got)
	}
}

func TestTuiosPromptReportsStartErrors(t *testing.T) {
	fakeTuios(t, "echo not_ready; exit 1")
	t.Setenv("TUIOS_PANE_ID", "self")
	if name, err := tuiosPrompt(t, review.AgentPane{}); name != "Claude Code" || err == nil || !strings.Contains(err.Error(), "not_ready") {
		t.Fatalf("Prompt = %q, %v", name, err)
	}
}

func TestTuiosStartPlacement(t *testing.T) {
	for _, tc := range []struct{ placement, want string }{
		{"", "down"}, {"below", "down"}, {"above", "up"}, {"left", "left"}, {"right", "right"},
	} {
		t.Run(tc.placement, func(t *testing.T) {
			log := fakeTuios(t, `if [ "$1" = split-window ]; then printf '{"window_id":"new"}'; fi`)
			t.Setenv("TUIOS_PANE_ID", "self")
			pane, err := (Tuios{Placement: tc.placement}).Start(context.Background(), review.AgentKind{ID: "codex", Name: "Codex"}, "/repo", "")
			if err != nil || pane.ID != "new" {
				t.Fatalf("Start = %+v, %v", pane, err)
			}
			want := "split-window " + tc.want + " -w self --cwd /repo --no-focus --json -- codex\nwait-for agent-state -w new --until idle,done"
			if got := strings.Join(calls(t, log), "\n"); got != want {
				t.Fatalf("calls = %q, want %q", got, want)
			}
		})
	}
}

func TestTuiosStartUsesExecutableFromCallerPath(t *testing.T) {
	log := fakeTuios(t, `if [ "$1" = split-window ]; then printf '{"window_id":"new"}'; fi`)
	command := filepath.Join(filepath.Dir(log), "codex")
	if err := os.WriteFile(command, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TUIOS_PANE_ID", "self")
	if _, err := (Tuios{}).Start(context.Background(), review.AgentKind{ID: "codex"}, "/repo", ""); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(calls(t, log), "\n"); !strings.Contains(got, "-- "+command+"\n") {
		t.Fatalf("calls = %q", got)
	}
}

func TestTuiosStartTab(t *testing.T) {
	log := fakeTuios(t, `if [ "$1" = list-workspaces ]; then printf '%s' '{"workspaces":[{"workspace":1,"window_count":1,"current":true},{"workspace":2,"window_count":0}]}'; fi
if [ "$1" = start-agent ]; then printf 'new'; fi`)
	pane, err := (Tuios{Placement: "tab"}).Start(context.Background(), review.AgentKind{ID: "codex"}, "/repo", "")
	if err != nil || pane.ID != "new" {
		t.Fatalf("Start = %+v, %v", pane, err)
	}
	if got := strings.Join(calls(t, log), "\n"); got != "list-workspaces --json\nstart-agent codex --cwd /repo --print-id --workspace 2\nwait-for agent-state -w new --until idle,done" {
		t.Fatalf("calls = %q", got)
	}
}

func TestTuiosStartTabWaitsBeforePrompt(t *testing.T) {
	log := fakeTuios(t, `if [ "$1" = list-workspaces ]; then printf '%s' '{"workspaces":[{"workspace":1,"window_count":1,"current":true},{"workspace":2,"window_count":0}]}'; fi
if [ "$1" = start-agent ]; then printf 'new'; fi`)
	pane, err := (Tuios{Placement: "tab"}).Start(context.Background(), review.AgentKind{ID: "codex", Name: "Codex"}, "/repo", "fix it")
	if err != nil || pane.ID != "new" {
		t.Fatalf("Start = %+v, %v", pane, err)
	}
	got := strings.Join(calls(t, log), "\n")
	want := "list-workspaces --json\nstart-agent codex --cwd /repo --print-id --workspace 2\nwait-for agent-state -w new --until idle,done\nqueue -w new fix it"
	if got != want {
		t.Fatalf("calls = %q, want %q", got, want)
	}
}

func TestTuiosStartTabDoesNotPromptBeforeReady(t *testing.T) {
	log := fakeTuios(t, `if [ "$1" = list-workspaces ]; then printf '%s' '{"workspaces":[{"workspace":1,"window_count":1,"current":true},{"workspace":2,"window_count":0}]}'; fi
if [ "$1" = start-agent ]; then printf 'new'; fi
if [ "$1" = wait-for ]; then echo denied; exit 1; fi`)
	_, err := (Tuios{Placement: "tab"}).Start(context.Background(), review.AgentKind{ID: "codex", Name: "Codex"}, "/repo", "fix it")
	if err == nil || !strings.Contains(err.Error(), "started but is not ready") {
		t.Fatalf("error = %v", err)
	}
	if got := strings.Join(calls(t, log), "\n"); strings.Contains(got, "queue") {
		t.Fatalf("prompt queued before readiness: %q", got)
	}
}

func TestTuiosStartPlacementErrors(t *testing.T) {
	for _, tc := range []struct{ name, placement, body, want string }{
		{"list error", "tab", `echo failed; exit 1`, "failed"},
		{"invalid list", "tab", `echo invalid`, "read tuios workspaces"},
		{"no empty workspace", "tab", `echo '{"workspaces":[{"workspace":1,"window_count":1}]}'`, "no empty tuios workspace"},
		{"split fails", "below", `echo denied; exit 1`, "denied"},
		{"invalid split", "below", `echo invalid`, "read tuios split result"},
		{"missing ID", "below", `echo '{}'`, "returned no pane ID"},
		{"not ready", "below", `if [ "$1" = split-window ]; then printf '{"window_id":"new"}'; else echo denied; exit 1; fi`, "started but is not ready"},
		{"queue fails", "below", `if [ "$1" = split-window ]; then printf '{"window_id":"new"}'; elif [ "$1" = queue ]; then echo denied; exit 1; fi`, "started but prompt failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			log := fakeTuios(t, tc.body)
			t.Setenv("TUIOS_PANE_ID", "self")
			_, err := (Tuios{Placement: tc.placement}).Start(context.Background(), review.AgentKind{ID: "codex"}, "/repo", "hello")
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want %q", err, tc.want)
			}
			if tc.name == "not ready" && strings.Contains(strings.Join(calls(t, log), "\n"), "queue ") {
				t.Fatal("prompt queued before agent was ready")
			}
		})
	}
	t.Setenv("TUIOS_PANE_ID", "")
	if _, err := (Tuios{}).Start(context.Background(), review.AgentKind{}, "/repo", ""); err == nil || !strings.Contains(err.Error(), "TUIOS_PANE_ID") {
		t.Fatalf("missing pane error = %v", err)
	}
}

func TestNewSelectsMultiplexerFromPaneEnvironment(t *testing.T) {
	cases := map[string]struct {
		tuios, herdr, tmux, rex, termProgram string
		want                                 review.Agent
	}{
		"tuios pane":     {tuios: "w1", want: Tuios{Dir: "/repo", Placement: "below"}},
		"herdr pane":     {herdr: "p1", want: Agent{Dir: "/repo", Placement: "below"}},
		"tmux pane":      {tmux: "%1", want: Tmux{Dir: "/repo", Placement: "below"}},
		"rex block":      {rex: "block:1", want: Rex{Dir: "/repo", Placement: "below"}},
		"rex term":       {termProgram: "rex", want: Rex{Dir: "/repo", Placement: "below"}},
		"both panes":     {tuios: "w1", herdr: "p1", tmux: "%1", want: Tuios{Dir: "/repo", Placement: "below"}},
		"herdr and tmux": {herdr: "p1", tmux: "%1", want: Agent{Dir: "/repo", Placement: "below"}},
		"no pane":        {want: noMultiplexer{}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Setenv("TUIOS_PANE_ID", tc.tuios)
			t.Setenv("HERDR_PANE_ID", tc.herdr)
			t.Setenv("TMUX_PANE", tc.tmux)
			t.Setenv("REX_BLOCK", tc.rex)
			t.Setenv("TERM_PROGRAM", tc.termProgram)
			if got := New("/repo"); got != tc.want {
				t.Fatalf("New = %#v, want %#v", got, tc.want)
			}
		})
	}
}

func TestNewWithPlacementPassesSetting(t *testing.T) {
	t.Setenv("TUIOS_PANE_ID", "self")
	if got := NewWithPlacement("/repo", "above"); got != (Tuios{Dir: "/repo", Placement: "above"}) {
		t.Fatalf("NewWithPlacement = %#v", got)
	}
}

func TestTuiosListsWorktreeMetadataAndTargetsSession(t *testing.T) {
	log := fakeTuios(t, tuiosListing(`{"harness_id":"codex","cwd":"/linked/sub","window_id":"w4","session":"other","name":"worker","state":"working","meta":{"model":"o5"}}`)+`
if [ "$1" = list-windows ]; then printf '{"windows":[{"window_id":"w4","workspace":1}]}'; fi`)
	git := `#!/bin/sh
printf 'worktree /repo\0branch refs/heads/main\0\0worktree /linked\0branch refs/heads/feature\0\0'
`
	if err := os.WriteFile(filepath.Join(filepath.Dir(log), "git"), []byte(git), 0o755); err != nil {
		t.Fatal(err)
	}
	panes, err := (Tuios{Dir: "/repo"}).Panes(context.Background())
	if err != nil || len(panes) != 1 || panes[0].Worktree != "/linked" || panes[0].Branch != "feature" || panes[0].State != "working" || panes[0].Model != "o5" || panes[0].Session != "other" {
		t.Fatalf("panes = %+v, %v", panes, err)
	}
	if _, err := (Tuios{Dir: "/repo"}).Prompt(context.Background(), panes[0], "hello"); err != nil {
		t.Fatal(err)
	}
	if err := (Tuios{}).Focus(context.Background(), panes[0]); err != nil {
		t.Fatal(err)
	}
	if err := (Tuios{}).Interrupt(context.Background(), panes[0]); err != nil {
		t.Fatal(err)
	}
	got := strings.Join(calls(t, log), "\n")
	if !strings.Contains(got, "queue -w w4 -s other hello") || !strings.Contains(got, "focus-window w4 -s other") || !strings.Contains(got, "switch-session other") || !strings.Contains(got, "send-keys -w w4 -s other ctrl+c") {
		t.Fatalf("calls = %s", got)
	}
}

func TestTuiosFocusHandlesZoomAndSession(t *testing.T) {
	for _, tc := range []struct {
		name, windows, fail, want string
		wantErr                   bool
	}{
		{"zoomed elsewhere", `[{"window_id":"old","workspace":1,"zoomed":true},{"window_id":"target","workspace":1}]`, "", "list-windows --json -s other\nzoom-window -w old --off -s other\nfocus-window target -s other\nswitch-session other", false},
		{"target zoomed", `[{"window_id":"target","workspace":1,"zoomed":true}]`, "", "list-windows --json -s other\nfocus-window target -s other\nswitch-session other", false},
		{"other workspace zoomed", `[{"window_id":"old","workspace":2,"zoomed":true},{"window_id":"target","workspace":1}]`, "", "list-windows --json -s other\nfocus-window target -s other\nswitch-session other", false},
		{"missing target", `[]`, "", "list-windows --json -s other", true},
		{"unzoom fails", `[{"window_id":"old","workspace":1,"zoomed":true},{"window_id":"target","workspace":1}]`, `if [ "$1" = zoom-window ]; then exit 1; fi`, "list-windows --json -s other\nzoom-window -w old --off -s other", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("TUIOS_SESSION", "current")
			body := `if [ "$1" = list-windows ]; then printf '%s' '{"windows":` + tc.windows + `}'; fi` + "\n" + tc.fail
			log := fakeTuios(t, body)
			err := (Tuios{}).Focus(context.Background(), review.AgentPane{ID: "target", Session: "other"})
			if (err != nil) != tc.wantErr {
				t.Fatalf("error = %v", err)
			}
			if got := strings.Join(calls(t, log), "\n"); got != tc.want {
				t.Fatalf("calls = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestHarnessNamesCoverCommonAgents(t *testing.T) {
	for id, want := range map[string]string{"codex": "Codex", "pi": "pi", "gemini": "Gemini", "cursor": "Cursor"} {
		if names[id] != want {
			t.Errorf("herdr names[%q] = %q, want %q", id, names[id], want)
		}
	}
	for id, want := range map[string]string{"codex": "Codex", "pi": "pi", "gemini-cli": "Gemini", "cursor-agent": "Cursor"} {
		if tuiosNames[id] != want {
			t.Errorf("tuios names[%q] = %q, want %q", id, tuiosNames[id], want)
		}
	}
}

func TestNoMultiplexerReturnsErrors(t *testing.T) {
	t.Setenv("TUIOS_PANE_ID", "")
	t.Setenv("HERDR_PANE_ID", "")
	t.Setenv("TMUX_PANE", "")
	t.Setenv("REX_BLOCK", "")
	t.Setenv("TERM_PROGRAM", "")
	if _, err := New("/repo").Prompt(context.Background(), review.AgentPane{}, "fix it"); err == nil || !strings.Contains(err.Error(), "no multiplexer found") {
		t.Fatalf("Prompt error = %v", err)
	}
	if _, err := New("/repo").Panes(context.Background()); err == nil || !strings.Contains(err.Error(), "no multiplexer found") {
		t.Fatalf("Panes error = %v", err)
	}
}
