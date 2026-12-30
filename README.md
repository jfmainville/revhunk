# Revhunk

Revhunk is a terminal app for reviewing code changes and pull requests. It keeps diffs, inline comments, coding agents, and GitHub pull requests together in one focused interface.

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

Upgrade an installed release with:

```bash
revhunk upgrade
```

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

## Documentation

Revhunk's full configuration and usage documentation will be available on the documentation site.
