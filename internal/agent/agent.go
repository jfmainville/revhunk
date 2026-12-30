package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"

	"github.com/jfmainville/revhunk/internal/review"
)

func New(dir string) review.Agent {
	return NewWithPlacement(dir, "below")
}

func NewWithPlacement(dir, placement string) review.Agent {
	switch {
	case os.Getenv("TUIOS_PANE_ID") != "":
		return Tuios{Dir: dir, Placement: placement}
	case os.Getenv("HERDR_PANE_ID") != "":
		return Agent{Dir: dir, Placement: placement}
	case os.Getenv("TMUX_PANE") != "":
		return Tmux{Dir: dir, Placement: placement}
	case os.Getenv("REX_BLOCK") != "" || os.Getenv("TERM_PROGRAM") == "rex":
		return Rex{Dir: dir, Placement: placement}
	default:
		return noMultiplexer{}
	}
}

type noMultiplexer struct{}

var errNoMultiplexer = errors.New("no multiplexer found, run Revhunk inside herdr, tuios, tmux, or rex")

func (noMultiplexer) Panes(context.Context) ([]review.AgentPane, error) {
	return nil, errNoMultiplexer
}

func (noMultiplexer) Prompt(context.Context, review.AgentPane, string) (string, error) {
	return "", errNoMultiplexer
}

func (noMultiplexer) Available(context.Context) ([]review.AgentKind, error) {
	return nil, errNoMultiplexer
}

func (noMultiplexer) Start(context.Context, review.AgentKind, string, string) (review.AgentPane, error) {
	return review.AgentPane{}, errNoMultiplexer
}

func inRepo(cwd, dir string) bool {
	return cwd == dir || strings.HasPrefix(cwd, dir+"/")
}

type worktree struct {
	dir, branch string
}

func worktreeDirs(ctx context.Context, dir string) []worktree {
	trees := []worktree{{dir: dir}}
	out, err := exec.CommandContext(ctx, "git", "-C", dir, "worktree", "list", "--porcelain", "-z").Output()
	if err != nil {
		return trees
	}
	for _, field := range strings.Split(string(out), "\x00") {
		if path, ok := strings.CutPrefix(field, "worktree "); ok && path != "" {
			trees = append(trees, worktree{dir: path})
		} else if branch, ok := strings.CutPrefix(field, "branch refs/heads/"); ok {
			trees[len(trees)-1].branch = branch
		}
	}
	return trees
}

func inWorktrees(cwd string, trees []worktree) (worktree, bool) {
	var selected worktree
	found := false
	for _, tree := range trees {
		if inRepo(cwd, tree.dir) && (!found || len(tree.dir) >= len(selected.dir)) {
			selected, found = tree, true
		}
	}
	return selected, found
}

type Agent struct {
	Dir       string
	Placement string
}

var names = map[string]string{
	"agy": "Antigravity", "amp": "Amp", "claude": "Claude Code", "cline": "Cline", "codex": "Codex",
	"copilot": "Copilot", "cursor": "Cursor", "devin": "Devin", "droid": "Droid", "gemini": "Gemini",
	"grok": "Grok", "hermes": "Hermes", "kilo": "Kilo", "kimi": "Kimi", "kiro": "Kiro", "letta": "Letta",
	"maki": "Maki", "mastracode": "Mastra Code", "muse": "Muse", "omp": "omp", "opencode": "opencode",
	"pi": "pi", "qodercli": "Qoder", "qwen": "Qwen",
}

func (a Agent) Prompt(ctx context.Context, pane review.AgentPane, text string) (string, error) {
	if pane.ID == "" {
		pane, err := a.Start(ctx, review.AgentKind{ID: "claude", Name: "Claude Code"}, a.Dir, text)
		return pane.Name, err
	}
	_, err := run(ctx, "agent", "prompt", pane.ID, text)
	return pane.Name, err
}

func commandName(id string) string {
	switch id {
	case "claude-code", "claude code":
		return "claude"
	case "gemini-cli":
		return "gemini"
	default:
		return id
	}
}

func installed(names map[string]string) []review.AgentKind {
	var kinds []review.AgentKind
	for id, name := range names {
		if _, err := exec.LookPath(commandName(id)); err == nil {
			kinds = append(kinds, review.AgentKind{ID: id, Name: name})
		}
	}
	slices.SortFunc(kinds, func(a, b review.AgentKind) int {
		if n := strings.Compare(a.Name, b.Name); n != 0 {
			return n
		}
		return strings.Compare(a.ID, b.ID)
	})
	return kinds
}

func (Agent) Available(context.Context) ([]review.AgentKind, error) {
	return installed(names), nil
}

