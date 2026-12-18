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
	Dir       string
	Placement string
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

func (t Tuios) Start(ctx context.Context, kind review.AgentKind, dir, text string) (review.AgentPane, error) {
	args := []string{"start-agent", commandName(kind.ID), "--cwd", dir, "--print-id"}
	if t.Placement == "tab" {
		out, err := tuiosRun(ctx, "list-workspaces", "--json")
		if err != nil {
			return review.AgentPane{Name: kind.Name}, err
		}
		var list struct {
			Workspaces []struct {
				Workspace int  `json:"workspace"`
				Windows   int  `json:"window_count"`
				Current   bool `json:"current"`
			} `json:"workspaces"`
		}
		if err := json.Unmarshal(out, &list); err != nil {
			return review.AgentPane{Name: kind.Name}, fmt.Errorf("read tuios workspaces: %w", err)
		}
		workspace := 0
		for _, w := range list.Workspaces {
			if w.Workspace > 0 && w.Windows == 0 && !w.Current {
				workspace = w.Workspace
				break
			}
		}
		if workspace == 0 {
			return review.AgentPane{Name: kind.Name}, fmt.Errorf("no empty tuios workspace available for a new tab")
		}
		args = append(args, "--workspace", fmt.Sprint(workspace))
	} else {
		if os.Getenv("TUIOS_PANE_ID") == "" {
			return review.AgentPane{Name: kind.Name}, fmt.Errorf("cannot place agent: TUIOS_PANE_ID is not set")
		}
		side := t.Placement
		switch side {
		case "", "below":
			side = "down"
		case "above":
			side = "up"
		}
		command := commandName(kind.ID)
		if path, err := exec.LookPath(command); err == nil {
			command = path
		}
		args = []string{"split-window", side, "-w", os.Getenv("TUIOS_PANE_ID"), "--cwd", dir, "--no-focus", "--json", "--", command}
	}
	out, err := tuiosRun(ctx, args...)
	if err != nil {
		return review.AgentPane{Name: kind.Name}, err
	}
	id := strings.TrimSpace(string(out))
	if t.Placement != "tab" {
		var result struct {
			ID string `json:"window_id"`
		}
		if err := json.Unmarshal(out, &result); err != nil {
			return review.AgentPane{Name: kind.Name}, fmt.Errorf("read tuios split result: %w", err)
		}
		id = result.ID
	}
	if id == "" {
		return review.AgentPane{Name: kind.Name}, fmt.Errorf("tuios returned no pane ID")
	}
	pane := review.AgentPane{ID: id, Name: kind.Name, Directory: dir}
	if t.Placement != "tab" {
		if _, err := tuiosRun(ctx, "wait-for", "agent-state", "-w", id, "--until", "idle,done"); err != nil {
			return pane, fmt.Errorf("agent %s started but is not ready: %w", id, err)
		}
	}
	if text != "" {
		if _, err := t.Prompt(ctx, pane, text); err != nil {
			return pane, fmt.Errorf("agent %s started but prompt failed: %w", id, err)
		}
	}
	return pane, nil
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
	return review.DeduplicateAgentPanes(panes), nil
}

func tuiosRun(ctx context.Context, args ...string) ([]byte, error) {
	out, err := exec.CommandContext(ctx, "tuios", args...).CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("tuios %s: %w %s", args[0], err, strings.TrimSpace(string(out)))
	}
	return out, nil
}
