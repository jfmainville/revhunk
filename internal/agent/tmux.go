package agent

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"

	"github.com/jfmainville/revhunk/internal/review"
)

type Tmux struct {
	Dir string
}

var tmuxNames = map[string]string{
	"aider": "Aider", "amp": "Amp", "antigravity": "Antigravity", "claude": "Claude Code", "claude-code": "Claude Code",
	"claude code": "Claude Code", "cline": "Cline", "codex": "Codex", "copilot": "Copilot", "crush": "Crush",
	"cursor-agent": "Cursor", "devin": "Devin", "droid": "Droid", "gemini": "Gemini", "gemini-cli": "Gemini",
	"goose": "Goose", "grok": "Grok", "hermes": "Hermes", "kilo": "Kilo", "kimi": "Kimi", "kiro": "Kiro",
	"letta": "Letta", "maki": "Maki", "opencode": "opencode", "pi": "pi", "qoder": "Qoder", "qodercli": "Qoder",
	"qwen": "Qwen",
}

func (t Tmux) Prompt(ctx context.Context, pane review.AgentPane, text string) (string, error) {
	if pane.ID == "" {
		return "", fmt.Errorf("no agent session open in %s", t.Dir)
	}
	if pane.ID == os.Getenv("TMUX_PANE") {
		return "", errors.New("cannot send a prompt to Revhunk's own tmux pane")
	}
	if _, err := tmuxRun(ctx, "set-buffer", text); err != nil {
		return pane.Name, err
	}
	if _, err := tmuxRun(ctx, "paste-buffer", "-d", "-t", pane.ID); err != nil {
		return pane.Name, err
	}
	_, err := tmuxRun(ctx, "send-keys", "-t", pane.ID, "Enter")
	return pane.Name, err
}

func (t Tmux) Panes(ctx context.Context) ([]review.AgentPane, error) {
	const format = "#{pane_id}\\t#{pane_current_path}\\t#{pane_current_command}\\t#{pane_title}"
	out, err := tmuxRun(ctx, "list-panes", "-a", "-F", format)
	if err != nil {
		return nil, err
	}
	var panes []review.AgentPane
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		fields := strings.SplitN(line, "\t", 4)
		if len(fields) != 4 {
			continue
		}
		name := tmuxNames[strings.ToLower(fields[2])]
		if name == "" {
			name = tmuxNames[strings.ToLower(fields[3])]
		}
		if name != "" && inRepo(fields[1], t.Dir) && fields[0] != os.Getenv("TMUX_PANE") {
			panes = append(panes, review.AgentPane{ID: fields[0], Name: name})
		}
	}
	return panes, nil
}

func tmuxRun(ctx context.Context, args ...string) ([]byte, error) {
	out, err := exec.CommandContext(ctx, "tmux", args...).CombinedOutput()
	if err == nil {
		return out, nil
	}
	if errors.Is(err, exec.ErrNotFound) {
		return nil, fmt.Errorf("tmux %s: tmux is not installed or unavailable in PATH", args[0])
	}
	return nil, fmt.Errorf("tmux %s: %w %s", args[0], err, strings.TrimSpace(string(out)))
}
