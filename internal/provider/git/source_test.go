package git

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jfmainville/revhunk/internal/review"
)

func TestSourceWithBase(t *testing.T) {
	source := Source{Dir: "/repo", Base: "main"}
	changed, ok := source.WithBase("release").(Source)
	if !ok || changed.Dir != source.Dir || changed.Base != "release" || source.Base != "main" {
		t.Fatalf("WithBase should return a copy with the new base, source=%+v changed=%+v", source, changed)
	}
}

func repo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("GIT_AUTHOR_NAME", "t")
	t.Setenv("GIT_AUTHOR_EMAIL", "t@example.com")
	t.Setenv("GIT_COMMITTER_NAME", "t")
	t.Setenv("GIT_COMMITTER_EMAIL", "t@example.com")
	git(t, dir, "init", "-q", "-b", "main")
	write(t, dir, "keep.go", "package keep\n\nfunc A() {}\n")
	write(t, dir, "old.txt", "bye\n")
	write(t, dir, "move.txt", "same content\nacross rename\n")
	commit(t, dir, "base")
	git(t, dir, "checkout", "-q", "-b", "feature")
	return dir
}

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func write(t *testing.T, dir, path, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, path), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func commit(t *testing.T, dir, msg string) string {
	t.Helper()
	git(t, dir, "add", "-A")
	git(t, dir, "commit", "-q", "-m", msg)
	return git(t, dir, "rev-parse", "HEAD")
}

func byPath(files []review.File) map[string]review.File {
	m := map[string]review.File{}
	for _, f := range files {
		m[f.Path] = f
	}
	return m
}

