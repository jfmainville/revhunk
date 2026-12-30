package agent

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jfmainville/revhunk/internal/review"
)

func fakeRex(t *testing.T, body string) string {
	t.Helper()
	bin := t.TempDir()
	log := filepath.Join(bin, "log")
	script := "#!/bin/sh\necho \"$*\" >> " + log + "\n" + body + "\n"
	if err := os.WriteFile(filepath.Join(bin, "rex"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	return log
}

func TestRexPromptSendsTextAndEnter(t *testing.T) {
	log := fakeRex(t, "")
	name, err := (Rex{Dir: "/repo"}).Prompt(context.Background(), review.AgentPane{ID: "block:1", Name: "Codex"}, "review this")
	if err != nil || name != "Codex" {
		t.Fatalf("Prompt() = %q, %v", name, err)
	}
	got := strings.Join(calls(t, log), "\n")
	for _, want := range []string{"send -b block:1 review this", "send-key -b block:1 enter"} {
		if !strings.Contains(got, want) {
			t.Errorf("calls missing %q in %q", want, got)
		}
	}
}

func TestRexStartPlacement(t *testing.T) {
	cases := map[string]struct {
		placement string
		command   string
	}{
		"below": {placement: "below", command: "split --json --focus=false --shell=none --split below"},
		"above": {placement: "above", command: "split --json --focus=false --shell=none --split above"},
		"right": {placement: "right", command: "split --json --focus=false --shell=none --split right"},
		"left":  {placement: "left", command: "split --json --focus=false --shell=none --split left"},
		"tab":   {placement: "tab", command: "run --json --focus=false --shell=none"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			log := fakeRex(t, `printf '%s' '{"block_id":"block:1"}'`)
			pane, err := (Rex{Placement: tc.placement}).Start(context.Background(), review.AgentKind{ID: "codex", Name: "Codex"}, "/repo", "")
			if err != nil {
				t.Fatal(err)
			}
			if pane.ID != "block:1" {
				t.Fatalf("Start() pane = %#v", pane)
			}
			if got := calls(t, log)[0]; !strings.Contains(got, tc.command) {
				t.Errorf("Start() call = %q, want %q", got, tc.command)
			}
		})
	}
}

func TestRexInterruptAndFocus(t *testing.T) {
	log := fakeRex(t, "")
	r := Rex{}
	pane := review.AgentPane{ID: "block:1", Session: "session:1"}
	if err := r.Interrupt(context.Background(), pane); err != nil {
		t.Fatal(err)
	}
	if err := r.Focus(context.Background(), pane); err != nil {
		t.Fatal(err)
	}
	got := strings.Join(calls(t, log), "\n")
	for _, want := range []string{"send-key -b block:1 -s session:1 ctrl+c", "focus block:1 -s session:1"} {
		if !strings.Contains(got, want) {
			t.Errorf("calls missing %q in %q", want, got)
		}
	}
}

func TestRexStartReportsInvalidResult(t *testing.T) {
	fakeRex(t, `printf '{}'`)
	_, err := (Rex{}).Start(context.Background(), review.AgentKind{ID: "codex", Name: "Codex"}, "/repo", "")
	if err == nil || !strings.Contains(err.Error(), "no block ID") {
		t.Fatalf("Start() error = %v", err)
	}
}

func TestRexPanesListsAgentsAcrossSessions(t *testing.T) {
	log := fakeRex(t, `if [ "$1" = ls ]; then printf '%s' '{"sessions":[{"session_id":"session:1","label":"work"}]}'
elif [ "$1" = block ] && [ "$2" = ls ]; then printf '%s' '{"blocks":[{"block_id":"block:1","label":"worker","window_id":"window:1"}]}'
elif [ "$1" = api ]; then
  case "$*" in
    *program_status*) printf '%s' '{"records":[{"state":"working"}]}' ;;
    *process*) printf '%s' '{"foreground":{"name":"opencode.exe","cwd":"/repo/sub"}}' ;;
  esac
fi`)
	panes, err := (Rex{Dir: "/repo"}).Panes(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := []review.AgentPane{{ID: "block:1", Name: "opencode", Directory: "/repo/sub", Worktree: "/repo", Session: "session:1", Title: "worker", State: "working"}}
	if len(panes) != 1 || panes[0] != want[0] {
		t.Fatalf("Panes() = %#v, want %#v", panes, want)
	}
	got := strings.Join(calls(t, log), "\n")
	if !strings.Contains(got, `api call -s session:1 block.method {`) {
		t.Errorf("missing session-aware block method call in %q", got)
	}
}

func TestRexPanesReportsInvalidSessions(t *testing.T) {
	fakeRex(t, `printf 'not json'`)
	_, err := (Rex{Dir: "/repo"}).Panes(context.Background())
	if err == nil || !strings.Contains(err.Error(), "read rex sessions") {
		t.Fatalf("Panes() error = %v", err)
	}
}
