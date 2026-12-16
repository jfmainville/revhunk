package opencode

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/jfmainville/revhunk/internal/harness"
)

func TestSessions(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, pass, ok := r.BasicAuth()
		if !ok || user != "opencode" || pass != "secret" {
			t.Errorf("unexpected authentication")
		}
		switch r.URL.Path {
		case "/api/session/active":
			fmt.Fprint(w, `{"data":{"ses_child":{"type":"running"}}}`)
		case "/api/session":
			if r.URL.Query().Get("cursor") == "next" {
				fmt.Fprint(w, `{"data":[{"id":"ses_child","parentID":"ses_parent","agent":"explore","location":{"directory":"/repo"}}],"cursor":{}}`)
				return
			}
			if r.URL.Query().Get("directory") != "/repo" || r.URL.Query().Get("archived") != "false" {
				t.Errorf("unexpected query %s", r.URL.RawQuery)
			}
			fmt.Fprint(w, `{"data":[{"id":"ses_parent","title":"task","agent":"build","time":{"updated":1234567890},"model":{"providerID":"vendor","id":"model","variant":"fast"},"cost":1.2345,"tokens":{"input":1000,"output":200,"reasoning":30,"cache":{"read":40,"write":50}},"location":{"directory":"/repo"}},{"id":"ses_other","location":{"directory":"/other"}}],"cursor":{"next":"next"}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	client := Client{URL: server.URL, Password: "secret"}
	got, err := client.Sessions(context.Background(), "/repo")
	if err != nil {
		t.Fatal(err)
	}
	want := []harness.Session{{ID: "ses_parent", Title: "task", Agent: "build", Product: "OpenCode", Model: "vendor/model#fast", Directory: "/repo", UpdatedAt: 1234567890, UsageKnown: true, Usage: harness.Usage{Input: 1000, Output: 200, Reasoning: 30, CacheRead: 40, CacheWrite: 50, Cost: 1.2345}}, {ID: "ses_child", ParentID: "ses_parent", Agent: "explore", Product: "OpenCode", Directory: "/repo", Running: true}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("sessions = %+v, want %+v", got, want)
	}
	if _, err := client.Sessions(context.Background(), "relative"); err == nil {
		t.Fatal("accepted relative directory")
	}
}

func TestProjectSessionsIncludesPastWorktreesOnlyForTheProject(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/location":
			if r.URL.Query().Get("location[directory]") != "/repo" {
				t.Error("incorrect location")
			}
			fmt.Fprint(w, `{"directory":"/repo","project":{"id":"project1"}}`)
		case "/api/session/active":
			fmt.Fprint(w, `{"data":{}}`)
		case "/api/session":
			if r.URL.Query().Get("project") != "project1" && r.URL.Query().Get("archived") != "false" {
				t.Error("missing project or host session filter")
			}
			fmt.Fprint(w, `{"data":[{"id":"one","projectID":"project1","location":{"directory":"/repo"}},{"id":"old","projectID":"project1","location":{"directory":"/removed"}},{"id":"other","projectID":"other","location":{"directory":"/else"}}],"cursor":{}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	c := Client{URL: server.URL}
	sessions, err := c.ProjectSessions(context.Background(), "/repo")
	if err != nil || len(sessions) != 2 || sessions[1].Directory != "/removed" {
		t.Fatalf("sessions = %+v, %v", sessions, err)
	}
	if _, err := c.ProjectSessions(context.Background(), "relative"); err == nil {
		t.Fatal("accepted relative location")
	}
	all, err := c.AllSessions(context.Background())
	if err != nil || len(all) != 3 || all[2].Directory != "/else" {
		t.Fatalf("all sessions = %+v, %v", all, err)
	}
}

func TestSessionsRejectsRepeatedCursor(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/session/active" {
			fmt.Fprint(w, `{"data":{}}`)
			return
		}
		fmt.Fprint(w, `{"data":[],"cursor":{"next":"same"}}`)
	}))
	defer server.Close()
	if _, err := (Client{URL: server.URL}).Sessions(context.Background(), "/repo"); err == nil || !strings.Contains(err.Error(), "cursor") {
		t.Fatalf("repeated cursor error = %v", err)
	}
}

