package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"

	"github.com/jfmainville/revhunk/internal/review"
)

type Rex struct {
	Dir       string
	Placement string
}

var rexNames = map[string]string{
	"aider": "Aider", "amp": "Amp", "antigravity": "Antigravity", "claude": "Claude Code", "claude-code": "Claude Code",
	"cline": "Cline", "codex": "Codex", "copilot": "Copilot", "crush": "Crush", "cursor-agent": "Cursor",
	"gemini": "Gemini", "gemini-cli": "Gemini", "goose": "Goose", "grok": "Grok", "hermes": "Hermes",
	"kilo": "Kilo", "kimi": "Kimi", "kiro": "Kiro", "letta": "Letta", "maki": "Maki", "omp": "omp",
	"opencode": "opencode", "pi": "pi", "qoder": "Qoder", "qwen": "Qwen",
}

func (Rex) Available(context.Context) ([]review.AgentKind, error) {
	return installed(rexNames), nil
}

func (r Rex) Prompt(ctx context.Context, pane review.AgentPane, text string) (string, error) {
	if pane.ID == "" {
		started, err := r.Start(ctx, review.AgentKind{ID: "claude", Name: "Claude Code"}, r.Dir, text)
		return started.Name, err
	}
	if _, err := rexRun(ctx, "send", "-b", pane.ID, text); err != nil {
		return pane.Name, err
	}
	if _, err := rexRun(ctx, "send-key", "-b", pane.ID, "enter"); err != nil {
		return pane.Name, err
	}
	return pane.Name, nil
}

func (r Rex) Start(ctx context.Context, kind review.AgentKind, dir, text string) (review.AgentPane, error) {
	command := commandName(kind.ID)
	if path, err := exec.LookPath(command); err == nil {
		command = path
	}
	args := []string{"run", "--json", "--focus=false", "--shell=none", "--cwd", dir, "--", command}
	if r.Placement != "tab" {
		direction := r.Placement
		if direction == "" {
			direction = "below"
		}
		switch direction {
		case "above":
			direction = "above"
		case "right", "left":
			direction = "right"
		default:
			direction = "below"
		}
		args = []string{"split", "--json", "--focus=false", "--shell=none", "--split", direction, "--cwd", dir, "--", command}
	}
	out, err := rexRun(ctx, args...)
	if err != nil {
		return review.AgentPane{Name: kind.Name}, err
	}
	var result struct {
		BlockID string `json:"block_id"`
	}
	if err := json.Unmarshal(out, &result); err != nil {
		return review.AgentPane{Name: kind.Name}, fmt.Errorf("read rex new block: %w", err)
	}
	if result.BlockID == "" {
		return review.AgentPane{Name: kind.Name}, errors.New("rex returned no block ID")
	}
	pane := review.AgentPane{ID: result.BlockID, Name: kind.Name, Directory: dir}
	if text != "" {
		if _, err := r.Prompt(ctx, pane, text); err != nil {
			return pane, fmt.Errorf("agent %s started but prompt failed: %w", result.BlockID, err)
		}
	}
	return pane, nil
}

func (Rex) Interrupt(ctx context.Context, pane review.AgentPane) error {
	_, err := rexRun(ctx, "send-key", "-b", pane.ID, "ctrl+c")
	return err
}

func (Rex) Focus(ctx context.Context, pane review.AgentPane) error {
	_, err := rexRun(ctx, "focus", pane.ID)
	return err
}

func (r Rex) Panes(ctx context.Context) ([]review.AgentPane, error) {
	out, err := rexRun(ctx, "ls", "--json")
	if err != nil {
		return nil, err
	}
	var sessions struct {
		Sessions []struct {
			ID    string `json:"session_id"`
			Label string `json:"label"`
		} `json:"sessions"`
	}
	if err := json.Unmarshal(out, &sessions); err != nil {
		return nil, fmt.Errorf("read rex sessions: %w", err)
	}

	var panes []review.AgentPane
	dirs := worktreeDirs(ctx, r.Dir)
	for _, session := range sessions.Sessions {
		out, err := rexRun(ctx, "block", "ls", "-s", session.ID, "--json")
		if err != nil {
			continue
		}
		var list struct {
			Blocks []struct {
				ID       string `json:"block_id"`
				Label    string `json:"label"`
				WindowID string `json:"window_id"`
			} `json:"blocks"`
		}
		if err := json.Unmarshal(out, &list); err != nil {
			continue
		}
		for _, block := range list.Blocks {
			process, err := rexBlockMethod(ctx, session.ID, block.ID, "process", `{}`)
			if err != nil {
				continue
			}
			var processInfo struct {
				Foreground *struct {
					Name string `json:"name"`
					Argv string `json:"argv0"`
					Cwd  string `json:"cwd"`
				} `json:"foreground"`
			}
			if err := json.Unmarshal(process, &processInfo); err != nil || processInfo.Foreground == nil {
				continue
			}
			fg := processInfo.Foreground
			base := fg.Name
			if base == "" {
				base = fg.Argv
			}
			base = strings.TrimPrefix(base, "-")
			base = strings.TrimSpace(filepathBase(base))
			base = strings.TrimSuffix(strings.ToLower(base), ".exe")
			base = commandName(base)
			name, ok := rexNames[base]
			if !ok || fg.Cwd == "" {
				continue
			}
			tree, inTree := inWorktrees(fg.Cwd, dirs)
			if inTree && block.ID != os.Getenv("REX_BLOCK") {
				panes = append(panes, review.AgentPane{ID: block.ID, Name: name, Directory: fg.Cwd, Worktree: tree.dir, Branch: tree.branch, Title: block.Label, State: rexBlockState(ctx, session.ID, block.ID), Session: session.Label})
			}
		}
	}
	return review.DeduplicateAgentPanes(panes), nil
}

func filepathBase(path string) string {
	if i := strings.LastIndexAny(path, `/\`); i >= 0 {
		return path[i+1:]
	}
	return path
}

func rexBlockMethod(ctx context.Context, sessionID, blockID, method, args string) ([]byte, error) {
	payload, err := json.Marshal(map[string]any{"block_id": blockID, "method": method, "args": json.RawMessage(args)})
	if err != nil {
		return nil, err
	}
	return rexRun(ctx, "api", "call", "-s", sessionID, "block.method", string(payload))
}

func rexBlockState(ctx context.Context, sessionID, blockID string) string {
	out, err := rexBlockMethod(ctx, sessionID, blockID, "program_status", `{}`)
	if err != nil {
		return ""
	}
	var result struct {
		Records []struct {
			State string `json:"state"`
		} `json:"records"`
	}
	if err := json.Unmarshal(out, &result); err != nil || len(result.Records) == 0 {
		return ""
	}
	return result.Records[0].State
}

func rexBlockSession(context.Context, string) string {
	return ""
}

func rexRun(ctx context.Context, args ...string) ([]byte, error) {
	out, err := exec.CommandContext(ctx, "rex", args...).CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("rex %s: %w %s", args[0], err, strings.TrimSpace(string(out)))
	}
	return out, nil
}
