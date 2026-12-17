package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/jfmainville/revhunk/internal/agent"
	"github.com/jfmainville/revhunk/internal/config"
	"github.com/jfmainville/revhunk/internal/harness"
	"github.com/jfmainville/revhunk/internal/harness/opencode"
	"github.com/jfmainville/revhunk/internal/provider/git"
	"github.com/jfmainville/revhunk/internal/provider/github"
	"github.com/jfmainville/revhunk/internal/review"
	"github.com/jfmainville/revhunk/internal/store"
	"github.com/jfmainville/revhunk/internal/tui"
	"github.com/jfmainville/revhunk/internal/upgrade"
)

var version = "dev"

const usage = `Usage: revhunk [-base <branch>] [-cleanup] [-version] [command]

Reviews the commits on the current git branch against its base branch.

Commands:
  tui                  Launch the terminal review interface (default)
  upgrade              Replace this binary with the latest GitHub release

Flags:
  -base     Branch to compare against (default: config base, else origin's default branch, else main)
  -cleanup  Delete .git/revhunk.json, every saved comment and viewed file, then exit
  -leader   Key that starts leader sequences, such as <leader> e for the explorer (default: config leader, else space)
  -version  Print the version, then exit
`

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "revhunk:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	flags := flag.NewFlagSet("revhunk", flag.ContinueOnError)
	flags.Usage = func() { fmt.Fprint(flags.Output(), usage) }
	base := flags.String("base", "", "")
	cleanup := flags.Bool("cleanup", false, "")
	leader := flags.String("leader", "", "")
	showVersion := flags.Bool("version", false, "")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if *showVersion {
		fmt.Println("revhunk", version)
		return nil
	}
	if *cleanup {
		ctx := context.Background()
		root, err := git.Root(ctx, ".")
		if err != nil {
			return fmt.Errorf("run revhunk inside a git repository: %w", err)
		}
		path, err := git.StatePath(ctx, root)
		if err != nil {
			return err
		}
		if err := os.Remove(path); errors.Is(err, fs.ErrNotExist) {
			fmt.Println("nothing to clean up, no", path)
			return nil
		} else if err != nil {
			return err
		}
		fmt.Println("removed", path)
		return nil
	}
	command := "tui"
	if flags.NArg() > 0 {
		command = flags.Arg(0)
	}
	switch command {
	case "tui":
		cfg, path, err := loadConfig()
		if err != nil {
			return err
		}
		model, err := setup(context.Background(), ".", pick(*base, cfg.Base))
		if err != nil {
			return err
		}
		model, err = model.WithLeader(pick(*leader, cfg.Leader)).WithKeys(cfg.Keys)
		if err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		model, err = model.WithTheme(cfg.Theme)
		if err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		model = model.WithAgent(cfg.Agent, func(name string) error { return config.SetAgent(path, name) })
		responsive, mouse := tui.WithResponsiveMouse(model)
		_, err = tea.NewProgram(responsive, mouse).Run()
		return err
	case "reply":
		if flags.NArg() < 3 {
			return errors.New("usage: revhunk reply <id> <text>")
		}
		cfg, _, err := loadConfig()
		if err != nil {
			return err
		}
		ctx := context.Background()
		svc, _, _, _, err := service(ctx, ".", pick(*base, cfg.Base))
		if err != nil {
			return err
		}
		if err := svc.Reply(ctx, flags.Arg(1), strings.Join(flags.Args()[2:], " ")); err != nil {
			return err
		}
		fmt.Println("replied to", flags.Arg(1))
		return nil
	case "upgrade":
		exe, err := os.Executable()
		if err != nil {
			return err
		}
		exe, err = filepath.EvalSymlinks(exe)
		if err != nil {
			return err
		}
		up := upgrade.Updater{
			HTTP:        &http.Client{Timeout: 5 * time.Minute},
			APIURL:      "https://api.github.com/repos/jfmainville/revhunk",
			DownloadURL: "https://github.com/jfmainville/revhunk",
		}
		return up.Run(context.Background(), exe, version, os.Stdout)
	case "help":
		fmt.Print(usage)
		return nil
	default:
		fmt.Fprint(os.Stderr, usage)
		return fmt.Errorf("unknown command %q", command)
	}
}

func loadConfig() (config.Config, string, error) {
	path, err := config.Path()
	if err != nil {
		return config.Config{}, "", err
	}
	cfg, err := config.Load(path)
	return cfg, path, err
}

func pick(flag, fromConfig string) string {
	if flag != "" {
		return flag
	}
	return fromConfig
}

func setup(ctx context.Context, dir, base string) (tui.Model, error) {
	return setupRef(ctx, dir, base, "", "")
}