func TestCreateAndSessionIsolation(t *testing.T) {
	t.Parallel()
	posts := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			fmt.Fprint(w, `{"data":{"id":"ses_parent","metadata":{"revhunk":{"ref":"refs/heads/main"}},"location":{"directory":"/repo"}}}`)
			return
		}
		posts++
		var body struct {
			Agent    string `json:"agent"`
			ParentID string `json:"parentID"`
			Location struct {
				Directory string `json:"directory"`
			} `json:"location"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		if body.ParentID != "ses_parent" || body.Location.Directory != "/repo" || body.Agent != "general" {
			t.Errorf("unexpected create body %+v", body)
		}
		fmt.Fprint(w, `{"data":{"id":"ses_child","parentID":"ses_parent","agent":"general","metadata":{"revhunk":{"ref":"refs/heads/main"}},"location":{"directory":"/repo"}}}`)
	}))
	defer server.Close()
	c := Client{URL: server.URL}
	s, err := c.Create(context.Background(), "/repo", "ses_parent", "refs/heads/main", "general")
	if err != nil || s.ID != "ses_child" || s.ParentID != "ses_parent" {
		t.Fatalf("create = %+v, %v", s, err)
	}
	if _, err := c.Create(context.Background(), "/different", "ses_parent", "refs/heads/main", ""); err == nil {
		t.Fatal("allowed child session in a different worktree")
	}
	if err := c.Prompt(context.Background(), "/different", "ses_parent", "change files"); err == nil {
		t.Fatal("allowed prompting another worktree")
	}
	if posts != 1 {
		t.Fatalf("sent %d requests that modify a session", posts)
	}
}

func TestCreateWithOptionsValidatesParentAndModel(t *testing.T) {
	t.Parallel()
	posts := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			fmt.Fprint(w, `{"data":{"id":"ses_parent","metadata":{"revhunk":{"ref":"refs/heads/main"}},"location":{"directory":"/repo"}}}`)
			return
		}
		posts++
		var body struct {
			Model map[string]string `json:"model"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		if !reflect.DeepEqual(body.Model, map[string]string{"providerID": "vendor", "id": "model", "variant": "fast"}) {
			t.Errorf("model = %v", body.Model)
		}
		fmt.Fprint(w, `{"data":{"id":"ses_child","parentID":"ses_parent","agent":"general","metadata":{"revhunk":{"ref":"refs/heads/main"}},"location":{"directory":"/repo"}}}`)
	}))
	defer server.Close()
	c := Client{URL: server.URL}
	if _, err := c.CreateWithOptions(context.Background(), "/repo", "ses_parent", "refs/heads/main", "general", "vendor/model#fast"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.CreateWithOptions(context.Background(), "/repo", "ses_parent", "refs/heads/other", "general", "vendor/model"); err == nil {
		t.Fatal("allowed a child on a different branch")
	}
	if _, err := c.CreateWithOptions(context.Background(), "/repo", "", "refs/heads/main", "", "invalid"); err == nil {
		t.Fatal("accepted an invalid model reference")
	}
	if posts != 1 {
		t.Fatalf("posted %d sessions", posts)
	}
}

func TestAgentsListsAvailableSubagents(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/agent" || r.URL.Query().Get("location[directory]") != "/repo" {
			t.Errorf("unexpected request %s", r.URL.String())
		}
		fmt.Fprint(w, `{"location":{"directory":"/repo"},"data":[{"id":"general","name":"General","mode":"subagent","hidden":false},{"id":"build","mode":"primary","hidden":false},{"id":"private","mode":"subagent","hidden":true},{"id":"both","name":"Both","mode":"all","hidden":false}]}`)
	}))
	defer server.Close()
	c := Client{URL: server.URL}
	agents, err := c.Agents(context.Background(), "/repo")
	if err != nil || len(agents) != 2 || agents[0].ID != "build" || agents[1].ID != "both" {
		t.Fatalf("agents = %+v, %v", agents, err)
	}
	if _, err := c.Agents(context.Background(), "relative"); err == nil {
		t.Fatal("accepted relative directory")
	}
}

