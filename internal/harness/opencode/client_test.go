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
			fmt.Fprint(w, `{"data":[{"id":"ses_parent","title":"task","agent":"build","location":{"directory":"/repo"}},{"id":"ses_other","location":{"directory":"/other"}}],"cursor":{"next":"next"}}`)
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
	want := []harness.Session{{ID: "ses_parent", Title: "task", Agent: "build", Directory: "/repo"}, {ID: "ses_child", ParentID: "ses_parent", Agent: "explore", Directory: "/repo", Running: true}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("sessions = %+v, want %+v", got, want)
	}
	if _, err := client.Sessions(context.Background(), "relative"); err == nil {
		t.Fatal("accepted relative directory")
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
			fmt.Fprint(w, `{"data":{"id":"ses_parent","location":{"directory":"/repo"}}}`)
			return
		}
		posts++
		var body struct {
			ParentID string `json:"parentID"`
			Location struct {
				Directory string `json:"directory"`
			} `json:"location"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		if body.ParentID != "ses_parent" || body.Location.Directory != "/repo" {
			t.Errorf("unexpected create body %+v", body)
		}
		fmt.Fprint(w, `{"data":{"id":"ses_child","parentID":"ses_parent","location":{"directory":"/repo"}}}`)
	}))
	defer server.Close()
	c := Client{URL: server.URL}
	s, err := c.Create(context.Background(), "/repo", "ses_parent")
	if err != nil || s.ID != "ses_child" || s.ParentID != "ses_parent" {
		t.Fatalf("create = %+v, %v", s, err)
	}
	if _, err := c.Create(context.Background(), "/different", "ses_parent"); err == nil {
		t.Fatal("allowed child session in a different worktree")
	}
	if err := c.Prompt(context.Background(), "/different", "ses_parent", "change files"); err == nil {
		t.Fatal("allowed prompting another worktree")
	}
	if posts != 1 {
		t.Fatalf("sent %d requests that modify a session", posts)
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
			fmt.Fprint(w, `{"data":[{"id":"a","type":"assistant","content":[{"type":"text","text":"answer"},{"type":"tool","name":"read","state":{"status":"completed"}}]},{"id":"u","type":"user","text":"question"}]}`)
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
	if err != nil || len(messages) != 2 || messages[0].Text != "question" || !strings.Contains(messages[1].Text, "read · completed") {
		t.Fatalf("messages = %+v, %v", messages, err)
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
