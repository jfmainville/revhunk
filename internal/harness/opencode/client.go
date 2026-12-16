package opencode

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"time"

	"github.com/jfmainville/revhunk/internal/harness"
)

var _ harness.Client = Client{}

type Client struct {
	URL      string
	Password string
	HTTP     *http.Client
}

type session struct {
	ID        string                                   `json:"id"`
	ParentID  string                                   `json:"parentID"`
	ProjectID string                                   `json:"projectID"`
	Title     string                                   `json:"title"`
	Agent     string                                   `json:"agent"`
	Model     struct{ ProviderID, ID, Variant string } `json:"model"`
	Cost      *float64                                 `json:"cost"`
	Tokens    *struct {
		Input, Output, Reasoning int
		Cache                    struct{ Read, Write int }
	} `json:"tokens"`
	Metadata map[string]json.RawMessage `json:"metadata"`
	Time     struct{ Updated float64 }  `json:"time"`
	Location struct {
		Directory string `json:"directory"`
	} `json:"location"`
}

func (s session) value() harness.Session {
	var metadata struct {
		Ref string `json:"ref"`
	}
	if err := json.Unmarshal(s.Metadata["revhunk"], &metadata); err != nil {
		metadata.Ref = ""
	}
	item := harness.Session{ID: s.ID, ParentID: s.ParentID, Title: s.Title, Agent: s.Agent, Product: "OpenCode", Directory: s.Location.Directory, Ref: metadata.Ref, UpdatedAt: int64(s.Time.Updated)}
	if s.Model.ProviderID != "" && s.Model.ID != "" {
		item.Model = s.Model.ProviderID + "/" + s.Model.ID
		if s.Model.Variant != "" {
			item.Model += "#" + s.Model.Variant
		}
	}
	if s.Cost != nil && s.Tokens != nil {
		item.UsageKnown = true
		item.Usage = harness.Usage{Cost: *s.Cost, Input: s.Tokens.Input, Output: s.Tokens.Output, Reasoning: s.Tokens.Reasoning, CacheRead: s.Tokens.Cache.Read, CacheWrite: s.Tokens.Cache.Write}
	}
	return item
}

func (c Client) request(ctx context.Context, method, path string, body any, result any) error {
	var input io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("encode OpenCode request: %w", err)
		}
		input = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(c.URL, "/")+path, input)
	if err != nil {
		return fmt.Errorf("create OpenCode request: %w", err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.Password != "" {
		req.SetBasicAuth("opencode", c.Password)
	}
	client := c.HTTP
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("OpenCode request: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		data, err := io.ReadAll(io.LimitReader(resp.Body, 4096))
		if err != nil {
			return fmt.Errorf("OpenCode returned %s: %w", resp.Status, err)
		}
		return fmt.Errorf("OpenCode returned %s: %s", resp.Status, strings.TrimSpace(string(data)))
	}
	if result != nil {
		if err := json.NewDecoder(resp.Body).Decode(result); err != nil {
			return fmt.Errorf("decode OpenCode response: %w", err)
		}
	}
	return nil
}

func validDirectory(dir string) bool {
	return filepath.IsAbs(dir) && filepath.Clean(dir) == dir
}

func sessionPath(id string) (string, error) {
	if id == "" {
		return "", errors.New("OpenCode session ID is empty")
	}
	for _, r := range id {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-') {
			return "", errors.New("invalid OpenCode session ID")
		}
	}
	return "/api/session/" + id, nil
}

func (c Client) checkedSession(ctx context.Context, dir, id string) (string, error) {
	if !validDirectory(dir) {
		return "", errors.New("worktree directory must be a clean absolute path")
	}
	path, err := sessionPath(id)
	if err != nil {
		return "", err
	}
	var result struct {
		Data session `json:"data"`
	}
	if err := c.request(ctx, http.MethodGet, path, nil, &result); err != nil {
		return "", err
	}
	if result.Data.ID != id || result.Data.Location.Directory != dir {
		return "", errors.New("OpenCode session does not belong to this worktree")
	}
	return path, nil
}