func TestCreateRootRecordsBranch(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Metadata struct {
				Revhunk struct {
					Ref string `json:"ref"`
				} `json:"revhunk"`
			} `json:"metadata"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		if body.Metadata.Revhunk.Ref != "refs/heads/feature" {
			t.Errorf("ref = %q", body.Metadata.Revhunk.Ref)
		}
		fmt.Fprint(w, `{"data":{"id":"ses_new","metadata":{"revhunk":{"ref":"refs/heads/feature"}},"location":{"directory":"/repo"}}}`)
	}))
	defer server.Close()
	c := Client{URL: server.URL}
	s, err := c.Create(context.Background(), "/repo", "", "refs/heads/feature", "")
	if err != nil || s.Ref != "refs/heads/feature" {
		t.Fatalf("session = %+v, %v", s, err)
	}
	if _, err := c.Create(context.Background(), "/repo", "", "", ""); err == nil {
		t.Fatal("accepted missing branch")
	}
}

func TestBindPreservesMetadataAndRejectsRebinding(t *testing.T) {
	t.Parallel()
	ref := ""
	patches := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			if _, err := fmt.Fprintf(w, `{"data":{"id":"ses_1","metadata":{"other":{"key":"value"},"revhunk":{"ref":%q,"extra":"kept"}},"location":{"directory":"/repo"}}}`, ref); err != nil {
				t.Error(err)
			}
			return
		}
		patches++
		var body struct {
			Metadata map[string]map[string]any `json:"metadata"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		if body.Metadata["other"]["key"] != "value" || body.Metadata["revhunk"]["extra"] != "kept" || body.Metadata["revhunk"]["ref"] != "refs/heads/old" {
			t.Errorf("metadata = %+v", body.Metadata)
		}
	}))
	defer server.Close()
	c := Client{URL: server.URL}
	if err := c.Bind(context.Background(), "/repo", "ses_1", "refs/heads/old"); err != nil {
		t.Fatal(err)
	}
	ref = "refs/heads/feature"
	if err := c.Bind(context.Background(), "/repo", "ses_1", "refs/heads/old"); err == nil {
		t.Fatal("allowed rebinding to a different branch")
	}
	if patches != 1 {
		t.Fatalf("patches = %d", patches)
	}
	if err := c.Bind(context.Background(), "/repo", "ses_1", ""); err == nil {
		t.Fatal("accepted empty branch")
	}
}

func TestMessagesAndPrompt(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/session/ses_1":
			fmt.Fprint(w, `{"data":{"id":"ses_1","location":{"directory":"/repo"}}}`)
		case "/api/session/ses_1/message":
			if r.URL.Query().Get("order") != "desc" {
				t.Errorf("messages not ordered newest first")
			}
			fmt.Fprint(w, `{"data":[{"id":"tool","type":"tool","text":"tool result"},{"id":"a","type":"assistant","content":[{"type":"reasoning","text":"private reasoning"},{"type":"text","text":"answer"},{"type":"tool","name":"read","state":{"status":"completed","input":{"path":"a.go"},"content":[{"type":"text","text":"file contents"}]}}]},{"id":"empty","type":"assistant","content":[{"type":"reasoning","text":"hidden"}]},{"id":"u","type":"user","content":[{"type":"text","text":"question"}]},{"id":"first","type":"user","text":"first prompt"}]}`)
		case "/api/session/ses_1/diff":
			fmt.Fprint(w, `{"data":[{"file":"a.go","patch":"-old\n+new","additions":1,"deletions":1,"status":"modified"}]}`)
		case "/api/session/ses_1/prompt":
			var body map[string]string
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Error(err)
			}
			if body["text"] != "follow up" || body["delivery"] != "queue" {
				t.Errorf("prompt = %v", body)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	c := Client{URL: server.URL}
	messages, err := c.Messages(context.Background(), "/repo", "ses_1")
	if err != nil || len(messages) != 3 || messages[0].Role != "user" || messages[0].Text != "first prompt" || messages[1].Role != "user" || messages[1].Text != "question" || messages[2].Role != "assistant" || messages[2].Text != "answer" {
		t.Fatalf("messages = %+v, %v", messages, err)
	}
	changes, err := c.Changes(context.Background(), "/repo", "ses_1")
	if err != nil || len(changes) != 1 || changes[0].File != "a.go" || changes[0].Additions != 1 || changes[0].Deletions != 1 || changes[0].Patch != "-old\n+new" {
		t.Fatalf("changes = %+v, %v", changes, err)
	}
	if err := c.Prompt(context.Background(), "/repo", "ses_1", "follow up"); err != nil {
		t.Fatal(err)
	}
	if err := c.Prompt(context.Background(), "/repo", "ses_1", " "); err == nil {
		t.Fatal("accepted empty prompt")
	}
	if err := c.Prompt(context.Background(), "/repo", "../ses_1", "x"); err == nil {
		t.Fatal("accepted invalid session ID")
	}
}