func (a Agent) Start(ctx context.Context, kind review.AgentKind, dir, text string) (review.AgentPane, error) {
	if os.Getenv("HERDR_PANE_ID") == "" {
		return review.AgentPane{}, fmt.Errorf("no agent session open in %s", dir)
	}
	a.Dir = dir
	id, err := a.start(ctx, kind.ID)
	if err != nil {
		return review.AgentPane{}, err
	}
	if text != "" {
		if _, err := run(ctx, "agent", "prompt", id, text); err != nil {
			return review.AgentPane{}, err
		}
	}
	return review.AgentPane{ID: id, Name: kind.Name}, nil
}

func (Agent) Interrupt(ctx context.Context, pane review.AgentPane) error {
	_, err := run(ctx, "agent", "send-keys", pane.ID, "ctrl+c")
	return err
}

func (Agent) Focus(ctx context.Context, pane review.AgentPane) error {
	out, err := run(ctx, "pane", "layout", "--pane", pane.ID)
	if err != nil {
		return err
	}
	var result struct {
		Result struct {
			Layout *struct {
				Zoomed  bool   `json:"zoomed"`
				Focused string `json:"focused_pane_id"`
			} `json:"layout"`
		} `json:"result"`
	}
	if err := json.Unmarshal(out, &result); err != nil {
		return fmt.Errorf("read herdr pane layout: %w", err)
	}
	if result.Result.Layout == nil {
		return errors.New("herdr pane layout returned no layout")
	}
	if result.Result.Layout.Zoomed && result.Result.Layout.Focused != pane.ID {
		if _, err := run(ctx, "pane", "zoom", "--pane", pane.ID, "--off"); err != nil {
			return err
		}
	}
	_, err = run(ctx, "agent", "focus", pane.ID)
	return err
}

func (a Agent) Panes(ctx context.Context) ([]review.AgentPane, error) {
	out, err := run(ctx, "agent", "list")
	if err != nil {
		return nil, err
	}
	var list struct {
		Result struct {
			Agents []struct {
				Agent  string `json:"agent"`
				Cwd    string `json:"cwd"`
				PaneID string `json:"pane_id"`
				Name   string `json:"name"`
				State  string `json:"agent_status"`
			} `json:"agents"`
		} `json:"result"`
	}
	if err := json.Unmarshal(out, &list); err != nil {
		return nil, fmt.Errorf("read herdr agents: %w", err)
	}
	var panes []review.AgentPane
	dirs := worktreeDirs(ctx, a.Dir)
	for _, ag := range list.Result.Agents {
		tree, inTree := inWorktrees(ag.Cwd, dirs)
		if name, ok := names[ag.Agent]; ok && inTree && ag.PaneID != os.Getenv("HERDR_PANE_ID") {
			panes = append(panes, review.AgentPane{ID: ag.PaneID, Name: name, Directory: ag.Cwd, Worktree: tree.dir, Branch: tree.branch, Title: ag.Name, State: ag.State})
		}
	}
	return review.DeduplicateAgentPanes(panes), nil
}

func (a Agent) start(ctx context.Context, kind string) (string, error) {
	args := []string{"pane", "split", "--current", "--direction", "down", "--cwd", a.Dir, "--no-focus"}
	switch a.Placement {
	case "right", "left":
		args[4] = "right"
	case "tab":
		args = []string{"tab", "create", "--cwd", a.Dir, "--no-focus"}
		if workspace := os.Getenv("HERDR_WORKSPACE_ID"); workspace != "" {
			args = append(args, "--workspace", workspace)
		}
	}
	out, err := run(ctx, args...)
	if err != nil {
		return "", err
	}
	var split struct {
		Result struct {
			Pane struct {
				PaneID string `json:"pane_id"`
			} `json:"pane"`
			RootPane struct {
				PaneID string `json:"pane_id"`
			} `json:"root_pane"`
		} `json:"result"`
	}
	if err := json.Unmarshal(out, &split); err != nil {
		return "", fmt.Errorf("read herdr new pane: %w", err)
	}
	pane := split.Result.Pane.PaneID
	if a.Placement == "tab" {
		pane = split.Result.RootPane.PaneID
	}
	if pane == "" {
		return "", errors.New("herdr returned no pane")
	}
	if a.Placement == "left" || a.Placement == "above" {
		if _, err := run(ctx, "pane", "swap", "--source-pane", pane, "--target-pane", os.Getenv("HERDR_PANE_ID")); err != nil {
			return "", fmt.Errorf("place new herdr pane %s: %w", pane, err)
		}
	}
	_, err = run(ctx, "agent", "start", "revhunk-"+strings.ReplaceAll(pane, ":", "-"), "--kind", kind, "--pane", pane)
	return pane, err
}

func run(ctx context.Context, args ...string) ([]byte, error) {
	out, err := exec.CommandContext(ctx, "herdr", args...).CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("herdr %s %s: %w %s", args[0], args[1], err, strings.TrimSpace(string(out)))
	}
	return out, nil
}
