# Contributing

Thank you for contributing to Revhunk. Contributions that fix bugs, improve the terminal interface, expand pull request support, or clarify documentation are welcome.

## Prerequisites

- Go 1.26 or later
- `git`
- A Nerd Font version 3 or later set as the terminal font
- [herdr](https://herdr.dev) or `tuios` with Claude Code or opencode to test comment sending
- The [GitHub CLI](https://cli.github.com), `gh`, for pull request features

Sign in to GitHub with `gh auth login` if you will test pull request commands.

## Local setup

Clone the repository and build the binary.

```bash
git clone https://github.com/jfmainville/revhunk.git
cd revhunk
go build -o bin/revhunk ./cmd/revhunk
```

Run the terminal interface from a git repository.

```bash
go run ./cmd/revhunk
```

## Development commands

Run these commands from the repository root:

| Task     | Command                                 |
| -------- | --------------------------------------- |
| Build    | `go build -o bin/revhunk ./cmd/revhunk` |
| Run      | `go run ./cmd/revhunk`                  |
| Format   | `gofmt -w .`                            |
| Vet      | `go vet ./...`                          |
| Test     | `go test ./...`                         |
| Coverage | `go test -cover ./...`                  |

GitHub Actions performs formatting, vet, and test validations for pull requests. All validation checks must pass before merge.

## Coding conventions

- Keep the domain logic in `internal/review`, provider integrations in `internal/provider`, and terminal presentation in `internal/tui`.
- Keep `cmd/revhunk` limited to argument parsing and dependency wiring.
- Follow the existing Go package boundaries and keep interfaces where their implementations are consumed.
- Use the standard library unless an existing dependency already solves the problem clearly.
- Keep changes small and extend existing types and functions before introducing abstractions.
- Add or update focused tests beside the code you change. Test behavior rather than implementation details.
- Keep documentation accurate and update `README.md` only when public behavior or usage changes.

## Issues

Search existing issues before opening a new issue. Include a clear description, the expected behavior, the actual behavior, and steps to reproduce for bug reports. For feature requests, explain the problem and why the change belongs in Revhunk.

## Pull requests

1. Create a branch from the latest default branch (`main`).
2. Make and test your changes locally.
3. Run `gofmt -w .`, `go vet ./...`, and `go test ./...`.
4. Open a pull request with a clear description of the problem and solution.
5. Use the repository pull request template if one is available and keep the PR focused on one change.

Use conventional commit titles when committing, for example `docs: add contributing guidelines` or `fix(tui): handle empty diff`. Pull request titles should briefly describe the complete change.
