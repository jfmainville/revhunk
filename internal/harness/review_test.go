package harness

import (
	"context"
	"errors"
	"testing"

	"github.com/jfmainville/revhunk/internal/review"
)

type fakeClient struct {
	Client
	sessions      []Session
	created       Session
	dir, id, text string
	err           error
}

func (f *fakeClient) AllSessions(context.Context) ([]Session, error) { return f.sessions, f.err }

func (f *fakeClient) Sessions(_ context.Context, dir string) ([]Session, error) {
	f.dir = dir
	return f.sessions, f.err
}

func (f *fakeClient) Create(_ context.Context, dir, parent, ref, agent string) (Session, error) {
	f.dir = dir
	return f.created, f.err
}

func (f *fakeClient) CreateWithOptions(context.Context, string, string, string, string, string) (Session, error) {
	return f.created, f.err
}
func (f *fakeClient) Remove(context.Context, string, string) error    { return f.err }
func (f *fakeClient) Models(context.Context, string) ([]Model, error) { return nil, f.err }
func (f *fakeClient) Prompt(_ context.Context, dir, id, text string) error {
	f.dir, f.id, f.text = dir, id, text
	return f.err
}

type fakeExternal struct {
	pane review.AgentPane
	sent review.AgentPane
	err  error
}

func (f *fakeExternal) Panes(context.Context) ([]review.AgentPane, error) {
	return []review.AgentPane{f.pane}, f.err
}
func (f *fakeExternal) Prompt(_ context.Context, pane review.AgentPane, _ string) (string, error) {
	f.sent = pane
	return pane.Name, f.err
}

func TestReviewAgentPreservesExternalAgents(t *testing.T) {
	t.Parallel()
	client := &fakeClient{err: errors.New("OpenCode unavailable")}
	external := &fakeExternal{pane: review.AgentPane{ID: "%1", Name: "Claude Code"}}
	agent := ReviewAgent{Client: client, Directory: "/repo", Fallback: external, Reference: func(context.Context, string) (string, error) { return "refs/heads/main", nil }}
	panes, err := agent.Panes(context.Background())
	if err != nil || len(panes) != 1 || panes[0].ID != "external:%1" {
		t.Fatalf("panes = %v, %v", panes, err)
	}
	if _, err := agent.Prompt(context.Background(), panes[0], "review"); err != nil || external.sent.ID != "%1" {
		t.Fatalf("external prompt = %+v, %v", external.sent, err)
	}
	agent.Ref = "refs/heads/old"
	if _, err := agent.Prompt(context.Background(), panes[0], "review"); err == nil {
		t.Fatal("sent to an agent on a different branch")
	}
}

func TestReviewAgent(t *testing.T) {
	t.Parallel()
	client := &fakeClient{sessions: []Session{{ID: "one", Title: "review", Ref: "refs/heads/main"}, {ID: "two", Agent: "build", Ref: "refs/heads/main"}, {ID: "three", Ref: "refs/heads/main"}, {ID: "other", Ref: "refs/heads/other"}}, created: Session{ID: "new"}}
	agent := ReviewAgent{Client: client, Directory: "/repo", Reference: func(context.Context, string) (string, error) { return "refs/heads/main", nil }}
	panes, err := agent.Panes(context.Background())
	if err != nil || len(panes) != 3 || panes[0].Name != "review · one" || panes[1].Name != "build · two" || panes[2].Name != "agent · three" || client.dir != "/repo" {
		t.Fatalf("panes = %+v, %v", panes, err)
	}
	name, err := agent.Prompt(context.Background(), panes[0], "comment")
	if err != nil || name != panes[0].Name || client.id != "one" || client.text != "comment" {
		t.Fatalf("prompt = %q, %v, client = %+v", name, err, client)
	}
	if name, err = agent.Prompt(context.Background(), review.AgentPane{}, "new comment"); err != nil || name != "new agent session" || client.id != "new" {
		t.Fatalf("new prompt = %q, %v, id = %s", name, err, client.id)
	}
	client.err = errors.New("failed")
	if _, err := agent.Panes(context.Background()); err == nil {
		t.Fatal("ignored list error")
	}
	if _, err := agent.Prompt(context.Background(), review.AgentPane{}, "text"); err == nil {
		t.Fatal("ignored create error")
	}
	if _, err := agent.Prompt(context.Background(), panes[0], "text"); err == nil {
		t.Fatal("ignored prompt error")
	}
}
