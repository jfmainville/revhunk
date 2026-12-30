# Revhunk

Revhunk is a terminal app for reviewing code changes and pull requests. It keeps diffs, inline comments, coding agents, and GitHub pull requests together in one focused interface.

<p align="center">
  <img src="docs/images/agents.png" alt="Revhunk agents view" width="48%" />
  <img src="docs/images/review.png" alt="Revhunk code review view" width="48%" />
</p>
<p align="center">
  <img src="docs/images/pull-requests.png" alt="Revhunk pull request view" width="48%" />
  <img src="docs/images/readme-review.png" alt="Revhunk reviewing README changes with an inline comment" width="48%" />
</p>

## Install

Download a release from [GitHub Releases](https://github.com/jfmainville/revhunk/releases).

### macOS

```bash
mkdir -p ~/.local/bin
tar -C ~/.local/bin -xzf revhunk_<version>_<os>_<arch>.tar.gz
```

### Linux

For Debian or Ubuntu:

```bash
sudo apt install ./revhunk_<version>_linux_<arch>.deb
```

For other distributions:

```bash
mkdir -p ~/.local/bin
tar -C ~/.local/bin -xzf revhunk_<version>_<os>_<arch>.tar.gz
```

After extracting an archive, ensure `~/.local/bin` is in your `PATH`, or run `~/.local/bin/revhunk` directly.

### Build from source

Requires Go 1.26 or later:

```bash
go build -o bin/revhunk ./cmd/revhunk
./bin/revhunk
```

## Commands

| Command              | Purpose                                                            |
| -------------------- | ------------------------------------------------------------------ |
| `revhunk`            | Open Revhunk in the current repo.                                  |
| `revhunk -base main` | Compare against `main`.                                            |
| `revhunk upgrade`    | Update the binary; `.deb` installs print an `apt install` command. |

## Configuration

Customize Revhunk in `~/.config/revhunk/config.toml`, or `$XDG_CONFIG_HOME/revhunk/config.toml` when `XDG_CONFIG_HOME` is an absolute path. See the [configuration reference](docs/configuration.md).

## Prerequisites

- Git
- A terminal with Nerd Font v3 or later
- Go 1.26 or later when building from source
- GitHub CLI for pull request features: `gh auth login`
- Herdr, TUIOS, tmux, or Rex with a supported coding agent to send comments to agent panes

## Contributing

See [CONTRIBUTING.md](CONTRIBUTING.md) for setup, development commands, conventions, and the issue and pull request workflow.
