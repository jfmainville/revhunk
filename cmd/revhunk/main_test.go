package main

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/jfmainville/revhunk/internal/provider/git"
	"github.com/jfmainville/revhunk/internal/provider/github"
	"github.com/jfmainville/revhunk/internal/review"
	"github.com/jfmainville/revhunk/internal/store"
	"github.com/jfmainville/revhunk/internal/tui"
)

func TestUsageHidesAgentCommands(t *testing.T) {
	if strings.Contains(usage, "reply") || !strings.Contains(usage, "tui") || !strings.Contains(usage, "-cleanup") || !strings.Contains(usage, "-version") {
		t.Fatalf("usage should list tui and hide reply:\n%s", usage)
	}
}

func TestRunHelpSucceeds(t *testing.T) {
	for _, arg := range []string{"help", "-h", "--help"} {
		if err := run([]string{arg}); err != nil {
			t.Errorf("run(%q) = %v, want nil", arg, err)
		}
	}
}

func TestRunRejectsUnknownCommandAndBadFlags(t *testing.T) {
	if err := run([]string{"serve"}); err == nil {
		t.Fatal("expected an error for an unknown command")
	}
	if err := run([]string{"-base"}); err == nil {
		t.Fatal("expected an error for a flag without a value")
	}
}

func TestRunTUIFailsOutsideGitRepository(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Chdir(t.TempDir())
	if err := run(nil); err == nil || !strings.Contains(err.Error(), "git repository") {
		t.Fatalf("error = %v", err)
	}
}

func TestRunReportsInvalidConfig(t *testing.T) {
	for name, content := range map[string]string{
		"invalid setting":     "leader = \"\"\n",
		"unknown key binding": "[keys]\nnope = [\"x\"]\n",
	} {
		t.Run(name, func(t *testing.T) {
			xdg := t.TempDir()
			t.Setenv("XDG_CONFIG_HOME", xdg)
			if err := os.Mkdir(filepath.Join(xdg, "revhunk"), 0o755); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(xdg, "revhunk", "config.toml")
			if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}
			t.Chdir(gitRepo(t))
			if err := run(nil); err == nil || !strings.Contains(err.Error(), path) {
				t.Fatalf("error = %v, want it to name %s", err, path)
			}
		})
	}
}

func TestPickPrefersFlagOverConfig(t *testing.T) {
	if got := pick("flag", "config"); got != "flag" {
		t.Errorf("pick(flag set) = %q, want flag", got)
	}
	if got := pick("", "config"); got != "config" {
		t.Errorf("pick(flag empty) = %q, want config", got)
	}
}

func gitRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-q", "--allow-empty", "-m", "base"}, {"checkout", "-q", "-b", "feature"}} {
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	return dir
}

func TestSetupWiresBranchAndBase(t *testing.T) {
	dir := gitRepo(t)
	for base, want := range map[string]string{"": "vs main", "develop": "vs develop"} {
		model, err := setup(context.Background(), dir, base)
		if err != nil {
			t.Fatal(err)
		}
		model = model.WithReviewTab()
		updated, _ := model.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
		out := ansi.Strip(updated.View().Content)
		if !strings.Contains(out, want) || !strings.Contains(out, " feature") || strings.Contains(out, "…feature") || strings.Contains(out, filepath.Base(dir)+" ·") {
			t.Fatalf("base %q: view missing %q, the branch in the status bar, or shows the branch in the diff title or the repo name:\n%s", base, want, out)
		}
	}
}

