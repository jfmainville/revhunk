package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"maps"
	"slices"
	"strings"

	"github.com/jfmainville/revhunk/internal/review"
)

const worktreePrefix = "worktree:"

type worktreeStore struct {
	store  review.Store
	prefix string
}

func Worktree(store review.Store, directory string) review.Store {
	return worktreeStore{store: store, prefix: worktreeKey(directory)}
}

func worktreeKey(directory string) string {
	sum := sha256.Sum256([]byte(directory))
	return worktreePrefix + hex.EncodeToString(sum[:]) + ":"
}

func (s *JSON) MigrateWorktree(directory, branch string) error {
	key := worktreeKey(directory) + branch
	return s.change(func(st *state) bool {
		if st.Migrated[key] {
			return false
		}
		if st.Migrated == nil {
			st.Migrated = map[string]bool{}
		}
		if _, ok := st.Viewed[key]; !ok {
			if viewed, ok := st.Viewed[branch]; ok {
				st.Viewed[key] = maps.Clone(viewed)
			}
		}
		if _, ok := st.Comments[key]; !ok {
			if comments, ok := st.Comments[branch]; ok {
				st.Comments[key] = slices.Clone(comments)
			}
		}
		st.Migrated[key] = true
		return true
	})
}

func IsWorktreeBranch(branch string) bool {
	return strings.HasPrefix(branch, worktreePrefix)
}

func (s worktreeStore) SetViewed(ctx context.Context, branch, path, hash string) error {
	return s.store.SetViewed(ctx, s.prefix+branch, path, hash)
}

func (s worktreeStore) Viewed(ctx context.Context, branch string) (map[string]string, error) {
	return s.store.Viewed(ctx, s.prefix+branch)
}

func (s worktreeStore) AddComment(ctx context.Context, branch string, comment review.Comment) error {
	return s.store.AddComment(ctx, s.prefix+branch, comment)
}

func (s worktreeStore) Comments(ctx context.Context, branch string) ([]review.Comment, error) {
	return s.store.Comments(ctx, s.prefix+branch)
}

func (s worktreeStore) UpdateComments(ctx context.Context, branch string, ids []string, update func(*review.Comment)) error {
	return s.store.UpdateComments(ctx, s.prefix+branch, ids, update)
}

func (s worktreeStore) DeleteComments(ctx context.Context, branch string, ids []string) error {
	return s.store.DeleteComments(ctx, s.prefix+branch, ids)
}
