package agent

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/jfmainville/revhunk/internal/review"
)

func fakeTmux(t *testing.T, body string) string {
	t.Helper()
	return fakeBinary(t, "tmux", body)
}

func tmuxPrompt(t *testing.T, pane review.AgentPane) (string, error) {
	t.Helper()
	return Tmux{Dir: "/repo"}.Prompt(context.Background(), pane, "review this - carefully")
}

func TestTmuxPanesListsRecognizedAgentsInRepoExceptSelf(t *testing.T) {
	fakeTmux(t, `if [ "$1" = list-panes ]; then printf '%b' '%0\t/repo\trevhunk\tRevhunk\n%1\t/repo\tcodex\tCodex\n%2\t/repo-other\tclaude\tClaude Code\n%3\t/repo/sub\topencode\topencode\n%4\t/repo\tbash\tClaude Code\n%5\t/repo\tzsh\tTerminal\n'; fi`)
	t.Setenv("TMUX_PANE", "%0")

	panes, err := (Tmux{Dir: "/repo"}).Panes(context.Background())

	want := []review.AgentPane{{ID: "%1", Name: "Codex", Directory: "/repo", Worktree: "/repo", Title: "Codex"}, {ID: "%3", Name: "opencode", Directory: "/repo/sub", Worktree: "/repo", Title: "opencode"}, {ID: "%4", Name: "Claude Code", Directory: "/repo", Worktree: "/repo", Title: "Claude Code"}}
	if err != nil || !reflect.DeepEqual(panes, want) {
		t.Fatalf("Panes = %+v, %v, want %+v", panes, err, want)
	}
}

func TestTmuxPanesDeduplicatesSamePane(t *testing.T) {
	fakeTmux(t, `if [ "$1" = list-panes ]; then printf '%b' '%1\t/repo\topencode\topencode\n%1\t/repo\tcodex\tCodex'; fi`)

	panes, err := (Tmux{Dir: "/repo"}).Panes(context.Background())
	if err != nil || len(panes) != 1 || panes[0].Name != "Codex" {
		t.Fatalf("Panes = %+v, %v", panes, err)
	}
}

func TestTmuxPromptPastesLiteralTextThenEnter(t *testing.T) {
	log := fakeTmux(t, "")
	t.Setenv("TMUX_PANE", "%0")

	name, err := Tmux{Dir: "/repo"}.Prompt(context.Background(), review.AgentPane{ID: "%1", Name: "Codex"}, "review this\n- carefully")

	if err != nil || name != "Codex" {
		t.Fatalf("Prompt = %q, %v", name, err)
	}
	want := []string{"set-buffer review this", "- carefully", "paste-buffer -d -t %1", "send-keys -t %1 Enter"}
	if got := calls(t, log); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("calls = %q, want %q", got, want)
	}
}

func TestTmuxPromptReportsUnavailablePane(t *testing.T) {
	fakeTmux(t, `echo "can't find pane"; exit 1`)
	t.Setenv("TMUX_PANE", "%0")
	if name, err := tmuxPrompt(t, review.AgentPane{ID: "%9", Name: "Codex"}); name != "Codex" || err == nil || !strings.Contains(err.Error(), "tmux set-buffer") || !strings.Contains(err.Error(), "can't find pane") {
		t.Fatalf("Prompt = %q, %v", name, err)
	}
}

func TestTmuxPromptRejectsEmptyAndCurrentPane(t *testing.T) {
	fakeTmux(t, "")
	t.Setenv("TMUX_PANE", "%0")
	if _, err := tmuxPrompt(t, review.AgentPane{}); err == nil || !strings.Contains(err.Error(), "no agent session open in /repo") {
		t.Fatalf("empty pane error = %v", err)
	}
	if _, err := tmuxPrompt(t, review.AgentPane{ID: "%0", Name: "Revhunk"}); err == nil || !strings.Contains(err.Error(), "own tmux pane") {
		t.Fatalf("current pane error = %v", err)
	}
}

