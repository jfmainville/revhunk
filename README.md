# Revhunk

Revhunk is a terminal app for reviewing code changes and pull requests. It keeps diffs, inline comments, coding agents, and GitHub pull requests together in one focused interface.

<p align="center">
  <img src="docs/images/agents.png" alt="Revhunk agents view" width="32%" />
  <img src="docs/images/review.png" alt="Revhunk code review view" width="32%" />
  <img src="docs/images/pull-requests.png" alt="Revhunk pull request view" width="32%" />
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

### Build from source

Requires Go 1.26 or later:

```bash
go build -o bin/revhunk ./cmd/revhunk
./bin/revhunk
```

## Commands

| Command              | Purpose                           |
| -------------------- | --------------------------------- |
| `revhunk`            | Open Revhunk in the current repo. |
| `revhunk -base main` | Compare against `main`.           |
| `revhunk upgrade`    | Install the latest release.       |

## Configuration

Customize Revhunk in `~/.config/revhunk/config.toml`, or `$XDG_CONFIG_HOME/revhunk/config.toml` when `XDG_CONFIG_HOME` is an absolute path. See the [configuration reference](docs/configuration.md).

## Prerequisites

- Git
- A terminal with Nerd Font v3 or later
- Go 1.26 or later when building from source
- GitHub CLI for pull request features: `gh auth login`
- Herdr, TUIOS, tmux, or Rex with a supported coding agent to send comments to agent panes

## Supported systems

- macOS on amd64 and arm64
- Linux on amd64 and arm64

## Contributing

See [CONTRIBUTING.md](CONTRIBUTING.md) for setup, development commands, conventions, and the issue and pull request workflow.