func (c Client) Sessions(ctx context.Context, dir string) ([]harness.Session, error) {
	if !validDirectory(dir) {
		return nil, errors.New("worktree directory must be a clean absolute path")
	}
	query := url.Values{"directory": {dir}, "archived": {"false"}, "limit": {"100"}}
	return c.listSessions(ctx, query, func(s session) bool { return s.Location.Directory == dir })
}

func (c Client) ProjectSessions(ctx context.Context, dir string) ([]harness.Session, error) {
	if !validDirectory(dir) {
		return nil, errors.New("worktree directory must be a clean absolute path")
	}
	query := url.Values{"location[directory]": {dir}}
	var location struct {
		Directory string `json:"directory"`
		Project   struct {
			ID string `json:"id"`
		} `json:"project"`
	}
	if err := c.request(ctx, http.MethodGet, "/api/location?"+query.Encode(), nil, &location); err != nil {
		return nil, err
	}
	if location.Directory != dir || location.Project.ID == "" {
		return nil, errors.New("OpenCode returned an unexpected project location")
	}
	project := location.Project.ID
	query = url.Values{"project": {project}, "archived": {"false"}, "limit": {"100"}}
	return c.listSessions(ctx, query, func(s session) bool { return s.ProjectID == project && validDirectory(s.Location.Directory) })
}

func (c Client) AllSessions(ctx context.Context) ([]harness.Session, error) {
	query := url.Values{"archived": {"false"}, "limit": {"100"}}
	return c.listSessions(ctx, query, func(s session) bool { return validDirectory(s.Location.Directory) })
}

func (c Client) listSessions(ctx context.Context, initial url.Values, accept func(session) bool) ([]harness.Session, error) {
	var active struct {
		Data map[string]json.RawMessage `json:"data"`
	}
	if err := c.request(ctx, http.MethodGet, "/api/session/active", nil, &active); err != nil {
		return nil, err
	}
	var result []harness.Session
	cursor, seen := "", map[string]bool{}
	for {
		query := initial
		if cursor != "" {
			query = url.Values{"cursor": {cursor}}
		}
		var page struct {
			Data   []session `json:"data"`
			Cursor struct {
				Next string `json:"next"`
			} `json:"cursor"`
		}
		if err := c.request(ctx, http.MethodGet, "/api/session?"+query.Encode(), nil, &page); err != nil {
			return nil, err
		}
		for _, s := range page.Data {
			if s.ID == "" || !accept(s) {
				continue
			}
			item := s.value()
			_, item.Running = active.Data[s.ID]
			result = append(result, item)
		}
		cursor = page.Cursor.Next
		if cursor == "" {
			return result, nil
		}
		if seen[cursor] {
			return nil, errors.New("OpenCode returned a repeated session cursor")
		}
		seen[cursor] = true
	}
}

func (c Client) Create(ctx context.Context, dir, parent, ref, agent string) (harness.Session, error) {
	return c.CreateWithOptions(ctx, dir, parent, ref, agent, "")
}

