package harness

import "context"

type Session struct {
	ID, ParentID, Title, Agent, Product, Model, Directory, Ref string
	Usage                                                      Usage
	UpdatedAt                                                  int64
	UsageKnown, Running                                        bool
}

type Message struct {
	ID, Role, Text string
	Agent, Model   string
	Usage          Usage
}

type Change struct {
	File, Patch, Status  string
	Additions, Deletions int
	More                 bool
}

type Agent struct {
	ID, Name, Description string
}

type Skill struct {
	ID, Name, Description string
}

type Model struct {
	ID, ProviderID, Name, Variant string
}

type Usage struct {
	Model                    string
	Input, Output, Reasoning int
	CacheRead, CacheWrite    int
	Cost                     float64
}

type Form struct {
	ID, SessionID, Title string
	Fields               []map[string]any
}

type Permission struct {
	ID, Action, Message string
	Resources           []string
}

type Client interface {
	Sessions(context.Context, string) ([]Session, error)
	ProjectSessions(context.Context, string) ([]Session, error)
	AllSessions(context.Context) ([]Session, error)
	Create(context.Context, string, string, string, string) (Session, error)
	Remove(context.Context, string, string) error
	Agents(context.Context, string) ([]Agent, error)
	Bind(context.Context, string, string, string) error
	Messages(context.Context, string, string) ([]Message, error)
	ContextTokens(context.Context, string, string) (int, error)
	Changes(context.Context, string, string) ([]Change, error)
	Prompt(context.Context, string, string, string) error
	Skills(context.Context, string) ([]Skill, error)
	ActivateSkill(context.Context, string, string, string) error
	Forms(context.Context, string, string) ([]Form, error)
	ReplyForm(context.Context, string, string, string, map[string]any) error
	Permissions(context.Context, string, string) ([]Permission, error)
	ReplyPermission(context.Context, string, string, string, string) error
	Interrupt(context.Context, string, string) error
}