func TestContextTokens(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, response string
		want, status   int
		wantErr        bool
	}{
		{name: "measured window not cumulative usage", response: `{"data":{"sessionID":"ses_1","estimatedTotal":250000,"window":{"measured":242000},"cache":{"session":{"cacheRead":41000000}}}}`, want: 242000},
		{name: "empty window", response: `{"data":{"sessionID":"ses_1","window":{"measured":0}}}`},
		{name: "missing measurement", response: `{"data":{"sessionID":"ses_1","window":{}}}`, wantErr: true},
		{name: "wrong session", response: `{"data":{"sessionID":"ses_other","window":{"measured":42}}}`, wantErr: true},
		{name: "negative measurement", response: `{"data":{"sessionID":"ses_1","window":{"measured":-1}}}`, wantErr: true},
		{name: "invalid response", response: `not json`, wantErr: true},
		{name: "endpoint unavailable", status: http.StatusServiceUnavailable, wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/session/ses_1":
					fmt.Fprint(w, `{"data":{"id":"ses_1","location":{"directory":"/repo"}}}`)
				case "/api/experimental/session/ses_1/context/usage":
					if r.URL.Query().Get("topItems") != "1" {
						t.Errorf("unexpected query: %s", r.URL.RawQuery)
					}
					if tc.status != 0 {
						w.WriteHeader(tc.status)
					}
					fmt.Fprint(w, tc.response)
				default:
					http.NotFound(w, r)
				}
			}))
			defer server.Close()
			client := Client{URL: server.URL}
			got, err := client.ContextTokens(context.Background(), "/repo", "ses_1")
			if got != tc.want || (err != nil) != tc.wantErr {
				t.Fatalf("ContextTokens = %d, %v; want %d, error %v", got, err, tc.want, tc.wantErr)
			}
			if _, err := client.ContextTokens(context.Background(), "/other", "ses_1"); err == nil {
				t.Fatal("accepted another worktree")
			}
			if _, err := client.ContextTokens(context.Background(), "/repo", "../invalid"); err == nil {
				t.Fatal("accepted an invalid session ID")
			}
		})
	}
}