func (c Client) CreateWithOptions(ctx context.Context, dir, parent, ref, agent, model string) (harness.Session, error) {
	if !validDirectory(dir) {
		return harness.Session{}, errors.New("worktree directory must be a clean absolute path")
	}
	if ref == "" {
		return harness.Session{}, errors.New("a branch or commit is required for a session")
	}
	body := map[string]any{"location": map[string]string{"directory": dir}}
	if model != "" {
		ref, variant, _ := strings.Cut(model, "#")
		provider, id, ok := strings.Cut(ref, "/")
		if !ok || provider == "" || id == "" {
			return harness.Session{}, errors.New("invalid model reference")
		}
		selection := map[string]string{"providerID": provider, "id": id}
		if variant != "" {
			selection["variant"] = variant
		}
		body["model"] = selection
	}
	if agent != "" {
		body["agent"] = agent
	}
	if parent != "" {
		path, err := c.checkedSession(ctx, dir, parent)
		if err != nil {
			return harness.Session{}, err
		}
		var existing struct {
			Data session `json:"data"`
		}
		if err := c.request(ctx, http.MethodGet, path, nil, &existing); err != nil {
			return harness.Session{}, err
		}
		if existing.Data.ID != parent || existing.Data.Location.Directory != dir || existing.Data.value().Ref != ref {
			return harness.Session{}, errors.New("parent session is associated with a different worktree or branch")
		}
		body["parentID"] = parent
	} else {
		body["metadata"] = map[string]any{"revhunk": map[string]string{"ref": ref}}
	}
	var result struct {
		Data session `json:"data"`
	}
	if err := c.request(ctx, http.MethodPost, "/api/session", body, &result); err != nil {
		return harness.Session{}, err
	}
	if result.Data.ID == "" || result.Data.Location.Directory != dir || result.Data.value().Ref != ref || agent != "" && result.Data.Agent != agent {
		return harness.Session{}, errors.New("OpenCode created a session with an unexpected worktree or branch")
	}
	return result.Data.value(), nil
}

func (c Client) Remove(ctx context.Context, dir, id string) error {
	path, err := c.checkedSession(ctx, dir, id)
	if err != nil {
		return err
	}
	return c.request(ctx, http.MethodDelete, path, nil, nil)
}

func (c Client) Agents(ctx context.Context, dir string) ([]harness.Agent, error) {
	if !validDirectory(dir) {
		return nil, errors.New("worktree directory must be a clean absolute path")
	}
	query := url.Values{"location[directory]": {dir}}
	var result struct {
		Location struct {
			Directory string `json:"directory"`
		} `json:"location"`
		Data []struct {
			ID, Name, Description, Mode string
			Hidden                      bool
		} `json:"data"`
	}
	if err := c.request(ctx, http.MethodGet, "/api/agent?"+query.Encode(), nil, &result); err != nil {
		return nil, err
	}
	if result.Location.Directory != dir {
		return nil, errors.New("OpenCode returned agents for another worktree")
	}
	var agents []harness.Agent
	for _, agent := range result.Data {
		if !agent.Hidden && (agent.Mode == "primary" || agent.Mode == "all") && agent.ID != "" {
			agents = append(agents, harness.Agent{ID: agent.ID, Name: agent.Name, Description: agent.Description})
		}
	}
	return agents, nil
}

func (c Client) Models(ctx context.Context, dir string) ([]harness.Model, error) {
	if !validDirectory(dir) {
		return nil, errors.New("worktree directory must be a clean absolute path")
	}
	query := url.Values{"location[directory]": {dir}, "types": {"chat"}}
	var result struct {
		Location struct {
			Directory string `json:"directory"`
		} `json:"location"`
		Data []struct {
			ID, Name, ProviderID string
			Enabled              bool
			Variants             []struct {
				ID string `json:"id"`
			}
		} `json:"data"`
	}
	if err := c.request(ctx, http.MethodGet, "/api/model?"+query.Encode(), nil, &result); err != nil {
		return nil, err
	}
	if result.Location.Directory != dir {
		return nil, errors.New("OpenCode returned models for another worktree")
	}
	models := make([]harness.Model, 0, len(result.Data))
	for _, model := range result.Data {
		if model.Enabled && model.ID != "" && model.ProviderID != "" {
			name := model.Name
			if name == "" {
				name = model.ID
			}
			models = append(models, harness.Model{ID: model.ID, ProviderID: model.ProviderID, Name: name})
		}
	}
	return models, nil
}

