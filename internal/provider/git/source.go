package git

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/jfmainville/revhunk/internal/review"
)

type Source struct {
	Dir    string
	Base   string
	Target string
	Live   bool
}

func (s Source) WithBase(base string) review.Source {
	s.Base = base
	return s
}

func run(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir, "-c", "core.quotePath=false"}, args...)...)
	out, err := cmd.Output()
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) && len(exitErr.Stderr) > 0 {
			return "", fmt.Errorf("git %s: %s", args[0], bytes.TrimSpace(exitErr.Stderr))
		}
		return "", fmt.Errorf("git %s: %w", args[0], err)
	}
	return string(out), nil
}

func (s Source) Commits(ctx context.Context) ([]review.Commit, error) {
	target := s.Target
	if target == "" {
		target = "HEAD"
	}
	out, err := run(ctx, s.Dir, "log", "--format=%H%x1f%s%x1f%an%x1f%aI%x1f%b%x1e", s.Base+".."+target)
	if err != nil {
		return nil, err
	}
	var commits []review.Commit
	for record := range strings.SplitSeq(out, "\x1e") {
		fields := strings.SplitN(strings.TrimSpace(record), "\x1f", 5)
		if len(fields) != 5 {
			continue
		}
		date, err := time.Parse(time.RFC3339, fields[3])
		if err != nil {
			return nil, fmt.Errorf("parse date of commit %s: %w", fields[0], err)
		}
		commits = append(commits, review.Commit{SHA: fields[0], Subject: fields[1], Author: fields[2], Date: date, Body: strings.TrimSpace(fields[4])})
	}
	return commits, nil
}

func (s Source) Files(ctx context.Context, commit string) ([]review.File, error) {
	if commit != "" {
		out, err := run(ctx, s.Dir, "show", "--no-color", "--no-ext-diff", "-M", "--format=", commit)
		if err != nil {
			return nil, err
		}
		return parseDiff(out), nil
	}
	target := s.Target
	if target == "" {
		target = "HEAD"
	}
	base, err := run(ctx, s.Dir, "merge-base", s.Base, target)
	if err != nil {
		return nil, err
	}
	if s.Target != "" {
		if s.Live {
			ref, err := Reference(ctx, s.Dir)
			if err != nil {
				return nil, err
			}
			if ref == s.Target {
				return s.filesSince(ctx, strings.TrimSpace(base))
			}
		}
		out, err := run(ctx, s.Dir, "diff", "--no-color", "--no-ext-diff", "-M", strings.TrimSpace(base), target)
		if err != nil {
			return nil, err
		}
		return parseDiff(out), nil
	}
	return s.filesSince(ctx, strings.TrimSpace(base))
}

func (s Source) UncommittedFiles(ctx context.Context) ([]review.File, error) {
	if s.Target != "" {
		if !s.Live {
			return nil, nil
		}
		ref, err := Reference(ctx, s.Dir)
		if err != nil {
			return nil, err
		}
		if ref != s.Target {
			return nil, nil
		}
	}
	return s.filesSince(ctx, "HEAD")
}

func (s Source) filesSince(ctx context.Context, base string) ([]review.File, error) {
	out, err := run(ctx, s.Dir, "diff", "--no-color", "--no-ext-diff", "-M", base)
	if err != nil {
		return nil, err
	}
	files := parseDiff(out)
	untracked, err := run(ctx, s.Dir, "ls-files", "--others", "--exclude-standard", "-z")
	if err != nil {
		return nil, err
	}
	for path := range strings.SplitSeq(strings.TrimSuffix(untracked, "\x00"), "\x00") {
		if path != "" {
			files = append(files, newFile(filepath.Join(s.Dir, path), path))
		}
	}
	slices.SortFunc(files, func(a, b review.File) int { return strings.Compare(a.Path, b.Path) })
	return files, nil
}

const maxUntrackedSize = 1 << 20

func newFile(abs, path string) review.File {
	f := review.File{Path: path, Status: review.StatusAdded}
	data, err := os.ReadFile(abs)
	if err != nil || len(data) == 0 || len(data) > maxUntrackedSize || bytes.IndexByte(data, 0) >= 0 {
		return f
	}
	lines := strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
	f.Additions = len(lines)
	f.Patch = fmt.Sprintf("@@ -0,0 +1,%d @@\n+", len(lines)) + strings.Join(lines, "\n+")
	return f
}

func parseDiff(out string) []review.File {
	var files []review.File
	for _, chunk := range strings.Split("\n"+out, "\ndiff --git ")[1:] {
		header, patch, _ := strings.Cut(chunk, "\n@@")
		if patch != "" {
			patch = "@@" + strings.TrimSuffix(patch, "\n")
		}
		f := review.File{Status: review.StatusModified, Patch: patch}
		lines := strings.Split(header, "\n")
		if _, b, ok := strings.Cut(lines[0], " b/"); ok {
			f.Path = b
		}
		for _, line := range lines[1:] {
			line = strings.TrimSuffix(line, "\t")
			switch {
			case strings.HasPrefix(line, "new file mode"):
				f.Status = review.StatusAdded
			case strings.HasPrefix(line, "deleted file mode"):
				f.Status = review.StatusRemoved
			case strings.HasPrefix(line, "rename to "):
				f.Status = review.StatusRenamed
				f.Path = strings.TrimPrefix(line, "rename to ")
			case strings.HasPrefix(line, "+++ b/"):
				f.Path = strings.TrimPrefix(line, "+++ b/")
			case strings.HasPrefix(line, "--- a/") && f.Status == review.StatusRemoved:
				f.Path = strings.TrimPrefix(line, "--- a/")
			}
		}
		for line := range strings.SplitSeq(patch, "\n") {
			switch {
			case strings.HasPrefix(line, "+"):
				f.Additions++
			case strings.HasPrefix(line, "-"):
				f.Deletions++
			}
		}
		files = append(files, f)
	}
	return files
}

