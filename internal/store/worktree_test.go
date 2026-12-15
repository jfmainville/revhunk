package store

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/jfmainville/revhunk/internal/review"
)

func TestMigrateWorktreeCopiesLegacyStateOnlyOnce(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	shared, err := Open(filepath.Join(t.TempDir(), "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := shared.AddComment(ctx, "feature", review.Comment{Body: "legacy"}); err != nil {
		t.Fatal(err)
	}
	if err := shared.SetViewed(ctx, "feature", "a.go", "hash"); err != nil {
		t.Fatal(err)
	}
	if err := shared.MigrateWorktree("/repo/linked", "feature"); err != nil {
		t.Fatal(err)
	}
	scoped := Worktree(shared, "/repo/linked")
	comments, err := scoped.Comments(ctx, "feature")
	if err != nil || len(comments) != 1 || comments[0].Body != "legacy" {
		t.Fatalf("migrated comments = %+v, %v", comments, err)
	}
	viewed, err := scoped.Viewed(ctx, "feature")
	if err != nil || viewed["a.go"] != "hash" {
		t.Fatalf("migrated viewed = %v, %v", viewed, err)
	}
	if err := scoped.DeleteComments(ctx, "feature", []string{comments[0].ID}); err != nil {
		t.Fatal(err)
	}
	if err := shared.MigrateWorktree("/repo/linked", "feature"); err != nil {
		t.Fatal(err)
	}
	comments, err = scoped.Comments(ctx, "feature")
	if err != nil || len(comments) != 0 {
		t.Fatal("deleted scoped comment was copied again")
	}
	legacy, err := shared.Comments(ctx, "feature")
	if err != nil || len(legacy) != 1 {
		t.Fatal("legacy state was removed")
	}
}

func TestWorktreeSeparatesReviewState(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	shared, err := Open(filepath.Join(t.TempDir(), "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	first, second := Worktree(shared, "/repo/first"), Worktree(shared, "/repo/second")
	if err := first.AddComment(ctx, "HEAD", review.Comment{Body: "first"}); err != nil {
		t.Fatal(err)
	}
	if err := second.AddComment(ctx, "HEAD", review.Comment{Body: "second"}); err != nil {
		t.Fatal(err)
	}
	if err := first.SetViewed(ctx, "HEAD", "file", "one"); err != nil {
		t.Fatal(err)
	}
	if err := second.SetViewed(ctx, "HEAD", "file", "two"); err != nil {
		t.Fatal(err)
	}
	comments, err := first.Comments(ctx, "HEAD")
	if err != nil || len(comments) != 1 || comments[0].Body != "first" {
		t.Fatalf("first comments = %+v, %v", comments, err)
	}
	if err := first.UpdateComments(ctx, "HEAD", []string{comments[0].ID}, func(c *review.Comment) { c.Body = "updated" }); err != nil {
		t.Fatal(err)
	}
	if err := first.DeleteComments(ctx, "HEAD", []string{comments[0].ID}); err != nil {
		t.Fatal(err)
	}
	comments, err = second.Comments(ctx, "HEAD")
	if err != nil || len(comments) != 1 || comments[0].Body != "second" {
		t.Fatalf("second comments = %+v, %v", comments, err)
	}
	viewed, err := second.Viewed(ctx, "HEAD")
	if err != nil || viewed["file"] != "two" {
		t.Fatalf("second viewed = %v, %v", viewed, err)
	}
	if !IsWorktreeBranch(worktreePrefix+"abc:HEAD") || IsWorktreeBranch("feature") {
		t.Fatal("incorrect scoped branch detection")
	}
}