func (c Client) Bind(ctx context.Context, dir, id, ref string) error {
	if ref == "" {
		return errors.New("a branch or commit is required for a session")
	}
	path, err := c.checkedSession(ctx, dir, id)
	if err != nil {
		return err
	}
	var existing struct {
		Data session `json:"data"`
	}
	if err := c.request(ctx, http.MethodGet, path, nil, &existing); err != nil {
		return err
	}
	if existing.Data.ID != id || existing.Data.Location.Directory != dir {
		return errors.New("OpenCode session does not belong to this worktree")
	}
	if existing.Data.value().Ref != "" && existing.Data.value().Ref != ref {
		return errors.New("session is already associated with a different branch")
	}
	metadata := existing.Data.Metadata
	if metadata == nil {
		metadata = map[string]json.RawMessage{}
	}
	var ours map[string]any
	if len(metadata["revhunk"]) != 0 {
		if err := json.Unmarshal(metadata["revhunk"], &ours); err != nil || ours == nil {
			return errors.New("invalid Revhunk session metadata")
		}
	}
	if ours == nil {
		ours = map[string]any{}
	}
	ours["ref"] = ref
	encoded, err := json.Marshal(ours)
	if err != nil {
		return err
	}
	metadata["revhunk"] = encoded
	return c.request(ctx, http.MethodPatch, path, map[string]any{"metadata": metadata}, nil)
}

func (c Client) Messages(ctx context.Context, dir, id string) ([]harness.Message, error) {
	path, err := c.checkedSession(ctx, dir, id)
	if err != nil {
		return nil, err
	}
	var result struct {
		Data []struct {
			ID, Type, Text, Agent string
			Model                 struct{ ProviderID, ID, Variant string }
			Cost                  float64
			Tokens                struct {
				Input, Output, Reasoning float64
				Cache                    struct{ Read, Write float64 }
			}
			Content []struct {
				Type, Text string
			} `json:"content"`
		} `json:"data"`
	}
	if err := c.request(ctx, http.MethodGet, path+"/message?limit=100&order=desc", nil, &result); err != nil {
		return nil, err
	}
	messages := make([]harness.Message, 0, len(result.Data))
	for i := len(result.Data) - 1; i >= 0; i-- {
		m := result.Data[i]
		if m.Type != "user" && m.Type != "assistant" {
			continue
		}
		text := m.Text
		for _, part := range m.Content {
			if part.Type == "text" {
				text += part.Text
			}
		}
		if text != "" {
			modelRef := ""
			if m.Model.ProviderID != "" {
				modelRef = m.Model.ProviderID + "/" + m.Model.ID
				if m.Model.Variant != "" {
					modelRef += "#" + m.Model.Variant
				}
			}
			messages = append(messages, harness.Message{
				ID: m.ID, Role: m.Type, Text: text, Agent: m.Agent, Model: modelRef,
				Usage: harness.Usage{
					Model: modelRef, Cost: m.Cost,
					Input: int(m.Tokens.Input), Output: int(m.Tokens.Output), Reasoning: int(m.Tokens.Reasoning),
					CacheRead: int(m.Tokens.Cache.Read), CacheWrite: int(m.Tokens.Cache.Write),
				},
			})
		}
	}
	return messages, nil
}

func (c Client) ContextTokens(ctx context.Context, dir, id string) (int, error) {
	if _, err := c.checkedSession(ctx, dir, id); err != nil {
		return 0, err
	}
	var result struct {
		Data struct {
			SessionID string `json:"sessionID"`
			Window    struct {
				Measured *int `json:"measured"`
			} `json:"window"`
		} `json:"data"`
	}
	if err := c.request(ctx, http.MethodGet, "/api/experimental/session/"+id+"/context/usage?topItems=1", nil, &result); err != nil {
		return 0, err
	}
	if result.Data.SessionID != id || result.Data.Window.Measured == nil || *result.Data.Window.Measured < 0 {
		return 0, errors.New("OpenCode returned invalid context usage")
	}
	return *result.Data.Window.Measured, nil
}

func (c Client) Changes(ctx context.Context, dir, id string) ([]harness.Change, error) {
	path, err := c.checkedSession(ctx, dir, id)
	if err != nil {
		return nil, err
	}
	var result struct {
		Data []harness.Change `json:"data"`
	}
	if err := c.request(ctx, http.MethodGet, path+"/diff?context=3", nil, &result); err != nil {
		return nil, err
	}
	return result.Data, nil
}

