# Agents

The **Agents** tab lists active agent panes in the repository and its linked worktrees. Revhunk obtains the live list from the multiplexer it runs inside: TUIOS, Herdr, or tmux.

Press `1` for **Agents**, `2` for **Review**, and `3` for **Pull Request**.

- Move through live panes with `j` and `k`, or use the mouse. Rows show the worktree and branch, plus status and model when the multiplexer reports them.
- `p` opens a prompt for the selected agent; save with `ctrl+s`. TUIOS queues prompts, while Herdr submits them to the agent.
- `enter` focuses the agent's own terminal pane for direct interaction; `ctrl+x` sends an interrupt.
- `N` starts an installed supported agent in the selected agent's worktree, or in the current repository when no agent is selected. Select a harness and save with `ctrl+s`. New agents open below Revhunk by default; `agent-placement` in `config.toml` also accepts `above`, `left`, `right`, and `tab`. TUIOS enables tiling for pane splits, uses an empty workspace for `tab`, and reports an error if none is available.
- `r` opens the selected agent's worktree in the Review tab.
- `g a` changes the default agent for review comments. `S` sends unsent comments to an agent in the reviewed worktree. A review opened from an agent row sends to that selected pane.
- The list refreshes automatically and removes panes that are no longer active.

Terminal output, approvals, and harness-specific model configuration remain in the agent's own pane. Native pane listings do not consistently expose conversation transcripts, token usage, or cost.
