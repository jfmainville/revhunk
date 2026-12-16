# Agents and worktrees

The **Agents** tab connects to the local OpenCode v2 service through the installed `opencode` CLI. It shows a navigable table of sessions for the current repository and the worktrees and branches associated with them.

Press `1` for **Agents**, `2` for **Review**, and `3` for **Pull Request**. The table includes inactive sessions from the current project and its worktrees. Press `s` to switch between the current repository and all projects on the host. An animated indicator marks a running session. The status line reports when the selected agent is waiting for an answer or blocked on permission.

- `ctrl+n` asks for a branch name, creates a linked worktree under `<current-worktree>-worktrees/<branch>`, and starts a session there. `ctrl+t` cycles the parent worktree. It never replaces an existing path or branch.
- `j` and `k` move through table rows. `enter` or `r` opens the selected session in **Review**.
- `p` opens a Markdown prompt modal for the selected agent. `ctrl+s` queues the prompt, and `esc` returns to normal mode before closing the modal. Sending failures preserve the prompt for retry. Monitor execution and respond to the agent in its OpenCode window.
- `gb` opens the local and remote branch picker for the Agent view diff base.
- `N` starts a child session. If several subagent types are available, choose one with `j` and `k`, then press `enter`.
- `d d` asks for confirmation, then deletes the selected session and its child sessions.
- `r` opens the selected session's branch in **Review**. The Review tab keeps the conversation and prompt beside or inside the diff view.

The table shows the agent, session description, worktree and branch, additions and deletions against the configured base, product, current model, the most recently measured context-window tokens, and cumulative estimated cost in US dollars when the agent service provides them. Branch totals include uncommitted changes when that branch is checked out in its worktree. The review diff shows the selected branch against the configured base. If the branch is checked out in its worktree, uncommitted changes are included. Otherwise Revhunk shows the committed branch without checking it out or changing the worktree.

Revhunk records the branch on new sessions. When there are no linked worktrees, sessions without that metadata display the repository's current branch; otherwise they show an unknown branch. They still ask for their branch or full commit ID once when opened for review. If a past session's worktree is gone, its conversation remains in the project history and its recorded branch can be reviewed from an available worktree. Comments cannot be sent to a missing worktree, or to a session whose recorded branch is no longer checked out there.

Review comments and viewed state are isolated by worktree. For linked worktrees, existing branch review state is copied into the worktree's state on first use when the branch belongs to only that worktree. The original state remains intact. `S` sends unsent comments to an eligible session in the reviewed worktree and branch, offering a picker when needed. Existing multiplexer agents remain available as destinations.