func (c Client) Prompt(ctx context.Context, dir, id, text string) error {
	if strings.TrimSpace(text) == "" {
		return errors.New("prompt is empty")
	}
	path, err := c.checkedSession(ctx, dir, id)
	if err != nil {
		return err
	}
	return c.request(ctx, http.MethodPost, path+"/prompt", map[string]string{"text": text, "delivery": "queue"}, nil)
}

func (c Client) Skills(ctx context.Context, dir string) ([]harness.Skill, error) {
	if !validDirectory(dir) {
		return nil, errors.New("worktree directory must be a clean absolute path")
	}
	query := url.Values{"location[directory]": {dir}}
	var result struct {
		Location struct {
			Directory string `json:"directory"`
		} `json:"location"`
		Data []harness.Skill `json:"data"`
	}
	if err := c.request(ctx, http.MethodGet, "/api/skill?"+query.Encode(), nil, &result); err != nil {
		return nil, err
	}
	if result.Location.Directory != dir {
		return nil, errors.New("OpenCode returned skills for another worktree")
	}
	return result.Data, nil
}

func (c Client) ActivateSkill(ctx context.Context, dir, id, skill string) error {
	if strings.TrimSpace(skill) == "" {
		return errors.New("skill ID is empty")
	}
	if _, err := c.checkedSession(ctx, dir, id); err != nil {
		return err
	}
	return c.request(ctx, http.MethodPost, "/api/experimental/session/"+id+"/skill", map[string]any{"id": skill, "resume": true}, nil)
}

func (c Client) Forms(ctx context.Context, dir, id string) ([]harness.Form, error) {
	path, err := c.checkedSession(ctx, dir, id)
	if err != nil {
		return nil, err
	}
	var result struct {
		Data []harness.Form `json:"data"`
	}
	if err := c.request(ctx, http.MethodGet, path+"/form", nil, &result); err != nil {
		return nil, err
	}
	for _, form := range result.Data {
		if form.SessionID != id {
			return nil, errors.New("OpenCode returned a form for another session")
		}
	}
	return result.Data, nil
}

func (c Client) ReplyForm(ctx context.Context, dir, id, form string, answer map[string]any) error {
	if _, err := sessionPath(form); err != nil {
		return err
	}
	path, err := c.checkedSession(ctx, dir, id)
	if err != nil {
		return err
	}
	return c.request(ctx, http.MethodPost, path+"/form/"+form+"/reply", map[string]any{"answer": answer}, nil)
}

func (c Client) Permissions(ctx context.Context, dir, id string) ([]harness.Permission, error) {
	path, err := c.checkedSession(ctx, dir, id)
	if err != nil {
		return nil, err
	}
	var result struct {
		Data []struct {
			harness.Permission
			SessionID string `json:"sessionID"`
		} `json:"data"`
	}
	if err := c.request(ctx, http.MethodGet, path+"/permission", nil, &result); err != nil {
		return nil, err
	}
	permissions := make([]harness.Permission, 0, len(result.Data))
	for _, permission := range result.Data {
		if permission.SessionID != id {
			return nil, errors.New("OpenCode returned a permission for another session")
		}
		permissions = append(permissions, permission.Permission)
	}
	return permissions, nil
}

func (c Client) ReplyPermission(ctx context.Context, dir, id, permission, decision string) error {
	if decision != "once" && decision != "always" && decision != "reject" {
		return errors.New("invalid permission decision")
	}
	if _, err := sessionPath(permission); err != nil {
		return err
	}
	path, err := c.checkedSession(ctx, dir, id)
	if err != nil {
		return err
	}
	return c.request(ctx, http.MethodPost, path+"/permission/"+permission+"/reply", map[string]string{"decision": decision}, nil)
}

func (c Client) Interrupt(ctx context.Context, dir, id string) error {
	path, err := c.checkedSession(ctx, dir, id)
	if err != nil {
		return err
	}
	return c.request(ctx, http.MethodPost, path+"/interrupt", nil, nil)
}
