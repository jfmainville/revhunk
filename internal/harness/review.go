package harness

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jfmainville/revhunk/internal/review"
)

type ReviewAgent struct {
	Client    Client
	Directory string
	Ref       string
	Reference func(context.Context, string) (string, error)
	Fallback  review.Agent
}

func (a ReviewAgent) reference(ctx context.Context) (string, error) {
	if a.Reference == nil {
		return "", errors.New("cannot determine the worktree branch")
	}
	ref, err := a.Reference(ctx, a.Directory)
	if err != nil {
		return "", err
	}
	if ref == "" || a.Ref != "" && ref != a.Ref {
		return "", errors.New("the reviewed branch is not checked out in this worktree")
	}
	return ref, nil
}

func (a ReviewAgent) Panes(ctx context.Context) ([]review.AgentPane, error) {
	ref, err := a.reference(ctx)
	if err != nil {
		return nil, err
	}
	sessions, nativeErr := a.Client.Sessions(ctx, a.Directory)
	panes := make([]review.AgentPane, 0, len(sessions))
	for _, session := range sessions {
		if session.Ref != ref {
			continue
		}
		name := strings.TrimSpace(session.Title)
		if name == "" {
			name = session.Agent
		}
		if name == "" {
			name = "agent"
		}
		panes = append(panes, review.AgentPane{ID: "native:" + session.ID, Name: fmt.Sprintf("%s · %s", name, session.ID)})
	}
	if a.Fallback != nil {
		external, err := a.Fallback.Panes(ctx)
		if err != nil && nativeErr != nil {
			return nil, errors.Join(nativeErr, err)
		}
		for _, pane := range external {
			pane.ID = "external:" + pane.ID
			panes = append(panes, pane)
		}
		if err == nil && len(external) > 0 {
			return panes, nil
		}
	}
	return panes, nativeErr
}

func (a ReviewAgent) Prompt(ctx context.Context, pane review.AgentPane, text string) (string, error) {
	ref, err := a.reference(ctx)
	if err != nil {
		return "", err
	}
	if id, external := strings.CutPrefix(pane.ID, "external:"); external {
		if a.Fallback == nil || id == "" {
			return pane.Name, errors.New("external agent pane is unavailable")
		}
		pane.ID = id
		return a.Fallback.Prompt(ctx, pane, text)
	}
	if pane.ID != "" {
		id, ok := strings.CutPrefix(pane.ID, "native:")
		if !ok || id == "" {
			return pane.Name, errors.New("invalid agent session")
		}
		pane.ID = id
	}
	if pane.ID == "" {
		session, err := a.Client.Create(ctx, a.Directory, "", ref, "")
		if err != nil {
			return "", err
		}
		pane = review.AgentPane{ID: session.ID, Name: "new agent session"}
	} else {
		sessions, err := a.Client.Sessions(ctx, a.Directory)
		if err != nil {
			return pane.Name, err
		}
		found := false
		for _, session := range sessions {
			if session.ID == pane.ID && session.Ref == ref {
				found = true
				break
			}
		}
		if !found {
			return pane.Name, errors.New("agent session is not associated with the reviewed branch")
		}
	}
	if err := a.Client.Prompt(ctx, a.Directory, pane.ID, text); err != nil {
		return pane.Name, err
	}
	return pane.Name, nil
}