func TestSkillsAndActivation(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/skill":
			if r.URL.Query().Get("location[directory]") != "/repo" {
				t.Errorf("skill query = %s", r.URL.RawQuery)
			}
			fmt.Fprint(w, `{"location":{"directory":"/repo"},"data":[{"id":"review","name":"Review","description":"Review code"}]}`)
		case "/api/session/ses_1":
			fmt.Fprint(w, `{"data":{"id":"ses_1","location":{"directory":"/repo"}}}`)
		case "/api/experimental/session/ses_1/skill":
			var body struct {
				ID     string `json:"id"`
				Resume bool   `json:"resume"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Error(err)
			}
			if body.ID != "review" || !body.Resume {
				t.Errorf("skill activation = %+v", body)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	c := Client{URL: server.URL}
	skills, err := c.Skills(context.Background(), "/repo")
	if err != nil || len(skills) != 1 || skills[0].ID != "review" {
		t.Fatalf("skills = %+v, %v", skills, err)
	}
	if _, err := c.Skills(context.Background(), "relative"); err == nil {
		t.Fatal("accepted relative directory")
	}
	if err := c.ActivateSkill(context.Background(), "/repo", "ses_1", "review"); err != nil {
		t.Fatal(err)
	}
	if err := c.ActivateSkill(context.Background(), "/other", "ses_1", "review"); err == nil {
		t.Fatal("activated skill in a different worktree")
	}
	if err := c.ActivateSkill(context.Background(), "/repo", "ses_1", ""); err == nil {
		t.Fatal("accepted empty skill")
	}
}

func TestFormsAndReplies(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/session/ses_1":
			fmt.Fprint(w, `{"data":{"id":"ses_1","location":{"directory":"/repo"}}}`)
		case "/api/session/ses_1/form":
			fmt.Fprint(w, `{"data":[{"id":"form_1","sessionID":"ses_1","title":"Choose","fields":[{"key":"choice","type":"string"}]}]}`)
		case "/api/session/ses_1/form/form_1/reply":
			var body struct {
				Answer map[string]any `json:"answer"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Error(err)
			}
			if body.Answer["choice"] != "yes" {
				t.Errorf("form answer = %v", body.Answer)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	c := Client{URL: server.URL}
	forms, err := c.Forms(context.Background(), "/repo", "ses_1")
	if err != nil || len(forms) != 1 || forms[0].ID != "form_1" || forms[0].Fields[0]["key"] != "choice" {
		t.Fatalf("forms = %+v, %v", forms, err)
	}
	if err := c.ReplyForm(context.Background(), "/repo", "ses_1", "form_1", map[string]any{"choice": "yes"}); err != nil {
		t.Fatal(err)
	}
	if err := c.ReplyForm(context.Background(), "/repo", "ses_1", "../form", nil); err == nil {
		t.Fatal("accepted invalid form ID")
	}
	if _, err := c.Forms(context.Background(), "/other", "ses_1"); err == nil {
		t.Fatal("listed forms in another worktree")
	}
}

func TestPermissionsAndInterrupt(t *testing.T) {
	t.Parallel()
	calls := []string{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.Method+" "+r.URL.Path)
		switch r.URL.Path {
		case "/api/session/ses_1":
			fmt.Fprint(w, `{"data":{"id":"ses_1","location":{"directory":"/repo"}}}`)
		case "/api/session/ses_1/permission":
			fmt.Fprint(w, `{"data":[{"id":"per_1","sessionID":"ses_1","action":"shell","resources":["git status"]}]}`)
		case "/api/session/ses_1/permission/per_1/reply":
			var body map[string]string
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Error(err)
			}
			if body["decision"] != "reject" {
				t.Errorf("decision = %v", body)
			}
		case "/api/session/ses_1/interrupt":
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	c := Client{URL: server.URL}
	p, err := c.Permissions(context.Background(), "/repo", "ses_1")
	if err != nil || len(p) != 1 || p[0].Action != "shell" || !reflect.DeepEqual(p[0].Resources, []string{"git status"}) {
		t.Fatalf("permissions = %+v, %v", p, err)
	}
	if err := c.ReplyPermission(context.Background(), "/repo", "ses_1", "per_1", "reject"); err != nil {
		t.Fatal(err)
	}
	if err := c.ReplyPermission(context.Background(), "/repo", "ses_1", "per_1", "accept"); err == nil {
		t.Fatal("accepted unknown decision")
	}
	if err := c.Interrupt(context.Background(), "/repo", "ses_1"); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 6 {
		t.Fatalf("calls = %v", calls)
	}
}

func TestRemoveAndModels(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodDelete && r.URL.Path == "/api/session/ses_1":
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodGet && r.URL.Path == "/api/model":
			if r.URL.Query().Get("location[directory]") != "/repo" {
				t.Errorf("model directory = %q", r.URL.RawQuery)
			}
			fmt.Fprint(w, `{"location":{"directory":"/repo"},"data":[{"id":"sonnet","providerID":"anthropic","name":"Claude Sonnet","enabled":true,"variants":[]},{"id":"hidden","providerID":"anthropic","name":"Hidden","enabled":false,"variants":[]}]}`)
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1":
			fmt.Fprint(w, `{"data":{"id":"ses_1","location":{"directory":"/repo"}}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	c := Client{URL: server.URL}
	models, err := c.Models(context.Background(), "/repo")
	if err != nil || len(models) != 1 || models[0].ID != "sonnet" || models[0].ProviderID != "anthropic" {
		t.Fatalf("models = %+v, %v", models, err)
	}
	if err := c.Remove(context.Background(), "/repo", "ses_1"); err != nil {
		t.Fatalf("remove = %v", err)
	}
	if err := c.Remove(context.Background(), "/repo", "bad/id"); err == nil {
		t.Fatal("accepted invalid session ID")
	}
}

func TestRequestErrors(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/bad-json" {
			fmt.Fprint(w, `not json`)
			return
		}
		http.Error(w, "denied", http.StatusForbidden)
	}))
	defer server.Close()
	c := Client{URL: server.URL}
	if err := c.request(context.Background(), http.MethodGet, "/denied", nil, nil); err == nil || !strings.Contains(err.Error(), "403") {
		t.Fatalf("HTTP error = %v", err)
	}
	var result any
	if err := c.request(context.Background(), http.MethodGet, "/bad-json", nil, &result); err == nil {
		t.Fatal("accepted malformed JSON")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := c.request(ctx, http.MethodGet, "/denied", nil, nil); err == nil {
		t.Fatal("accepted cancelled request")
	}
}
