package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strings"

	"github.com/jfmainville/revhunk/internal/review"
)

type Tuios struct {
	Dir string
}

var tuiosNames = map[string]string{
	"aider": "Aider", "amp": "Amp", "antigravity": "Antigravity", "claude-code": "Claude Code", "cline": "Cline",
	"codex": "Codex", "copilot": "Copilot", "crush": "Crush", "cursor-agent": "Cursor", "devin": "Devin",
	"droid": "Droid", "gemini-cli": "Gemini", "goose": "Goose", "grok": "Grok", "hermes": "Hermes",
	"kilo": "Kilo", "kimi": "Kimi", "kiro": "Kiro", "letta": "Letta", "maki": "Maki", "omp": "omp",
	"opencode": "opencode", "pi": "pi", "qoder": "Qoder", "qwen": "Qwen",
}

func (t Tuios) Prompt(ctx context.Context, pane review.AgentPane, text string) (string, error) {
	if pane.ID == "" {
		started, err := t.Start(ctx, review.AgentKind{ID: "claude", Name: "Claude Code"}, t.Dir, text)
		return started.Name, err
	}
	args := []string{"queue", "-w", pane.ID}
	if pane.Session != "" {
		args = append(args, "-s", pane.Session)
	}
	args = append(args, text)
	_, err := tuiosRun(ctx, args...)
	return pane.Name, err
}

func (Tuios) Available(context.Context) ([]review.AgentKind, error) {
	return installed(tuiosNames), nil
}

func (Tuios) Start(ctx context.Context, kind review.AgentKind, dir, text string) (review.AgentPane, error) {
	command := kind.ID
	switch command {
	case "claude-code":
		command = "claude"
	case "gemini-cli":
		command = "gemini"
	}
	args := []string{"start-agent", command, "--cwd", dir, "--print-id"}
	if text != "" {
		args = append(args, "--prompt", text)
	}
	out, err := tuiosRun(ctx, args...)
	if err != nil {
		return review.AgentPane{Name: kind.Name}, err
	}
	id := strings.TrimSpace(string(out))
	if id == "" {
		return review.AgentPane{}, fmt.Errorf("tuios start-agent returned no pane ID")
	}
	return review.AgentPane{ID: id, Name: kind.Name, Directory: dir}, nil
}

func (Tuios) Interrupt(ctx context.Context, pane review.AgentPane) error {
	args := []string{"send-keys", "-w", pane.ID}
	if pane.Session != "" {
		args = append(args, "-s", pane.Session)
	}
	args = append(args, "ctrl+c")
	_, err := tuiosRun(ctx, args...)
	return err
}

func (Tuios) Focus(ctx context.Context, pane review.AgentPane) error {
	args := []string{"list-windows", "--json"}
	if pane.Session != "" {
		args = append(args, "-s", pane.Session)
	}
	out, err := tuiosRun(ctx, args...)
	if err != nil {
		return err
	}
	var list struct {
		Windows []struct {
			ID        string `json:"window_id"`
			Workspace int    `json:"workspace"`
			Zoomed    bool   `json:"zoomed"`
		} `json:"windows"`
	}
	if err := json.Unmarshal(out, &list); err != nil {
		return fmt.Errorf("read tuios windows: %w", err)
	}
	target := -1
	for _, window := range list.Windows {
		if window.ID == pane.ID {
			target = window.Workspace
			break
		}
	}
	if target < 0 {
		return fmt.Errorf("tuios pane %s is no longer available", pane.ID)
	}
	for _, window := range list.Windows {
		if window.Workspace == target && window.Zoomed && window.ID != pane.ID {
			args = []string{"zoom-window", "-w", window.ID, "--off"}
			if pane.Session != "" {
				args = append(args, "-s", pane.Session)
			}
			if _, err := tuiosRun(ctx, args...); err != nil {
				return err
			}
			break
		}
	}
	args = []string{"focus-window", pane.ID}
	if pane.Session != "" {
		args = append(args, "-s", pane.Session)
	}
	if _, err := tuiosRun(ctx, args...); err != nil {
		return err
	}
	if pane.Session != "" && pane.Session != os.Getenv("TUIOS_SESSION") {
		_, err := tuiosRun(ctx, "switch-session", pane.Session)
		return err
	}
	return nil
}

func (t Tuios) Panes(ctx context.Context) ([]review.AgentPane, error) {
	out, err := tuiosRun(ctx, "list-agents", "--all-sessions", "--json")
	if err != nil {
		return nil, err
	}
	var list struct {
		Agents []struct {
			HarnessID string         `json:"harness_id"`
			Cwd       string         `json:"cwd"`
			WindowID  string         `json:"window_id"`
			Session   string         `json:"session"`
			Name      string         `json:"name"`
			State     string         `json:"state"`
			Meta      map[string]any `json:"meta"`
		} `json:"agents"`
	}
	if err := json.Unmarshal(out, &list); err != nil {
		return nil, fmt.Errorf("read tuios agents: %w", err)
	}
	var panes []review.AgentPane
	dirs := worktreeDirs(ctx, t.Dir)
	for _, ag := range list.Agents {
		tree, inTree := inWorktrees(ag.Cwd, dirs)
		if name, ok := tuiosNames[ag.HarnessID]; ok && inTree && ag.WindowID != os.Getenv("TUIOS_PANE_ID") {
			model, _ := ag.Meta["model"].(string)
			panes = append(panes, review.AgentPane{ID: ag.WindowID, Name: name, Directory: ag.Cwd, Worktree: tree.dir, Session: ag.Session, Branch: tree.branch, Title: ag.Name, State: ag.State, Model: model})
		}
	}
	return panes, nil
}

func tuiosRun(ctx context.Context, args ...string) ([]byte, error) {
	out, err := exec.CommandContext(ctx, "tuios", args...).CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("tuios %s: %w %s", args[0], err, strings.TrimSpace(string(out)))
	}
	return out, nil
}