func setupRef(ctx context.Context, dir, base, ref, owner string) (tui.Model, error) {
	svc, st, root, base, err := service(ctx, dir, base)
	if err != nil {
		return tui.Model{}, err
	}
	if owner != "" && owner != root {
		if !filepath.IsAbs(owner) || filepath.Clean(owner) != owner {
			return tui.Model{}, errors.New("invalid session worktree path")
		}
		svc = svc.WithStore(store.Worktree(st, owner))
	}
	if ref != "" {
		ref, err = git.ResolveReference(ctx, root, ref)
		if err != nil {
			return tui.Model{}, err
		}
		branch := strings.TrimPrefix(ref, "refs/heads/")
		trees, err := git.Worktrees(ctx, root)
		if err != nil {
			return tui.Model{}, err
		}
		scope := root
		if owner != "" {
			scope = owner
		}
		if strings.HasPrefix(ref, "refs/heads/") && len(trees) > 0 && trees[0].Directory != scope {
			occupied := false
			for _, tree := range trees {
				if tree.Branch == branch && tree.Directory != scope {
					occupied = true
				}
			}
			if !occupied {
				if err := st.MigrateWorktree(scope, branch); err != nil {
					return tui.Model{}, err
				}
			}
		}
		svc = svc.Historical(git.Source{Dir: root, Base: base, Target: ref, Live: true}, branch)
	}
	checkout := func(ctx context.Context, pr review.PullRequest) error { return git.CheckoutPullRequest(ctx, root, pr) }
	branches := func(ctx context.Context) ([]string, error) { return git.DiffBranches(ctx, root) }
	trees := func(ctx context.Context) ([]string, error) {
		worktrees, err := git.Worktrees(ctx, root)
		if err != nil {
			return nil, err
		}
		var paths []string
		for _, tree := range worktrees {
			if !tree.Bare && !tree.Prunable {
				paths = append(paths, tree.Directory)
			}
		}
		return paths, nil
	}
	open := func(ctx context.Context, dir, owner, ref string) (tui.Model, error) {
		paths, err := trees(ctx)
		if err != nil {
			return tui.Model{}, err
		}
		if !slices.Contains(paths, dir) {
			return tui.Model{}, errors.New("the selected worktree is no longer available")
		}
		return setupRef(ctx, dir, base, ref, owner)
	}
	connect := func(ctx context.Context) (harness.Client, error) { return opencode.Connect(ctx) }
	diff := func(ctx context.Context, dir, base, ref string, live bool) ([]review.File, error) {
		return (git.Source{Dir: dir, Base: base, Target: ref, Live: live}).Files(ctx, "")
	}
	client := github.Client{Dir: root, Head: strings.TrimPrefix(ref, "refs/heads/")}
	model := tui.New(svc, root, base)
	if ref != "" {
		model = model.WithReviewTab()
	}
	return model.WithHost(client, pullRequestReview(client, st)).WithCheckout(checkout).WithDiffBranches(branches).WithRepo(git.Repo(ctx, root)).WithHarness(connect, trees, git.CreateWorktree, git.Reference, git.ResolveReference, open, diff, agent.New), nil
}

func pullRequestReview(client github.Client, st review.Store) func(review.PullRequest) *review.Service {
	return func(pr review.PullRequest) *review.Service {
		source := github.Source{Client: client, Repo: pr.Repo, Number: pr.Number}
		comments := github.Review{Store: st, Client: client, Repo: pr.Repo, Number: pr.Number}
		return review.NewService(source, comments, nil, fmt.Sprintf("%s#%d", pr.Repo, pr.Number))
	}
}

func service(ctx context.Context, dir, base string) (*review.Service, *store.JSON, string, string, error) {
	root, err := git.Root(ctx, dir)
	if err != nil {
		return nil, nil, "", "", fmt.Errorf("run revhunk inside a git repository: %w", err)
	}
	branch, err := git.Branch(ctx, root)
	if err != nil {
		return nil, nil, "", "", err
	}
	if base == "" {
		base = git.DefaultBase(ctx, root)
	}
	statePath, err := git.StatePath(ctx, root)
	if err != nil {
		return nil, nil, "", "", err
	}
	st, err := store.Open(statePath)
	if err != nil {
		return nil, nil, "", "", err
	}
	branches, err := git.Branches(ctx, root)
	if err != nil {
		return nil, nil, "", "", err
	}
	err = st.KeepBranches(func(b string) bool {
		return b == branch || b == "HEAD" || store.IsWorktreeBranch(b) || slices.Contains(branches, b) || strings.Contains(b, "#")
	})
	if err != nil {
		return nil, nil, "", "", err
	}
	trees, err := git.Worktrees(ctx, root)
	if err != nil {
		return nil, nil, "", "", err
	}
	var reviewStore review.Store = st
	if len(trees) > 0 && trees[0].Directory != root {
		if branch != "HEAD" {
			count := 0
			for _, tree := range trees {
				if tree.Branch == branch {
					count++
				}
			}
			if count == 1 {
				if err := st.MigrateWorktree(root, branch); err != nil {
					return nil, nil, "", "", err
				}
			}
		}
		reviewStore = store.Worktree(st, root)
	}
	svc := review.NewService(git.Source{Dir: root, Base: base}, reviewStore, agent.New(root), branch)
	svc.ReplyCommand, _ = os.Executable()
	svc.CurrentBranch = func(ctx context.Context) (string, error) { return git.Branch(ctx, root) }
	svc.Exists = func(path string) bool {
		_, err := os.Lstat(filepath.Join(root, path))
		return err == nil
	}
	return svc, st, root, base, nil
}
