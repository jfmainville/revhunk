# Revhunk

Revhunk is a terminal pull request review tool for Git and GitHub. Review every commit and working-tree change on the current branch as one continuous diff, leave inline comments, send feedback to coding agents, and manage pull requests without leaving your terminal.

## Highlights

- Review commits, staged and unstaged changes, and untracked textual files together.
- Add inline comments, suggestions, notes, and issues with vim-style editing.
- Send or copy review feedback to a coding agent pane.
- Browse, comment on, review, and merge GitHub pull requests.
- Keep comments and viewed files in `.git/revhunk.json` per branch or pull request.

## Requirements

- Go 1.26 or later
- `git`
- A terminal using a [Nerd Font](https://www.nerdfonts.com) version 3 or later
- The [GitHub CLI](https://cli.github.com), `gh`, only for Pull Request features. Run `gh auth login` before using them.
- [herdr](https://herdr.dev), `tuios`, or `tmux` with a supported coding agent only to send comments to agent panes.

## Install

Download a release for Linux or macOS on `amd64` or `arm64` from the [GitHub releases page](https://github.com/jfmainville/revhunk/releases). Linux releases include `.tar.gz` archives and `.deb` packages.

Install a Debian package with:

```bash
sudo apt install ./revhunk_<version>_linux_<arch>.deb
```

Extract an archive and place `revhunk` on your `PATH`:

```bash
mkdir -p ~/.local/bin
tar -C ~/.local/bin -xzf revhunk_<version>_<os>_<arch>.tar.gz
```

Upgrade an existing release from the terminal:

```bash
revhunk upgrade
```

Revhunk verifies `checksums.txt` before replacing a binary. If Revhunk is installed under `/usr/bin` from a `.deb`, the upgrade command downloads and verifies the matching package and prints the `sudo apt install` command to run.

To build and run from source:

```bash
go build -o bin/revhunk ./cmd/revhunk
./bin/revhunk
```

## Quick start

Run Revhunk inside a git repository:

```bash
cd <repository>
revhunk
```

The interface opens on the **Agents** tab. Press `2` to open **Review**.

1. The **Review** tab compares the current branch with its base branch.
2. Use `j` and `k` or the mouse to select a commit or file.
3. Move through the diff and press `c` to comment on a line or range, or `C` to comment on the whole file.
4. Press `ctrl+s` to save a comment. Use `tab` to change its type.
5. Press `S` to send unsent comments to an active coding-agent pane, or `y` to copy them.
6. Press `3` to open **Pull Request** and browse pull requests for the repository.
7. Press `?` at any time to show all available keys.

Use `-base` to compare against a specific branch:

```bash
revhunk -base main
```

See [Configuration](docs/configuration.md) to set a persistent base branch, theme, agent, leader key, and key bindings.

## Interface

Revhunk has three tabs:

| Tab              | Purpose                                                          | Open |
| ---------------- | ---------------------------------------------------------------- | ---- |
| **Agents**       | Start, select, prompt, interrupt, and review coding-agent panes. | `1`  |
| **Review**       | Review the current branch or a coding-agent worktree.            | `2`  |
| **Pull Request** | Browse and act on GitHub pull requests.                          | `3`  |

A screen of Revhunk typically contains a commit or agent list, a file explorer, a continuous diff, and optional inline comments. The status bar shows the active mode and loading or result messages. On the **Review** tab it also shows the branch, search state, comment count, and viewed-file count.

For more detailed screenshots or terminal examples, the [project documentation](docs/) and the interface's built-in `?` help cover the supported views and keys.

## Navigation

- `tab` and `shift+tab` cycle focus.
- `j` and `k`, or `↓` and `↑`, move through lists and diffs.
- `f` and `F` move to the next and previous file.
- `/` searches the diff; `n` and `N` move between matches.
- `v` starts a visual range selection, then `c` comments on it.
- `t` shows or hides the comments pane.
- `-` marks the file under the cursor viewed.
- `g f` opens the current file in `$VISUAL`, `$EDITOR`, or `nvim`.
- `esc` cancels the current selection or closes help and modals.
- `q` quits; `ctrl+c` quits immediately.

## Pull request workflow

Press `3` to open the **Pull Request** tab. The left pane lists pull requests and the right pane shows details, activity, comments, commits, and files.

- Press `s` to change the pull request filter.
- Press `enter` to focus the selected pull request details.
- Press `gd` to open its review diff.
- Press `A` to search and run pull request actions.
- Press `ge` to edit the title and description.
- Press `gc` to create a pull request.
- Press `gu` to review a pull request by URL.
- Press `g b` to change the review target branch.

See [Pull requests](docs/pull-requests.md) for the complete pull request workflow and integration behavior.

## Commands

| Task                     | Command                                 |
| ------------------------ | --------------------------------------- |
| Launch the TUI           | `revhunk` or `revhunk tui`              |
| Launch from source       | `go run ./cmd/revhunk`                  |
| Review another base      | `revhunk -base <branch>`                |
| Clear saved review state | `revhunk -cleanup`                      |
| Print the version        | `revhunk -version`                      |
| Upgrade a release        | `revhunk upgrade`                       |
| Build                    | `go build -o bin/revhunk ./cmd/revhunk` |
| Format                   | `gofmt -w .`                            |
| Vet                      | `go vet ./...`                          |
| Test                     | `go test ./...`                         |

Coding agents can reply from a shell with `revhunk reply <id> <text>`.

## Documentation

- [Configuration](docs/configuration.md): base branch, themes, key bindings, and default agent.
- [Agents](docs/agents.md): TUIOS, Herdr, tmux, and coding-agent panes.
- [Pull requests](docs/pull-requests.md): browsing, review, actions, and GitHub integration.
- [Release process](docs/releases.md): versions and release artifacts.
- [Contributing](CONTRIBUTING.md): local setup and development workflow.

## Status bar

The bar under the panes shows the mode on the left and messages on the right, each after an icon, `x-circle` for an error, `alert` for a warning, `check` for a result, or a spinner while loading or sending. A message clears after 5 seconds, or at the next key, and a spinner stays until the work is done. On the Review tab the bar also shows the branch, the search, and the comment and viewed counts.

## Review tab

Run Revhunk from inside a git repository. The **Review** tab compares the current branch with its base branch, from their merge base to the working tree, so commits, staged and unstaged edits, and untracked files all show. Untracked files that are binary or larger than 1 MB are listed without a diff.

- **commits** lists `all changes` and each commit on the branch. Selecting a commit shows only that commit's diff. The pane takes at most 10 rows, or a third of the height when that is smaller, and scrolls to keep the selected commit in view.
- **files** lists the changed files grouped by directory, each with its added and removed line counts, and the totals in the pane title. Reviewed files move to a **Reviewed** section at the bottom, listed by full path. Marking a file reviewed from this pane selects the next file still to review. Selecting a file scrolls the diff to it, and moving through the diff keeps the file under the cursor selected, marked with a yellow bar.
- **continuous diff** shows every file one after another, with the base branch it compares against in its title, each under a header with its status, line counts, and viewed state. Added and removed lines are tinted, each line shows its number in the current file, or in the old file for removed lines, and code is syntax highlighted. Like on GitHub, each removed line is paired in order with an added line of the same change, and the words that differ between them get a stronger tint, unless the lines share less than half their text. The diff shows as soon as it loads and its colors follow a moment later, since highlighting a large diff takes longer than reading it. Lines wider than the pane wrap onto the next rows without changing the file.
- Comments are drawn inline under the line, range, or file header they belong to. They support Markdown, and a ` ```suggestion ` block is shown as a suggested change against the commented lines.
- **comments**, hidden until `t` is pressed, lists every comment on the branch with its file, lines, commit, and state. `enter` jumps to the selected comment, switching to its commit view when needed, `x` resolves or reopens it, and `dd` deletes it. Resolved comments show a `check` icon and the `resolved` state.
- A file marked viewed collapses and stays viewed until its diff changes. The reload notices the change, on the Review tab and in a pull request's review diff, and expands the file again as not viewed.

Comments and viewed state are saved per branch in `.git/revhunk.json`. When Revhunk starts, it drops the comments and viewed state of branches that no longer exist locally, or whose upstream is gone after a `git fetch --prune`. The current branch, even a detached `HEAD`, is always kept.

`S` sends the comments not sent yet to a live coding-agent pane open in this repository, and `y` copies the same text to the clipboard. The text lists each comment with its ID, file, lines, commit, the commented code, and the replies so far, and asks the agent to answer each one with `revhunk reply <id> "<text>"`. `S` uses the multiplexer Revhunk runs in: `tuios` when `TUIOS_PANE_ID` is set, `herdr` when `HERDR_PANE_ID` is set, and an error otherwise. It lists only active panes from `tuios list-agents --json` or `herdr agent list`, skipping the pane Revhunk runs in. It submits the text with `herdr agent prompt`, or queues it with `tuios queue -w`, and marks the comments sent once the multiplexer accepts it. Cleared panes disappear from the list and remain drafts until sent to another live pane.

`gf` hands the pane to `$VISUAL`, else `$EDITOR`, else `nvim`, run as `<editor> +<line> <file>` from the repository root, and Revhunk comes back and refreshes when the editor exits. On a removed line it opens the nearest line that still exists.

Revhunk reloads commits, the diff, viewed state, and comments every 2 seconds, keeping the cursor on the same line. New commits and file edits therefore show up on their own, and checking out another branch switches the review, its comments, and its viewed state to that branch, and agent replies appear under their comment, which moves from `draft` to `sent` to `replied`. Once the agent has replied, `r` opens an editor under the comment to answer it. Your reply shows as `your reply` after a `reply` icon and turns the comment back into a `draft`, so the next `S` sends it again with the whole thread. A comment stays until you delete it with `dd` or `DD`. `x` resolves the comment under the cursor instead: it leaves the diff and is no longer sent to the agent, but stays in the comments pane, where `x` reopens it. Comments on a file that no longer exists in the working tree are deleted automatically, except comments on the removed lines or the whole file when the branch deletes that file. Replies work with any agent that can run shell commands, since the prompt gives the full path of the running `revhunk` binary.

### Keys

| Key                              | Action                                                                                 |
| -------------------------------- | -------------------------------------------------------------------------------------- |
| `tab`, `shift+tab`               | Cycle focus between the visible panes                                                  |
| `l`                              | Focus the diff                                                                         |
| `ctrl+w` then `h`, `j`, `k`, `l` | Focus the pane to the left, below, above, or right, like vim windows                   |
| Click                            | Focus a pane and select the commit, file, line, or comment under the pointer           |
| Mouse wheel                      | Focus and scroll the pane under the pointer, the diff without moving the cursor        |
| Click and drag                   | Select the lines of one file in visual mode, like `v`, scrolling past the pane's edges |
| `j`/`↓`, `k`/`↑`                 | Move down or up                                                                        |
| `gg`, `G`                        | Go to the top or bottom of the diff                                                    |
| `ctrl+d`, `ctrl+u`               | Move half a page down or up in the diff, focusing it                                   |
| `pgdn`, `pgup`/`b`               | Move a page down or up in the diff, focusing it                                        |
| `f`, `F` (or `]f`, `[f`)         | Next or previous file                                                                  |
| `h`, `H` (or `}`, `{`)           | Next or previous block of added or removed lines                                       |
| `/`                              | Search every file in the diff, showing the current match and the total                 |
| `n`, `N` (or `ctrl+n`, `ctrl+p`) | Next or previous match, `ctrl+n` and `ctrl+p` also work while typing                   |
| `v`, `V`                         | Start or stop selecting a range of lines                                               |
| `c`                              | Comment on the current line, the range, or file header                                 |
| `C`                              | Comment on the whole file                                                              |
| `dd`                             | Delete the comment under the cursor                                                    |
| `x`                              | Resolve or reopen the comment under the cursor                                         |
| `r`                              | Reply to the agent's answer on the comment under the cursor                            |
| `t`                              | Show or hide the comments pane                                                         |
| `space e`                        | Show the files and commits panes and focus the files, or hide them                     |
| `DD`                             | Delete every comment on the branch                                                     |
| `-`                              | Toggle the file's viewed state                                                         |
| `S`                              | Send unsent comments to the agent                                                      |
| `y`                              | Copy unsent comments to the clipboard                                                  |
| `gf`                             | Open the file at the cursor's line in `$VISUAL`, `$EDITOR`, or `nvim`                  |
| `gd`                             | Review the branch's pull request on the **Pull Request** tab                           |
| `gu`                             | Review a pull request from its GitHub URL on the **Pull Request** tab                  |
| `1`, `2`                         | Show the **Agent** or **Pull Request** tab, also by clicking its name                  |
| `?`                              | Show every key, the bar at the bottom lists only the essential ones                    |
| `esc`                            | Stop selecting, clear the search, or close the help, a modal, or a window              |
| `q`, `ctrl+c`                    | Quit                                                                                   |

Clicking a comment in the comments pane jumps to it like `enter`. Every line of a visual selection, the cursor's line included, uses the same selection color. While mouse support is on, most terminals select text with `shift` held down.

### Comment editor

| Key                | Action                                                                                                                                                                                                                 |
| ------------------ | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `ctrl+s`           | Save the comment                                                                                                                                                                                                       |
| `enter`            | Insert a newline                                                                                                                                                                                                       |
| `tab`, `shift+tab` | Cycle the type (comment, note, issue, suggestion), each drawn in its own color, with issues in red. Picking suggestion adds the commented lines as a ` ```suggestion ` block to edit, and leaving it removes the block |
| `esc`, `jj`        | Switch to normal mode, where `esc` cancels                                                                                                                                                                             |

The comment text works like vim, on the **Agents** tab and in the pull request review diff, and its Markdown is highlighted as you type: headings, lists, bold, italic, code, links, and quotes. It starts in insert mode, `esc` or `jj` switches to normal mode, where `h` `j` `k` `l`, `w` `b`, `0` `$`, `gg` `G`, `ctrl+d` `ctrl+u`, `i` `a` `I` `A` `o` `O`, `x`, `dd`, `ciw` `cw` `diw` `dw` work, and `esc` in normal mode cancels. `ciw` changes the word under the cursor, `cw` changes to the end of the word, `diw` deletes the word, and `dw` deletes up to the next word. A text longer than its box scrolls to follow the cursor. The cursor is a bar in insert mode and a block in normal mode, in every comment box and modal, and the one line search fields of the modals, always typing, show a bar.

Every modal and editor saves with `ctrl+s` only and cancels or closes with `esc` only, so `q` and `enter` are never a shortcut for either.

## Pull Request tab

Press `3` to open the **Pull Request** tab, and `1` or `2` to go back to the **Agents** or **Review** tab. It lists the open pull requests of the current repository on GitHub, loaded in the background once the branch loads so the tab opens with them, and `s` switches the filter to the ones assigned to you, the ones where your review is requested, the ones you authored, and the ones that involve you, across every repository, then back to the current one. Each pull request takes two lines. The first shows GitHub's state icon, a green `git-pull-request` when open, a gray `git-pull-request-draft` for a draft, a purple `git-merge` when merged, and a red `git-pull-request-closed` when closed, then a mark for its latest checks, a green `✓` passed, `●` running, or `✗` failed, then its number, its title, cut with `…` when it doesn't fit, its added and removed lines, its author, and how long ago it was opened and last updated, each in a column under a header so the rows line up. The second line shows the repository. The list takes 60% of the width and the details sidebar the rest.

The sidebar on the right shows the selected pull request, and `enter` focuses it. `tab` and `shift+tab` move between its tabs:

- **Overview** shows the title, the state in a chip with the list's state icon and color, `DRAFT` in gray for a draft instead of `OPEN`, line counts, then assignees, reviewers with their review state, labels, the checks of the latest commit, and the description rendered as Markdown, each separated by a blank line.
- **Activity** lists the comments, replies, and reviews in the order they happened.
- **Comments** shows the conversation, the reviews with a message, and the review threads on code, with their replies and reactions. `j` and `k` or a click select a comment, marked with its author in the accent color while the sidebar has focus, for `r` to reply or `+` to react. New comments are added from the actions modal.
- **Commits** and **Files** list the pull request's commits and changed files.

Every change is sent to GitHub through `gh`, then the pull request reloads. The list and the selected pull request also reload every 10 seconds while the tab is open, so new checks, comments, and reviews show up on their own.

`gd` opens the pull request's diff in the same continuous diff as the **Review** tab, with the commits and files panes, search, viewed state, and comments. Comments there are GitHub review comments: `c`, `C`, and a ` ```suggestion ` block add them to your pending review, they show with their author, replies, and `pending`, `resolved`, or published state, and `dd` deletes one. The review diff reloads every 15 seconds, and `esc` closes it once nothing is selected or searched. Viewed files are saved locally, like on the **Review** tab. A note or an issue is posted as a regular comment since GitHub has no such types.

`A` opens the actions of the selected pull request, also from the review diff. With no pull request selected it lists only the ones that need none. It opens in its search, where typing filters them and `↓` `↑` or `ctrl+n` `ctrl+p` move. `esc` leaves the search for the list, where `j` `k` move and `/` or `i` goes back to the search, and `esc` there closes it. `enter` runs the selected action. Each action has its Octicon in the accent color:

| Action                                               | Does                                                                                                                                                                                                                                                                                                                |
| ---------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `pencil` Edit the title and description              | Same as `ge`                                                                                                                                                                                                                                                                                                        |
| `file-diff` Review the diff                          | Same as `gd`, not listed in the review diff                                                                                                                                                                                                                                                                         |
| `git-branch` Check out the branch locally            | Check out the pull request's branch in this repository, fetching it first when needed, and only when this repository's `origin` is the pull request's repository. Local changes that the checkout would overwrite stop it with git's reason, and a branch with commits the pull request doesn't have stays as it is |
| `link-external` Review a pull request from its URL   | Same as `gu`, not listed in the review diff                                                                                                                                                                                                                                                                         |
| `plus` Create a pull request                         | Same as `gc`. Pick the branch, the current one by default, and the target branch, the default branch by default, then write the title and description in the same boxes as `ge`. The branch must be pushed                                                                                                          |
| `comment` Comment                                    | Comment on the pull request                                                                                                                                                                                                                                                                                         |
| `code-review` Submit a review                        | Comment, approve, or request changes, picked in a dropdown that `enter` opens. Like on GitHub, a comment or request for changes without a message needs inline comments in the review                                                                                                                               |
| `git-merge` Merge                                    | Merge after confirming the method and the commit message                                                                                                                                                                                                                                                            |
| `git-pull-request-closed` Close without merging      | Close after confirming, with an optional comment                                                                                                                                                                                                                                                                    |
| `git-pull-request` Mark as ready for review          | Take the pull request out of draft, like `gh pr ready`                                                                                                                                                                                                                                                              |
| `git-pull-request-draft` Convert to draft            | Turn the open pull request back into a draft, like `gh pr ready --undo`                                                                                                                                                                                                                                             |
| `person` Assignees, `people` Reviewers, `tag` Labels | Pick in a searchable list of the repository's users or labels                                                                                                                                                                                                                                                       |

`ge` opens a large modal with two vim boxes, a one line `title` and the Markdown `description` under it, and `tab` moves between them, keeping the vim mode. It starts on the title in normal mode. An `into` dropdown above it changes the target branch, starting on the current one, and `shift+tab` reaches it. The branches load in the background, so the modal opens right away.

Merging asks to confirm in a modal that lists only the merge methods the repository allows, with the commit message GitHub would use in the same title and description boxes as `ge`, starting in normal mode. The description box is smaller than the one of `ge` and scrolls when the message is longer. A rebase keeps each commit's message, so it has none. The modal warns when the branch conflicts with its base, is behind it, has failing checks, or is blocked by branch protection. GitHub still decides, so a blocked merge, missing permission, or a branch that got new commits since it loaded shows GitHub's reason in the status line and leaves the pull request open. A successful merge reloads the pull request to show its merged state, and its icon in the list turns purple right away. A merged or closed pull request stays in the list for 5 seconds before it leaves. Draft, closed, and merged pull requests don't open the modal.

`gu`, on either tab, opens a modal that takes a pull request URL such as `https://github.com/owner/repo/pull/123` and opens its review diff, so a pull request outside the list needs no searching. `ctrl+s` opens it. The URL field starts in insert mode and works like vim: `esc` or `jj` switches to normal mode, where `h` `l`, `0` `$`, `i` `a` `I` `A`, `x`, and `ciw` `cw` `diw` `dw` work, and `esc` there closes the modal. A URL that is not a `github.com` pull request keeps the modal open with the reason, and a repository or pull request you can't reach, or a `gh` sign in problem, shows the `gh` error in the status line.

| Key                    | Action                                                                      |
| ---------------------- | --------------------------------------------------------------------------- |
| `j`/`↓`, `k`/`↑`       | Move through the list, or the selected comment or the text in the sidebar   |
| `gg`, `G`              | Go to the top or bottom                                                     |
| `ctrl+d`, `ctrl+u`     | Scroll the sidebar half a page                                              |
| `enter`, `esc`         | Focus the sidebar, or go back to the list                                   |
| `ctrl+w` then `l`, `h` | Focus the sidebar or the list                                               |
| `tab`, `shift+tab`     | Next or previous sidebar tab                                                |
| `s`                    | Next filter: this repo, assigned, review requested, authored, involved      |
| `A`                    | Search and run the pull request's actions, also from the review diff        |
| `ge`                   | Edit the title and the Markdown description, also from the review diff      |
| `r`                    | Reply to the selected comment, quoting it when it is not in a review thread |
| `+`                    | React to the selected comment, picking a reaction you gave removes it       |
| `x`                    | Resolve or reopen the selected review thread                                |
| `gd`                   | Review the diff with GitHub review comments                                 |
| `gu`                   | Review the diff of a pull request from its GitHub URL                       |
| `gc`                   | Create a pull request                                                       |
| Click, mouse wheel     | Select a pull request or sidebar tab, or focus and scroll the sidebar       |

The modals save with `ctrl+s` and cancel with `esc`, like the comment editor. Pasting works in every modal field and in the comment editor. `tab` moves between their fields, and `j` and `k` pick in a list. Their Markdown text works like vim, the same as the comment editor.

The assignee and reviewer pickers list the users who can be assigned in the repository, and the label picker its labels, with the current ones selected first. Like the actions, they open in their search, and `esc` leaves it for the list where `j` `k` move. `space` selects or clears, and `ctrl+s` saves. The author is left out of the reviewers.

## CLI

```
revhunk [-base <branch>] [tui]   Launch the terminal review interface (default)
revhunk -cleanup                 Delete .git/revhunk.json and exit
revhunk -version                 Print the version and exit
```

Coding agents answer comments with `revhunk reply <id> <text>`, which the prompt sent by `S` explains, so it is left out of `--help`.

`-base` sets the branch to compare against. It defaults to the remote's default branch (`origin/HEAD`), or `main` when there is none.

`-cleanup` deletes `.git/revhunk.json`, removing every saved comment and viewed file for all branches and pull requests, then exits without opening the interface.

`-version` prints the release version, such as `revhunk 1.4.0`, or `revhunk dev` for a binary built from source.

## Configuration

Revhunk reads `config.toml` from `~/.config/revhunk/`, or from `$XDG_CONFIG_HOME/revhunk/` when that is set, to set the base branch, the leader key, and key bindings. Flags override it. The [configuration guide](docs/configuration.md) has a sample file and the rules.

## Contributing

See [CONTRIBUTING.md](CONTRIBUTING.md) for local setup, development commands, coding conventions, and the issue and pull request workflow.

## Project layout

| Package                    | Responsibility                                                                                                                                                                     |
| -------------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `cmd/revhunk`              | CLI entry point and dependency wiring                                                                                                                                              |
| `internal/review`          | Review and pull request domain types, diff line parsing, the `Source`, `Store`, `Host`, and `Agent` boundaries, and the `Service` that all clients use. It has no UI dependencies. |
| `internal/provider/git`    | Local git provider implementing `review.Source` for the commits on the current branch                                                                                              |
| `internal/provider/github` | GitHub provider through `gh`, implementing `review.Host` for pull requests, and `review.Source` and `review.Store` for a pull request's review diff                                |
| `internal/agent`           | Lists active panes and starts, prompts, or queues supported coding agents in `herdr`, `tuios`, or `tmux`, implementing `review.Agent`                                              |
| `internal/store`           | JSON file store implementing `review.Store`                                                                                                                                        |
| `internal/tui`             | Bubble Tea presentation layer, with `chroma` for syntax highlighting, `glamour` for Markdown comments, and every default key binding in `keys.go`                                  |
