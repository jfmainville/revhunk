package opencode

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

func Connect(ctx context.Context) (Client, error) {
	state := os.Getenv("XDG_STATE_HOME")
	if state == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return Client{}, fmt.Errorf("find OpenCode state directory: %w", err)
		}
		state = filepath.Join(home, ".local", "state")
	}
	return connect(ctx, filepath.Join(state, "opencode", "service.json"), func(ctx context.Context) error {
		out, err := exec.CommandContext(ctx, "opencode", "api", "get", "/api/info").CombinedOutput()
		if err != nil {
			return fmt.Errorf("start OpenCode service: %w: %s", err, strings.TrimSpace(string(out)))
		}
		return nil
	})
}

func connect(ctx context.Context, path string, start func(context.Context) error) (Client, error) {
	if err := start(ctx); err != nil {
		return Client{}, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return Client{}, fmt.Errorf("read OpenCode service registration: %w", err)
	}
	var registration struct {
		URL      string `json:"url"`
		Password string `json:"password"`
		Version  string `json:"version"`
	}
	if err := json.Unmarshal(data, &registration); err != nil {
		return Client{}, fmt.Errorf("read OpenCode service registration: %w", err)
	}
	u, err := url.Parse(registration.URL)
	if err != nil || u.Scheme != "http" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" || net.ParseIP(u.Hostname()) == nil || !net.ParseIP(u.Hostname()).IsLoopback() || u.Port() == "" {
		return Client{}, errors.New("OpenCode service registration must use a local HTTP address")
	}
	if !strings.HasPrefix(registration.Version, "2.") {
		return Client{}, fmt.Errorf("OpenCode version %q is not supported, version 2 is required", registration.Version)
	}
	if registration.Password == "" {
		return Client{}, errors.New("OpenCode service registration has no password")
	}
	return Client{URL: registration.URL, Password: registration.Password}, nil
}
