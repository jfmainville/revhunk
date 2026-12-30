# Agents

The **Agents** tab lists active agent panes in the current repository and its linked worktrees. Run Revhunk inside TUIOS, Herdr, tmux, or Rex to manage agent panes. Revhunk detects the active multiplexer from its environment. Rex lists matching agent panes across its sessions.

Press `1` for **Agents**, `2` for **Review**, and `3` for **Pull Request**.

- Move through panes with `j` and `k`, or use the mouse. Rows show the worktree and branch, plus status and model when available.
- `p` opens a prompt for the selected agent; save with `ctrl+s`. TUIOS queues prompts, Herdr submits them through its agent interface, and tmux and Rex send text to the terminal and press Enter. Rex exposes terminal controls, not agent-specific queue or readiness state.
- `enter` focuses the agent's terminal pane; `ctrl+x` sends Ctrl+C to interrupt it.
- `N` starts an installed supported agent in the selected agent's worktree, or in the current repository when no agent is selected. Select an agent and save with `ctrl+s`.
- New agents open below Revhunk by default. Set `agent-placement` in `config.toml` to `above`, `left`, `right`, or `tab` to change the placement. TUIOS needs an empty workspace for a new tab; Rex opens a new window.
- `r` opens the selected agent's worktree in the Review tab.
- `g a` changes the default agent for review comments. `S` sends unsent comments to an agent in the reviewed worktree. A review opened from an agent row sends to that selected pane.
- The list refreshes automatically and removes panes that are no longer active.

Terminal output, approvals, and harness-specific model configuration remain in the agent's own pane. Native pane listings do not consistently expose conversation transcripts, token usage, or cost.