func TestWorktrees(t *testing.T) {
	dir := repo(t)
	linked := filepath.Join(t.TempDir(), "another worktree")
	detached := filepath.Join(t.TempDir(), "detached\nworktree")
	git(t, dir, "worktree", "add", "-q", "-b", "other", linked)
	git(t, dir, "worktree", "add", "-q", "--detach", detached, "HEAD")
	git(t, dir, "worktree", "lock", "--reason", "in use", linked)
	worktrees, err := Worktrees(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(worktrees) != 3 {
		t.Fatalf("worktrees = %+v", worktrees)
	}
	byDir := map[string]Worktree{}
	for _, tree := range worktrees {
		byDir[tree.Directory] = tree
	}
	if tree := byDir[dir]; tree.Branch != "feature" || tree.Detached {
		t.Fatalf("main worktree = %+v", tree)
	}
	if tree := byDir[linked]; tree.Branch != "other" || !tree.Locked {
		t.Fatalf("linked worktree = %+v", tree)
	}
	if tree := byDir[detached]; !tree.Detached || tree.Branch != "" {
		t.Fatalf("detached worktree = %+v", tree)
	}
	if _, err := Worktrees(context.Background(), t.TempDir()); err == nil {
		t.Fatal("expected an error outside a repository")
	}
}

func TestCreateWorktree(t *testing.T) {
	dir := repo(t)
	ctx := context.Background()
	path, err := CreateWorktree(ctx, dir, "agent/example")
	if err != nil {
		t.Fatal(err)
	}
	if path != filepath.Join(dir+"-worktrees", "agent", "example") {
		t.Fatalf("worktree path = %q", path)
	}
	if branch, err := Branch(ctx, path); err != nil || branch != "agent/example" {
		t.Fatalf("worktree branch = %q, %v", branch, err)
	}
	if branch, err := Branch(ctx, dir); err != nil || branch != "feature" {
		t.Fatalf("original branch changed = %q, %v", branch, err)
	}
	if err := os.WriteFile(filepath.Join(path, "keep.txt"), []byte("user data"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := CreateWorktree(ctx, dir, "agent/example"); err == nil {
		t.Fatal("allowed replacing an existing worktree")
	}
	if _, err := os.Stat(filepath.Join(path, "keep.txt")); err != nil {
		t.Fatal("existing worktree data was changed")
	}
	for _, name := range []string{"", "../bad", "-bad", "white space"} {
		if _, err := CreateWorktree(ctx, dir, name); err == nil {
			t.Errorf("accepted invalid branch %q", name)
		}
	}
}

func TestSessionReferenceAndHistoricalDiff(t *testing.T) {
	dir := repo(t)
	ctx := context.Background()
	write(t, dir, "keep.go", "package keep\n\nfunc Feature() {}\n")
	feature := commit(t, dir, "feature change")
	ref, err := Reference(ctx, dir)
	if err != nil || ref != "refs/heads/feature" {
		t.Fatalf("reference = %q, %v", ref, err)
	}
	if got, err := ResolveReference(ctx, dir, "feature"); err != nil || got != ref {
		t.Fatalf("resolve feature = %q, %v", got, err)
	}
	if got, err := ResolveReference(ctx, dir, feature); err != nil || got != feature {
		t.Fatalf("resolve commit = %q, %v", got, err)
	}
	for _, bad := range []string{"", "missing", "--help", "feature..other"} {
		if _, err := ResolveReference(ctx, dir, bad); err == nil {
			t.Errorf("accepted invalid reference %q", bad)
		}
	}
	source := Source{Dir: dir, Base: "main", Target: ref, Live: true}
	write(t, dir, "work.txt", "uncommitted on feature\n")
	files, err := source.UncommittedFiles(ctx)
	if err != nil || len(files) != 1 || files[0].Path != "work.txt" {
		t.Fatalf("live files = %+v, %v", files, err)
	}
	git(t, dir, "checkout", "-q", "-b", "other", "main")
	write(t, dir, "keep.go", "package keep\n\nfunc Other() {}\n")
	files, err = source.Files(ctx, "")
	if err != nil || len(files) != 1 || !strings.Contains(files[0].Patch, "Feature") || strings.Contains(files[0].Patch, "Other") {
		t.Fatalf("historical files = %+v, %v", files, err)
	}
	if files, err = source.UncommittedFiles(ctx); err != nil || len(files) != 0 {
		t.Fatalf("historical uncommitted files = %+v, %v", files, err)
	}
	commits, err := source.Commits(ctx)
	if err != nil || len(commits) != 1 || commits[0].SHA != feature {
		t.Fatalf("historical commits = %+v, %v", commits, err)
	}
	if branch, err := Branch(ctx, dir); err != nil || branch != "other" {
		t.Fatalf("historical review changed the working branch: %q, %v", branch, err)
	}
}

func TestCommitsListsBranchCommitsNewestFirst(t *testing.T) {
	dir := repo(t)
	write(t, dir, "keep.go", "package keep\n\nfunc A() { _ = 1 }\n")
	first := commit(t, dir, "change keep")
	write(t, dir, "new file.go", "package keep\n")
	second := commit(t, dir, "add new: file")

	commits, err := Source{Dir: dir, Base: "main"}.Commits(context.Background())

	if err != nil {
		t.Fatal(err)
	}
	if len(commits) != 2 || commits[0].SHA != second || commits[1].SHA != first {
		t.Fatalf("commits = %+v", commits)
	}
	if commits[0].Subject != "add new: file" {
		t.Fatalf("subject = %q", commits[1].Subject)
	}
}

func TestCommitsIsEmptyWithoutBranchCommits(t *testing.T) {
	commits, err := Source{Dir: repo(t), Base: "main"}.Commits(context.Background())
	if err != nil || len(commits) != 0 {
		t.Fatalf("Commits = %v, %v", commits, err)
	}
}

func TestFilesCoversWholeBranchWithStatuses(t *testing.T) {
	dir := repo(t)
	write(t, dir, "keep.go", "package keep\n\nfunc A() { _ = 1 }\n")
	commit(t, dir, "change keep")
	write(t, dir, "new file.go", "package keep\n")
	if err := os.Remove(filepath.Join(dir, "old.txt")); err != nil {
		t.Fatal(err)
	}
	git(t, dir, "mv", "move.txt", "moved.txt")
	commit(t, dir, "add, remove, rename")

	files, err := Source{Dir: dir, Base: "main"}.Files(context.Background(), "")

	if err != nil {
		t.Fatal(err)
	}
	got := byPath(files)
	if len(files) != 4 {
		t.Fatalf("files = %+v", files)
	}
	keep := got["keep.go"]
	if keep.Status != review.StatusModified || keep.Additions != 1 || keep.Deletions != 1 || !strings.HasPrefix(keep.Patch, "@@ -1,3 +1,3 @@") {
		t.Fatalf("keep.go = %+v", keep)
	}
	if got["new file.go"].Status != review.StatusAdded || got["new file.go"].Additions != 1 {
		t.Fatalf("new file.go = %+v", got["new file.go"])
	}
	if got["old.txt"].Status != review.StatusRemoved || got["old.txt"].Deletions != 1 {
		t.Fatalf("old.txt = %+v", got["old.txt"])
	}
	if got["moved.txt"].Status != review.StatusRenamed || got["moved.txt"].Patch != "" {
		t.Fatalf("moved.txt = %+v", got["moved.txt"])
	}
}

func TestFilesForOneCommitOnlyShowsThatCommit(t *testing.T) {
	dir := repo(t)
	write(t, dir, "keep.go", "package keep\n\nfunc A() { _ = 1 }\n")
	first := commit(t, dir, "change keep")
	write(t, dir, "b.go", "package b\n")
	commit(t, dir, "add b")

	files, err := Source{Dir: dir, Base: "main"}.Files(context.Background(), first)

	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 1 || files[0].Path != "keep.go" {
		t.Fatalf("files = %+v", files)
	}
}

func TestErrorsIncludeGitMessage(t *testing.T) {
	src := Source{Dir: repo(t), Base: "nope"}
	if _, err := src.Commits(context.Background()); err == nil || !strings.Contains(err.Error(), "nope") {
		t.Fatalf("Commits error = %v", err)
	}
	if _, err := src.Files(context.Background(), ""); err == nil || !strings.Contains(err.Error(), "nope") {
		t.Fatalf("Files error = %v", err)
	}
	if _, err := (Source{Dir: filepath.Join(t.TempDir(), "missing")}).Files(context.Background(), ""); err == nil {
		t.Fatal("expected an error outside a repository")
	}
}

func TestRepoReadsOriginName(t *testing.T) {
	dir := repo(t)
	git(t, dir, "remote", "add", "origin", "git@github.com:acme/revhunk.git")
	if got := Repo(context.Background(), dir); got != "acme/revhunk" {
		t.Fatalf("Repo() = %q, want acme/revhunk", got)
	}
}

func TestRepoIsEmptyWithoutOrigin(t *testing.T) {
	if got := Repo(context.Background(), repo(t)); got != "" {
		t.Fatalf("Repo() = %q, want empty without origin", got)
	}
}

func TestRunReportsMissingGitBinary(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	if _, err := run(context.Background(), ".", "status"); err == nil || !strings.Contains(err.Error(), "git status") {
		t.Fatalf("error = %v", err)
	}
}

func TestParseDiffHandlesBinaryAndEmptyOutput(t *testing.T) {
	if files := parseDiff(""); len(files) != 0 {
		t.Fatalf("empty diff produced %+v", files)
	}
	files := parseDiff("diff --git a/img.png b/img.png\nindex 1..2 100644\nBinary files a/img.png and b/img.png differ\n")
	if len(files) != 1 || files[0].Path != "img.png" || files[0].Patch != "" || files[0].Status != review.StatusModified {
		t.Fatalf("binary diff = %+v", files)
	}
}

func TestBranchDefaultBaseAndStatePath(t *testing.T) {
	ctx := context.Background()
	dir := repo(t)

	if b, err := Branch(ctx, dir); err != nil || b != "feature" {
		t.Fatalf("Branch = %q, %v", b, err)
	}
	if root, err := Root(ctx, dir); err != nil || root != dir {
		t.Fatalf("Root = %q, %v", root, err)
	}
	if base := DefaultBase(ctx, dir); base != "main" {
		t.Fatalf("DefaultBase without origin = %q", base)
	}
	git(t, dir, "update-ref", "refs/remotes/origin/main", "main")
	git(t, dir, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
	if base := DefaultBase(ctx, dir); base != "origin/main" {
		t.Fatalf("DefaultBase with origin = %q", base)
	}
	path, err := StatePath(ctx, dir)
	if err != nil || path != filepath.Join(dir, ".git", "revhunk.json") {
		t.Fatalf("StatePath = %q, %v", path, err)
	}
	if _, err := StatePath(ctx, t.TempDir()); err == nil {
		t.Fatal("StatePath outside a repository should fail")
	}
}

func TestFilesIncludesUncommittedAndUntrackedChanges(t *testing.T) {
	dir := repo(t)
	write(t, dir, "keep.go", "package keep\n\nfunc A() { _ = 1 }\n")
	commit(t, dir, "change keep")
	write(t, dir, "keep.go", "package keep\n\nfunc A() { _ = 2 }\n")
	write(t, dir, "old.txt", "staged\n")
	git(t, dir, "add", "old.txt")
	write(t, dir, "new file.go", "package keep\nvar X = 1\n")
	write(t, dir, "empty.txt", "")
	write(t, dir, "blob.bin", "a\x00b")
	write(t, dir, ".gitignore", "*.log\n")
	write(t, dir, "debug.log", "ignored\n")

	files, err := Source{Dir: dir, Base: "main"}.Files(context.Background(), "")

	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, f := range files {
		paths = append(paths, f.Path)
	}
	if want := []string{".gitignore", "blob.bin", "empty.txt", "keep.go", "new file.go", "old.txt"}; strings.Join(paths, ",") != strings.Join(want, ",") {
		t.Fatalf("paths = %q, want %q", paths, want)
	}
	got := byPath(files)
	if !strings.Contains(got["keep.go"].Patch, "+func A() { _ = 2 }") {
		t.Fatalf("unstaged change missing: %q", got["keep.go"].Patch)
	}
	if !strings.Contains(got["old.txt"].Patch, "+staged") {
		t.Fatalf("staged change missing: %q", got["old.txt"].Patch)
	}
	added := got["new file.go"]
	if added.Status != review.StatusAdded || added.Additions != 2 || added.Patch != "@@ -0,0 +1,2 @@\n+package keep\n+var X = 1" {
		t.Fatalf("untracked file = %+v", added)
	}
	if got["blob.bin"].Patch != "" || got["empty.txt"].Patch != "" || got["empty.txt"].Status != review.StatusAdded {
		t.Fatalf("binary or empty untracked files = %+v %+v", got["blob.bin"], got["empty.txt"])
	}
	if lines := review.ParseLines(added.Patch); len(lines) != 3 || lines[2].New != 2 {
		t.Fatalf("untracked patch does not parse: %+v", lines)
	}
}

func TestUncommittedFilesExcludesCommittedBranchChanges(t *testing.T) {
	dir := repo(t)
	write(t, dir, "keep.go", "package keep\n\nfunc A() { _ = 1 }\n")
	commit(t, dir, "branch change")
	write(t, dir, "old.txt", "staged\n")
	git(t, dir, "add", "old.txt")
	write(t, dir, "keep.go", "package keep\n\nfunc A() { _ = 2 }\n")
	write(t, dir, "new.txt", "untracked\n")

	files, err := (Source{Dir: dir, Base: "main"}).UncommittedFiles(context.Background())

	if err != nil {
		t.Fatal(err)
	}
	got := byPath(files)
	if len(got) != 3 || !strings.Contains(got["old.txt"].Patch, "+staged") || !strings.Contains(got["keep.go"].Patch, "_ = 2") || got["new.txt"].Status != review.StatusAdded {
		t.Fatalf("uncommitted files = %+v", files)
	}
}

func TestNewFileSkipsUnreadableAndLargeFiles(t *testing.T) {
	dir := t.TempDir()
	if f := newFile(filepath.Join(dir, "missing"), "missing"); f.Patch != "" || f.Status != review.StatusAdded {
		t.Fatalf("missing file = %+v", f)
	}
	write(t, dir, "big.txt", strings.Repeat("x\n", maxUntrackedSize))
	if f := newFile(filepath.Join(dir, "big.txt"), "big.txt"); f.Patch != "" {
		t.Fatal("large file should have no patch")
	}
}

func TestFilesReportsListingErrors(t *testing.T) {
	dir := repo(t)
	if err := os.WriteFile(filepath.Join(dir, ".git", "index"), []byte("corrupt"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := (Source{Dir: dir, Base: "main"}).Files(context.Background(), ""); err == nil {
		t.Fatal("expected an error with a corrupt index")
	}
}

func TestParseDiffIgnoresDiffHeadersInsidePatchLines(t *testing.T) {
	out := "diff --git a/x_test.go b/x_test.go\nindex 1..2 100644\n--- a/x_test.go\n+++ b/x_test.go\n@@ -1 +1,2 @@\n package x\n+var s = \"diff --git a/img.png b/img.png\"\n"
	files := parseDiff(out)
	if len(files) != 1 || files[0].Path != "x_test.go" || files[0].Additions != 1 {
		t.Fatalf("files = %+v", files)
	}
}

func TestDiffBranchesIncludesLocalAndRemoteBranches(t *testing.T) {
	ctx := context.Background()
	dir := repo(t)
	remote := t.TempDir()
	git(t, remote, "init", "-q", "--bare")
	git(t, dir, "remote", "add", "origin", remote)
	git(t, dir, "push", "-q", "-u", "origin", "main", "feature")
	git(t, dir, "branch", "local")
	git(t, dir, "push", "-q", "origin", "main:refs/heads/remote-only")
	git(t, dir, "fetch", "-q", "origin")
	git(t, dir, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
	git(t, dir, "push", "-q", "origin", "--delete", "feature")

	got, err := DiffBranches(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"feature", "local", "main", "origin/main", "origin/remote-only"} {
		if !slices.Contains(got, want) {
			t.Fatalf("DiffBranches = %q, missing %q", got, want)
		}
	}
	if slices.Contains(got, "origin/HEAD") {
		t.Fatalf("DiffBranches should exclude the symbolic remote HEAD, got %q", got)
	}
	write(t, dir, "new.txt", "new change\n")
	commit(t, dir, "new change")
	source := Source{Dir: dir, Base: "origin/remote-only"}
	commits, err := source.Commits(ctx)
	if err != nil || len(commits) != 1 || commits[0].Subject != "new change" {
		t.Fatalf("remote-only diff base commits = %+v, %v", commits, err)
	}
	files, err := source.Files(ctx, "")
	if err != nil || len(files) != 1 || files[0].Path != "new.txt" {
		t.Fatalf("remote-only diff base files = %+v, %v", files, err)
	}
	if _, err := DiffBranches(ctx, t.TempDir()); err == nil {
		t.Fatal("DiffBranches outside a repository should fail")
	}
}

func TestBranchesSkipsBranchesWhoseUpstreamIsGone(t *testing.T) {
	ctx := context.Background()
	dir := repo(t)
	remote := t.TempDir()
	git(t, remote, "init", "-q", "--bare")
	git(t, dir, "remote", "add", "origin", remote)
	git(t, dir, "push", "-q", "-u", "origin", "main", "feature")
	git(t, dir, "branch", "local")
	git(t, dir, "push", "-q", "origin", "--delete", "feature")

	got, err := Branches(ctx, dir)
	if err != nil || strings.Join(got, ",") != "local,main" {
		t.Fatalf("Branches = %q, %v", got, err)
	}
	if _, err := Branches(ctx, t.TempDir()); err == nil {
		t.Fatal("Branches outside a repository should fail")
	}
}

func TestCommitsReadsAuthorDateAndBody(t *testing.T) {
	dir := repo(t)
	write(t, dir, "keep.go", "package keep\n\nfunc A() { _ = 1 }\n")
	commit(t, dir, "change keep\n\nfirst line\n\nsecond line")
	write(t, dir, "new.go", "package keep\n")
	commit(t, dir, "add new")

	commits, err := Source{Dir: dir, Base: "main"}.Commits(context.Background())

	if err != nil {
		t.Fatal(err)
	}
	if len(commits) != 2 {
		t.Fatalf("commits = %+v", commits)
	}
	latest := commits[0]
	if latest.Subject != "add new" || latest.Body != "" || latest.Author != "t" {
		t.Fatalf("latest commit = %+v", latest)
	}
	first := commits[1]
	if first.Subject != "change keep" || first.Body != "first line\n\nsecond line" || first.Author != "t" {
		t.Fatalf("first commit = %+v", first)
	}
	if first.Date.IsZero() || first.Date.After(time.Now()) {
		t.Fatalf("date = %v", first.Date)
	}
}
