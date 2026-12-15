package opencode

import (
	"context"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestLiveService(t *testing.T) {
	if os.Getenv("REVHUNK_TEST_OPENCODE") != "1" {
		t.Skip("set REVHUNK_TEST_OPENCODE=1 to test the local OpenCode service")
	}
	root, err := filepath.Abs("../../..")
	if err != nil {
		t.Fatal(err)
	}
	client, err := Connect(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.ProjectSessions(context.Background(), root); err != nil {
		t.Fatal(err)
	}
	sessions, err := client.Sessions(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	for _, session := range sessions {
		if session.Directory != root || session.ID == "" {
			t.Fatalf("session has an unexpected location or empty ID")
		}
	}
	ref := "refs/heads/revhunk-integration-test"
	parent, err := client.Create(context.Background(), root, "", ref, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		path, err := sessionPath(parent.ID)
		if err == nil {
			err = client.request(context.Background(), http.MethodDelete, path, nil, nil)
		}
		if err != nil {
			t.Errorf("delete test session: %v", err)
		}
	})
	agents, err := client.Agents(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	agent := ""
	if len(agents) > 0 {
		agent = agents[0].ID
	}
	child, err := client.Create(context.Background(), root, parent.ID, ref, agent)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		path, err := sessionPath(child.ID)
		if err == nil {
			err = client.request(context.Background(), http.MethodDelete, path, nil, nil)
		}
		if err != nil {
			t.Errorf("delete test subagent: %v", err)
		}
	})
	if child.ParentID != parent.ID || child.Ref != ref {
		t.Fatalf("subagent did not inherit its parent's branch")
	}
	all, err := client.ProjectSessions(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	foundParent, foundChild := false, false
	for _, session := range all {
		if session.ID == parent.ID && session.Ref == ref {
			foundParent = true
		}
		if session.ID == child.ID && session.ParentID == parent.ID {
			foundChild = true
		}
	}
	if !foundParent || !foundChild {
		t.Fatal("project history did not include both test sessions")
	}
	if err := client.Bind(context.Background(), root, parent.ID, ref); err != nil {
		t.Fatal(err)
	}
}

func TestLiveServiceFindsLinkedWorktreeSessions(t *testing.T) {
	if os.Getenv("REVHUNK_TEST_OPENCODE") != "1" {
		t.Skip("set REVHUNK_TEST_OPENCODE=1 to test the local OpenCode service")
	}
	repo := t.TempDir()
	runGit := func(args ...string) {
		t.Helper()
		out, err := exec.Command("git", append([]string{"-C", repo}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	runGit("init", "-q", "-b", "main")
	runGit("-c", "user.name=test", "-c", "user.email=test@example.com", "commit", "-q", "--allow-empty", "-m", "base")
	worktree := filepath.Join(t.TempDir(), "linked")
	runGit("worktree", "add", "-q", "-b", "agent-branch", worktree)
	client, err := Connect(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	session, err := client.Create(context.Background(), worktree, "", "refs/heads/agent-branch", "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		path, err := sessionPath(session.ID)
		if err == nil {
			err = client.request(context.Background(), http.MethodDelete, path, nil, nil)
		}
		if err != nil {
			t.Errorf("delete test session: %v", err)
		}
	})
	list, err := client.ProjectSessions(context.Background(), repo)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, s := range list {
		if s.ID == session.ID && s.Directory == worktree {
			found = true
		}
	}
	if !found {
		t.Fatal("project history did not include the linked worktree session")
	}
}

func TestConnect(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "service.json")
	if err := os.WriteFile(path, []byte(`{"url":"http://127.0.0.1:1234","version":"2.4.6","password":"secret"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	called := false
	client, err := connect(context.Background(), path, func(context.Context) error { called = true; return nil })
	if err != nil || !called || client.URL != "http://127.0.0.1:1234" || client.Password != "secret" {
		t.Fatalf("connect = %+v, %v, started = %v", client, err, called)
	}
}

func TestConnectStartsServiceAndReadsRegistration(t *testing.T) {
	state := t.TempDir()
	bin := t.TempDir()
	t.Setenv("XDG_STATE_HOME", state)
	t.Setenv("PATH", bin)
	if err := os.Mkdir(filepath.Join(state, "opencode"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(state, "opencode", "service.json"), []byte(`{"url":"http://127.0.0.1:1234","version":"2.4.6","password":"secret"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "opencode"), []byte("#!/bin/sh\n[ \"$*\" = 'api get /api/info' ]\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	client, err := Connect(context.Background())
	if err != nil || client.URL != "http://127.0.0.1:1234" {
		t.Fatalf("Connect = %+v, %v", client, err)
	}
}

func TestConnectRejectsInvalidRegistrations(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, content, want string }{
		{"malformed", `{`, "registration"},
		{"remote", `{"url":"http://example.com:1234","version":"2.0.0","password":"s"}`, "local"},
		{"credentials", `{"url":"http://user@127.0.0.1:1234","version":"2.0.0","password":"s"}`, "local"},
		{"version", `{"url":"http://127.0.0.1:1234","version":"1.0.0","password":"s"}`, "version"},
		{"password", `{"url":"http://127.0.0.1:1234","version":"2.0.0"}`, "password"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "service.json")
			if err := os.WriteFile(path, []byte(tc.content), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := connect(context.Background(), path, func(context.Context) error { return nil }); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("connect error = %v, want %s", err, tc.want)
			}
		})
	}
	startErr := errors.New("start failed")
	if _, err := connect(context.Background(), "missing", func(context.Context) error { return startErr }); !errors.Is(err, startErr) {
		t.Fatalf("start error = %v", err)
	}
	if _, err := connect(context.Background(), "missing", func(context.Context) error { return nil }); err == nil {
		t.Fatal("accepted missing registration")
	}
}
