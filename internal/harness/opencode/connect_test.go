package opencode

import (
	"context"
	"errors"
	"os"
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
	sessions, err := client.Sessions(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	for _, session := range sessions {
		if session.Directory != root || session.ID == "" {
			t.Fatalf("session has an unexpected location or empty ID")
		}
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
