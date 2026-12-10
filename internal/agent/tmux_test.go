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

	want := []review.AgentPane{{ID: "%1", Name: "Codex"}, {ID: "%3", Name: "opencode"}, {ID: "%4", Name: "Claude Code"}}
	if err != nil || !reflect.DeepEqual(panes, want) {
		t.Fatalf("Panes = %+v, %v, want %+v", panes, err, want)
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

func TestTmuxReportsMissingInstallation(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	if _, err := (Tmux{Dir: "/repo"}).Panes(context.Background()); err == nil || !strings.Contains(err.Error(), "tmux is not installed or unavailable in PATH") {
		t.Fatalf("Panes error = %v", err)
	}
}