type Worktree struct {
	Directory string
	Branch    string
	Head      string
	Detached  bool
	Bare      bool
	Locked    bool
	Prunable  bool
}

func Worktrees(ctx context.Context, dir string) ([]Worktree, error) {
	out, err := run(ctx, dir, "worktree", "list", "--porcelain", "-z")
	if err != nil {
		return nil, err
	}
	var worktrees []Worktree
	var current Worktree
	for field := range strings.SplitSeq(out, "\x00") {
		if field == "" {
			if current.Directory != "" {
				worktrees = append(worktrees, current)
				current = Worktree{}
			}
			continue
		}
		name, value, _ := strings.Cut(field, " ")
		switch name {
		case "worktree":
			current.Directory = value
		case "branch":
			current.Branch = strings.TrimPrefix(value, "refs/heads/")
		case "HEAD":
			current.Head = value
		case "detached":
			current.Detached = true
		case "bare":
			current.Bare = true
		case "locked":
			current.Locked = true
		case "prunable":
			current.Prunable = true
		}
	}
	return worktrees, nil
}

func CreateWorktree(ctx context.Context, dir, branch string) (string, error) {
	if strings.TrimSpace(branch) != branch || branch == "" {
		return "", errors.New("enter a branch name")
	}
	if _, err := run(ctx, dir, "check-ref-format", "--branch", branch); err != nil {
		return "", fmt.Errorf("invalid branch %q: %w", branch, err)
	}
	root, err := Root(ctx, dir)
	if err != nil {
		return "", err
	}
	path := filepath.Join(root+"-worktrees", filepath.FromSlash(branch))
	if _, err := os.Lstat(path); err == nil {
		return "", fmt.Errorf("worktree path already exists: %s", path)
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", err
	}
	if _, err := run(ctx, root, "worktree", "add", "-b", branch, "--", path, "HEAD"); err != nil {
		return "", err
	}
	return path, nil
}

func Reference(ctx context.Context, dir string) (string, error) {
	out, err := run(ctx, dir, "symbolic-ref", "-q", "HEAD")
	if err == nil {
		return strings.TrimSpace(out), nil
	}
	out, err = run(ctx, dir, "rev-parse", "--verify", "HEAD")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(out), nil
}

func ResolveReference(ctx context.Context, dir, name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", errors.New("enter a branch name or commit ID")
	}
	ref := name
	isHash := len(name) == 40 || len(name) == 64
	for _, r := range name {
		if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f') {
			isHash = false
			break
		}
	}
	if !isHash {
		if !strings.HasPrefix(ref, "refs/heads/") {
			ref = "refs/heads/" + ref
		}
		if _, err := run(ctx, dir, "check-ref-format", ref); err != nil {
			return "", fmt.Errorf("invalid branch %q: %w", name, err)
		}
	}
	if _, err := run(ctx, dir, "rev-parse", "--verify", "--end-of-options", ref+"^{commit}"); err != nil {
		return "", fmt.Errorf("find branch or commit %q: %w", name, err)
	}
	return ref, nil
}

func Branch(ctx context.Context, dir string) (string, error) {
	out, err := run(ctx, dir, "rev-parse", "--abbrev-ref", "HEAD")
	return strings.TrimSpace(out), err
}

func DiffBranches(ctx context.Context, dir string) ([]string, error) {
	out, err := run(ctx, dir, "for-each-ref", "--format=%(if)%(symref)%(then)%(else)%(refname:short)%(end)", "refs/heads", "refs/remotes")
	if err != nil {
		return nil, err
	}
	var branches []string
	for line := range strings.SplitSeq(strings.TrimSpace(out), "\n") {
		if line != "" {
			branches = append(branches, line)
		}
	}
	return branches, nil
}

func Branches(ctx context.Context, dir string) ([]string, error) {
	out, err := run(ctx, dir, "for-each-ref", "--format=%(refname:short) %(upstream:track,nobracket)", "refs/heads")
	if err != nil {
		return nil, err
	}
	var branches []string
	for line := range strings.SplitSeq(strings.TrimSpace(out), "\n") {
		name, track, _ := strings.Cut(line, " ")
		if name != "" && track != "gone" {
			branches = append(branches, name)
		}
	}
	return branches, nil
}

func Root(ctx context.Context, dir string) (string, error) {
	out, err := run(ctx, dir, "rev-parse", "--show-toplevel")
	return strings.TrimSpace(out), err
}

func DefaultBase(ctx context.Context, dir string) string {
	out, err := run(ctx, dir, "symbolic-ref", "--short", "refs/remotes/origin/HEAD")
	if err != nil {
		return "main"
	}
	return strings.TrimSpace(out)
}

func Repo(ctx context.Context, dir string) string {
	out, err := run(ctx, dir, "remote", "get-url", "origin")
	if err != nil {
		return ""
	}
	return repoName(out)
}

func StatePath(ctx context.Context, dir string) (string, error) {
	out, err := run(ctx, dir, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(out) + "/revhunk.json", nil
}
