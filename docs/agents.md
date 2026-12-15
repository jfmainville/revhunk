# Agents and worktrees

The **Agents** tab connects to the local OpenCode v2 service through the installed `opencode` CLI. OpenCode keeps its own credentials, permissions, sessions, tools, and configuration. Revhunk renders the conversation with its selected theme.

Press `1` for **Agents**, `2` for **Review**, and `3` for **Pull Request**. The session list includes inactive sessions from the current project and its worktrees. A filled circle marks a running session. Indented sessions are subagents.

- `n` starts a session in the displayed worktree. `ctrl+t` cycles the worktree used for new sessions.
- `ctrl+n` asks for a branch name, creates a linked worktree under `<current-worktree>-worktrees/<branch>`, and starts a session there. It never replaces an existing path or branch.
- `N` starts a child session. If several subagent types are available, choose one with `j` and `k`, then press `enter`.
- `i` focuses the prompt. `ctrl+s` sends it, `enter` adds a line, and `esc` leaves the prompt. Type `/skill <name>` to activate an available skill.
- `tab` switches focus between the session list and conversation. In the conversation, `j`, `k`, page keys, and the mouse wheel scroll. Click a session to select it.
- Permission requests show their action and resources. `a` allows once, `A` always allows, and `d` rejects. `ctrl+x` interrupts the selected session. Questions appear in the conversation; press `i` and enter an answer or option number. A form with multiple fields accepts a JSON object.
- `r` opens the selected session's branch in **Review**. On a terminal at least 100 columns wide, the agent appears beside the diff; `tab` switches focus and `P` hides or restores the agent pane.

The conversation shows tool inputs and text output, plus additions, removals, and patches for the latest turn when OpenCode provides them. The review diff shows the selected branch against the configured base. If the branch is checked out in its worktree, uncommitted changes are included. Otherwise Revhunk shows the committed branch without checking it out or changing the worktree.

Revhunk records the branch on new sessions. Older sessions without that metadata ask for their branch or full commit ID once when opened for review. If a past session's worktree is gone, its conversation remains in the project history and its recorded branch can be reviewed from an available worktree. Comments cannot be sent to a missing worktree, or to a session whose recorded branch is no longer checked out there.

Review comments and viewed state are isolated by worktree. For linked worktrees, existing branch review state is copied into the worktree's state on first use when the branch belongs to only that worktree. The original state remains intact. `S` sends unsent comments to an eligible session in the reviewed worktree and branch, offering a picker when needed. Existing multiplexer agents remain available as destinations.