func TestSetupRefReviewsTheSessionBranchWithoutCheckout(t *testing.T) {
	dir := gitRepo(t)
	runGit := func(args ...string) {
		t.Helper()
		out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "feature.txt"), []byte("feature content\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit("add", "feature.txt")
	runGit("-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-q", "-m", "feature")
	runGit("checkout", "-q", "-b", "other", "main")
	if err := os.WriteFile(filepath.Join(dir, "other.txt"), []byte("other work\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	model, err := setupRef(context.Background(), dir, "main", "refs/heads/feature", "")
	if err != nil {
		t.Fatal(err)
	}
	updated, _ := model.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	model = updated.(tui.Model)
	updated, _ = model.Update(model.Init()())
	model = updated.(tui.Model)
	out := ansi.Strip(model.View().Content)
	if !strings.Contains(out, "feature.txt") || !strings.Contains(out, "feature content") || strings.Contains(out, "other.txt") {
		t.Fatalf("historical review shows the wrong worktree:\n%s", out)
	}
	branch, err := git.Branch(context.Background(), dir)
	if err != nil || branch != "other" {
		t.Fatalf("worktree was changed: %q, %v", branch, err)
	}
	if _, err := setupRef(context.Background(), dir, "main", "refs/heads/missing", ""); err == nil {
		t.Fatal("accepted a missing branch")
	}
}

func TestServicePreservesLegacyLinkedWorktreeComments(t *testing.T) {
	ctx := context.Background()
	dir := gitRepo(t)
	linked := filepath.Join(t.TempDir(), "linked")
	if out, err := exec.Command("git", "-C", dir, "worktree", "add", "-q", "-b", "other", linked).CombinedOutput(); err != nil {
		t.Fatalf("create worktree: %v: %s", err, out)
	}
	path, err := git.StatePath(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	state, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := state.AddComment(ctx, "other", review.Comment{Body: "existing review"}); err != nil {
		t.Fatal(err)
	}
	svc, _, _, _, err := service(ctx, linked, "main")
	if err != nil {
		t.Fatal(err)
	}
	comments, err := svc.Comments(ctx)
	if err != nil || len(comments) != 1 || comments[0].Body != "existing review" {
		t.Fatalf("linked comments = %+v, %v", comments, err)
	}
	if err := svc.DeleteComment(ctx, comments[0].ID); err != nil {
		t.Fatal(err)
	}
	svc, _, _, _, err = service(ctx, linked, "main")
	if err != nil {
		t.Fatal(err)
	}
	comments, err = svc.Comments(ctx)
	if err != nil || len(comments) != 0 {
		t.Fatal("deleted comment was reimported")
	}
}

func TestServicesIsolateDetachedWorktrees(t *testing.T) {
	ctx := context.Background()
	dir := gitRepo(t)
	one, two := filepath.Join(t.TempDir(), "one"), filepath.Join(t.TempDir(), "two")
	for _, tree := range []string{one, two} {
		out, err := exec.Command("git", "-C", dir, "worktree", "add", "-q", "--detach", tree, "HEAD").CombinedOutput()
		if err != nil {
			t.Fatalf("create worktree: %v: %s", err, out)
		}
	}
	first, _, _, _, err := service(ctx, one, "main")
	if err != nil {
		t.Fatal(err)
	}
	if err := first.AddComment(ctx, review.Comment{Body: "only in first"}); err != nil {
		t.Fatal(err)
	}
	second, _, _, _, err := service(ctx, two, "main")
	if err != nil {
		t.Fatal(err)
	}
	if comments, err := second.Comments(ctx); err != nil || len(comments) != 0 {
		t.Fatalf("second worktree comments = %v, %v", comments, err)
	}
	if comments, err := first.Comments(ctx); err != nil || len(comments) != 1 || comments[0].Body != "only in first" {
		t.Fatalf("first worktree comments = %v, %v", comments, err)
	}
}

func TestServiceFollowsBranchCheckout(t *testing.T) {
	ctx := context.Background()
	dir := gitRepo(t)
	svc, _, _, _, err := service(ctx, dir, "")
	if err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("git", "-C", dir, "checkout", "-q", "-b", "other").CombinedOutput(); err != nil {
		t.Fatalf("checkout: %v\n%s", err, out)
	}
	if svc, err = svc.SyncBranch(ctx); err != nil || svc.Branch() != "other" {
		t.Fatalf("branch after checkout = %q, %v", svc.Branch(), err)
	}
}

func TestRunReplyAddsReplyToComment(t *testing.T) {
	ctx := context.Background()
	dir := gitRepo(t)
	t.Chdir(dir)
	svc, _, _, _, err := service(ctx, ".", "")
	if err != nil {
		t.Fatal(err)
	}
	if svc.ReplyCommand == "" {
		t.Fatal("reply command not set to the running binary")
	}
	if err := os.WriteFile(filepath.Join(dir, "here.txt"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if !svc.Exists("here.txt") || svc.Exists("gone.txt") {
		t.Fatal("Exists should check files in the repository root")
	}
	if err := svc.AddComment(ctx, review.Comment{Path: "a.go", Body: "why?"}); err != nil {
		t.Fatal(err)
	}
	comments, _ := svc.Comments(ctx)

	if err := run([]string{"reply", comments[0].ID, "Because", "it", "is", "faster."}); err != nil {
		t.Fatal(err)
	}

	comments, _ = svc.Comments(ctx)
	if !reflect.DeepEqual(comments[0].Replies, []string{"Because it is faster."}) {
		t.Fatalf("replies = %q", comments[0].Replies)
	}
	if err := run([]string{"reply", "only-id"}); err == nil || !strings.Contains(err.Error(), "usage") {
		t.Fatalf("missing text error = %v", err)
	}
	if err := run([]string{"reply", "nope", "x"}); err == nil || !strings.Contains(err.Error(), "no comment nope") {
		t.Fatalf("unknown id error = %v", err)
	}
	t.Chdir(t.TempDir())
	if err := run([]string{"reply", "id", "x"}); err == nil || !strings.Contains(err.Error(), "git repository") {
		t.Fatalf("outside repository error = %v", err)
	}
}

func TestPullRequestReviewReadsThePullRequestFromGitHub(t *testing.T) {
	var calls [][]string
	client := github.Client{Run: func(_ context.Context, args ...string) ([]byte, error) {
		calls = append(calls, args)
		return []byte(`[{"sha":"abc","commit":{"message":"fix"}}]`), nil
	}}
	svc := pullRequestReview(client, nil)(review.PullRequest{Repo: "o/r", Number: 7})
	if svc.Branch() != "o/r#7" {
		t.Fatalf("branch = %q", svc.Branch())
	}
	commits, err := svc.Commits(context.Background())
	if err != nil || len(commits) != 1 || commits[0].Subject != "fix" || calls[0][len(calls[0])-1] != "repos/o/r/pulls/7/commits?per_page=100" {
		t.Fatalf("commits = %+v, %v, calls = %q", commits, err, calls)
	}
}

func TestServiceDropsStateOfDeletedBranches(t *testing.T) {
	ctx := context.Background()
	dir := gitRepo(t)
	st, err := store.Open(filepath.Join(dir, ".git", "revhunk.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, branch := range []string{"feature", "main", "deleted", "o/r#7"} {
		if err := st.AddComment(ctx, branch, review.Comment{Path: "a.go", Body: "x"}); err != nil {
			t.Fatal(err)
		}
	}
	if out, err := exec.Command("git", "-C", dir, "checkout", "-q", "--detach").CombinedOutput(); err != nil {
		t.Fatalf("detach: %v\n%s", err, out)
	}
	if err := st.AddComment(ctx, "HEAD", review.Comment{Path: "a.go", Body: "x"}); err != nil {
		t.Fatal(err)
	}

	if _, _, _, _, err := service(ctx, dir, ""); err != nil {
		t.Fatal(err)
	}

	for branch, want := range map[string]int{"feature": 1, "main": 1, "HEAD": 1, "o/r#7": 1, "deleted": 0} {
		if comments, _ := st.Comments(ctx, branch); len(comments) != want {
			t.Errorf("%s has %d comments, want %d", branch, len(comments), want)
		}
	}
}

func TestRunCleanupRemovesTheStateFile(t *testing.T) {
	dir := gitRepo(t)
	t.Chdir(dir)
	path := filepath.Join(dir, ".git", "revhunk.json")
	if err := os.WriteFile(path, []byte(`{"Comments":{"feature":[{"Body":"x"}]}}`), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := run([]string{"-cleanup"}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("state file still there: %v", err)
	}
	if err := run([]string{"-cleanup"}); err != nil {
		t.Fatalf("cleanup without a state file = %v", err)
	}

	if err := os.Mkdir(path, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(path, "child"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"-cleanup"}); err == nil {
		t.Fatal("cleanup should report a state path it cannot remove")
	}

	t.Chdir(t.TempDir())
	if err := run([]string{"-cleanup"}); err == nil || !strings.Contains(err.Error(), "git repository") {
		t.Fatalf("outside repository error = %v", err)
	}
}

func TestRunVersionPrintsTheStampedVersion(t *testing.T) {
	orig := version
	t.Cleanup(func() { version = orig })
	t.Chdir(t.TempDir())
	for stamped, want := range map[string]string{"dev": "revhunk dev\n", "1.4.0": "revhunk 1.4.0\n"} {
		version = stamped
		for _, arg := range []string{"-version", "--version"} {
			out := stdout(t, func() error { return run([]string{arg}) })
			if out != want {
				t.Errorf("run(%q) with version %q printed %q, want %q", arg, stamped, out, want)
			}
		}
	}
}

func TestRunUpgradeRefusesDevelopmentBuildsBeforeDownloading(t *testing.T) {
	orig := version
	t.Cleanup(func() { version = orig })
	version = "dev"
	if err := run([]string{"upgrade"}); err == nil || !strings.Contains(err.Error(), "development builds") {
		t.Fatalf("error = %v, want a development build refusal", err)
	}
}

func stdout(t *testing.T, f func() error) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	orig := os.Stdout
	os.Stdout = w
	err = f()
	os.Stdout = orig
	w.Close()
	if err != nil {
		t.Fatal(err)
	}
	out, _ := io.ReadAll(r)
	return string(out)
}