func TestTmuxStartAndFocusUseReturnedPane(t *testing.T) {
	log := fakeTmux(t, `if [ "$1" = split-window ]; then printf '%%7'; fi
if [ "$1" = display-message ]; then printf '0 0'; fi`)
	pane, err := (Tmux{}).Start(context.Background(), review.AgentKind{ID: "codex", Name: "Codex"}, "/repo", "")
	if err != nil || pane.ID != "%7" {
		t.Fatalf("start = %+v, %v", pane, err)
	}
	if err := (Tmux{}).Focus(context.Background(), pane); err != nil {
		t.Fatal(err)
	}
	if err := (Tmux{}).Interrupt(context.Background(), pane); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(calls(t, log), "\n"); !strings.Contains(got, "select-pane -t %7") || !strings.Contains(got, "send-keys -t %7 C-c") {
		t.Fatalf("calls = %s", got)
	}
	if _, err := (Tmux{}).Start(context.Background(), review.AgentKind{ID: "codex"}, "/repo", "first prompt"); err == nil {
		t.Fatal("tmux must reject an unsafe first prompt")
	}
}

func TestTmuxStartPlacement(t *testing.T) {
	for _, tc := range []struct{ placement, command string }{
		{"", "split-window -d -v"}, {"below", "split-window -d -v"},
		{"above", "split-window -d -v -b"}, {"left", "split-window -d -h -b"},
		{"right", "split-window -d -h"}, {"tab", "new-window -d"},
	} {
		t.Run(tc.placement, func(t *testing.T) {
			log := fakeTmux(t, `printf '%%7'`)
			t.Setenv("TMUX_PANE", "%0")
			pane, err := (Tmux{Placement: tc.placement}).Start(context.Background(), review.AgentKind{ID: "codex"}, "/repo", "")
			if err != nil || pane.ID != "%7" {
				t.Fatalf("Start = %+v, %v", pane, err)
			}
			want := tc.command + " -t %0 -P -F #{pane_id} -c /repo codex"
			if got := strings.Join(calls(t, log), "\n"); got != want {
				t.Fatalf("calls = %q, want %q", got, want)
			}
		})
	}
}

func TestTmuxFocusHandlesZoom(t *testing.T) {
	for _, tc := range []struct {
		state   string
		want    string
		wantErr bool
	}{
		{"1 0", "display-message -p -t %2 #{window_zoomed_flag} #{pane_active}\nresize-pane -Z -t %2\nselect-window -t %2\nselect-pane -t %2", false},
		{"1 1", "display-message -p -t %2 #{window_zoomed_flag} #{pane_active}\nselect-window -t %2\nselect-pane -t %2", false},
		{"0 0", "display-message -p -t %2 #{window_zoomed_flag} #{pane_active}\nselect-window -t %2\nselect-pane -t %2", false},
		{"invalid", "display-message -p -t %2 #{window_zoomed_flag} #{pane_active}", true},
	} {
		t.Run(tc.state, func(t *testing.T) {
			log := fakeTmux(t, `if [ "$1" = display-message ]; then printf '%s' '`+tc.state+`'; fi`)
			err := (Tmux{}).Focus(context.Background(), review.AgentPane{ID: "%2"})
			if (err != nil) != tc.wantErr {
				t.Fatalf("error = %v", err)
			}
			if got := strings.Join(calls(t, log), "\n"); got != tc.want {
				t.Fatalf("calls = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestTmuxStartNormalizesAgentAliases(t *testing.T) {
	for _, tc := range []struct{ id, command string }{
		{"claude-code", "claude"},
		{"claude code", "claude"},
		{"gemini-cli", "gemini"},
	} {
		t.Run(tc.id, func(t *testing.T) {
			log := fakeTmux(t, `if [ "$1" = split-window ]; then printf '%%7'; fi`)
			_, err := (Tmux{}).Start(context.Background(), review.AgentKind{ID: tc.id, Name: tc.id}, "/repo", "")
			if err != nil {
				t.Fatal(err)
			}
			got := strings.Join(calls(t, log), "\n")
			if !strings.HasSuffix(got, " "+tc.command) {
				t.Fatalf("split command = %q", got)
			}
		})
	}
}

func TestTmuxReportsMissingInstallation(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	if _, err := (Tmux{Dir: "/repo"}).Panes(context.Background()); err == nil || !strings.Contains(err.Error(), "tmux is not installed or unavailable in PATH") {
		t.Fatalf("Panes error = %v", err)
	}
}
