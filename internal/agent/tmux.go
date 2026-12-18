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
	Dir       string
	Placement string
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

func (Tmux) Available(context.Context) ([]review.AgentKind, error) {
	return installed(tmuxNames), nil
}

func (t Tmux) Start(ctx context.Context, kind review.AgentKind, dir, text string) (review.AgentPane, error) {
	if text != "" {
		return review.AgentPane{}, errors.New("tmux cannot reliably send a first prompt before the agent is ready")
	}
	args := []string{"split-window", "-d", "-v"}
	switch t.Placement {
	case "above":
		args = []string{"split-window", "-d", "-v", "-b"}
	case "right":
		args = []string{"split-window", "-d", "-h"}
	case "left":
		args = []string{"split-window", "-d", "-h", "-b"}
	case "tab":
		args = []string{"new-window", "-d"}
	}
	if target := os.Getenv("TMUX_PANE"); target != "" {
		args = append(args, "-t", target)
	}
	args = append(args, "-P", "-F", "#{pane_id}", "-c", dir, commandName(kind.ID))
	out, err := tmuxRun(ctx, args...)
	if err != nil {
		return review.AgentPane{}, err
	}
	id := strings.TrimSpace(string(out))
	if id == "" {
		return review.AgentPane{}, errors.New("tmux created an agent pane but returned no pane ID")
	}
	return review.AgentPane{ID: id, Name: kind.Name, Directory: dir}, nil
}

func (Tmux) Interrupt(ctx context.Context, pane review.AgentPane) error {
	_, err := tmuxRun(ctx, "send-keys", "-t", pane.ID, "C-c")
	return err
}

func (Tmux) Focus(ctx context.Context, pane review.AgentPane) error {
	out, err := tmuxRun(ctx, "display-message", "-p", "-t", pane.ID, "#{window_zoomed_flag} #{pane_active}")
	if err != nil {
		return err
	}
	switch strings.TrimSpace(string(out)) {
	case "1 0":
		if _, err := tmuxRun(ctx, "resize-pane", "-Z", "-t", pane.ID); err != nil {
			return err
		}
	case "0 0", "0 1", "1 1":
	default:
		return errors.New("tmux returned an invalid zoom state")
	}
	if _, err := tmuxRun(ctx, "select-window", "-t", pane.ID); err != nil {
		return err
	}
	_, err = tmuxRun(ctx, "select-pane", "-t", pane.ID)
	return err
}

func (t Tmux) Panes(ctx context.Context) ([]review.AgentPane, error) {
	const format = "#{pane_id}\\t#{pane_current_path}\\t#{pane_current_command}\\t#{pane_title}"
	out, err := tmuxRun(ctx, "list-panes", "-a", "-F", format)
	if err != nil {
		return nil, err
	}
	var panes []review.AgentPane
	dirs := worktreeDirs(ctx, t.Dir)
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		fields := strings.SplitN(line, "\t", 4)
		if len(fields) != 4 {
			continue
		}
		name := tmuxNames[strings.ToLower(fields[2])]
		if name == "" {
			name = tmuxNames[strings.ToLower(fields[3])]
		}
		tree, inTree := inWorktrees(fields[1], dirs)
		if name != "" && inTree && fields[0] != os.Getenv("TMUX_PANE") {
			panes = append(panes, review.AgentPane{ID: fields[0], Name: name, Directory: fields[1], Worktree: tree.dir, Branch: tree.branch, Title: fields[3]})
		}
	}
	return review.DeduplicateAgentPanes(panes), nil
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
