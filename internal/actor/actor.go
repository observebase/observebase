package actor

import (
	"cmp"
	"context"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/origin"
)

const KindAlertRule auth.PrincipalKind = "alert_rule"

type Actor struct {
	Kind   auth.PrincipalKind
	ID     string
	Name   string
	Origin origin.Origin
	RunID  string
	Agent  Agent
}

func Of(p auth.Principal, o origin.Origin, runID string) Actor {
	return Actor{Kind: p.Kind, ID: p.ID, Name: cmp.Or(p.Name, p.Email), Origin: o, RunID: runID}
}

type (
	runKey       struct{}
	connectedKey struct{}
)

func AsConnectedAgent(ctx context.Context) context.Context {
	return context.WithValue(ctx, connectedKey{}, true)
}

func WithRun(ctx context.Context, runID string) context.Context {
	return context.WithValue(ctx, runKey{}, runID)
}

func RunIn(ctx context.Context) string {
	runID, _ := ctx.Value(runKey{}).(string)
	return runID
}

func In(ctx context.Context, p auth.Principal, runID string) Actor {
	inRun := RunIn(ctx)
	if connected, _ := ctx.Value(connectedKey{}).(bool); connected {
		inRun = ""
	}
	return Of(p, origin.From(ctx), cmp.Or(inRun, runID))
}

type Columns struct {
	Kind   string
	ID     pgtype.UUID
	Name   string
	Origin pgtype.Text
	Client pgtype.Text
	RunID  pgtype.UUID
}

func (a Actor) Columns() (Columns, error) {
	c := Columns{Kind: string(a.Kind), Name: a.Name}
	if err := c.ID.Scan(a.ID); err != nil {
		return Columns{}, fmt.Errorf("actor id: %w", err)
	}
	if a.RunID != "" {
		if err := c.RunID.Scan(a.RunID); err != nil {
			return Columns{}, fmt.Errorf("actor run id: %w", err)
		}
	}
	c.Origin, c.Client = a.Origin.Columns()
	return c, nil
}

func FromColumns(c Columns) Actor {
	return Actor{
		Kind: auth.PrincipalKind(c.Kind),
		ID:   c.ID.String(),
		Name: c.Name,
		Origin: origin.Origin{
			Kind:   origin.Kind(textOf(c.Origin)),
			Client: textOf(c.Client),
		},
		RunID: c.RunID.String(),
	}
}

func textOf(t pgtype.Text) string {
	if !t.Valid {
		return ""
	}
	return t.String
}

var clientNames = map[string]string{
	"claude-code":        "Claude Code",
	"claude code":        "Claude Code",
	"claude-ai":          "Claude",
	"cursor":             "Cursor",
	"cursor-vscode":      "Cursor",
	"opencode":           "OpenCode",
	"codex":              "Codex",
	"codex-mcp-client":   "Codex",
	"windsurf":           "Windsurf",
	"zed":                "Zed",
	"vscode":             "VS Code",
	"visual studio code": "VS Code",
}

func ClientName(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if name, ok := clientNames[strings.ToLower(trimmed)]; ok {
		return name
	}
	return trimmed
}

const ObserverName = "Observer"

func (a Actor) Label() string {
	switch {
	case a.observerRun():
		return ObserverName
	case a.named():
		return a.agentName()
	}
	return cmp.Or(a.Name, "Unknown")
}

func (a Actor) LongLabel() string {
	name := cmp.Or(a.Name, "Unknown")
	switch {
	case a.observerRun():
		return ObserverName + " for " + name
	case a.named():
		return a.agentName()
	case a.Origin.Kind == origin.MCP:
		return name + " (via " + cmp.Or(ClientName(a.Origin.Client), "MCP") + ")"
	}
	return name
}

type JSON struct {
	Kind      string         `json:"kind"`
	ID        string         `json:"id"`
	Name      string         `json:"name"`
	Origin    *string        `json:"origin"`
	Client    *string        `json:"client"`
	RunID     *string        `json:"run_id"`
	Label     string         `json:"label"`
	ActingFor *ActingForJSON `json:"acting_for"`
	Agent     *AgentJSON     `json:"agent"`
}

type ActingForJSON struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
	Name string `json:"name"`
}

type AgentJSON struct {
	Kind    string  `json:"kind"`
	Name    string  `json:"name"`
	Client  *string `json:"client"`
	Deleted bool    `json:"deleted,omitempty"`
}

func (a Actor) JSON() JSON {
	j := JSON{
		Kind:   string(a.Kind),
		ID:     a.ID,
		Name:   a.Name,
		Origin: nonEmpty(string(a.Origin.Kind)),
		RunID:  nonEmpty(a.RunID),
		Label:  a.Label(),
	}
	if a.Origin.Kind == origin.MCP {
		j.Client = nonEmpty(ClientName(a.Origin.Client))
	}
	if j.Agent = a.agent(); j.Agent != nil {
		j.ActingFor = &ActingForJSON{Kind: string(a.Kind), ID: a.ID, Name: cmp.Or(a.Name, "Unknown")}
	}
	return j
}

func (a Actor) observerRun() bool {
	return a.Agent.Kind == AgentBuiltin || a.Agent.Kind == "" && a.RunID != ""
}

func (a Actor) named() bool {
	switch a.Agent.Kind {
	case AgentCustom, AgentA2A, AgentServiceAccount, AgentMCP:
		return a.Agent.Name != ""
	}
	return false
}

func (a Actor) agentName() string {
	if a.Agent.Kind == AgentMCP {
		return ClientName(a.Agent.Name)
	}
	return a.Agent.Name
}

func (a Actor) agent() *AgentJSON {
	switch {
	case a.observerRun():
		return &AgentJSON{Kind: AgentBuiltin, Name: ObserverName}
	case a.named() && a.Agent.Kind == AgentMCP:
		return &AgentJSON{Kind: AgentMCP, Name: a.agentName(), Client: nonEmpty(ClientName(a.Origin.Client))}
	case a.named():
		return &AgentJSON{Kind: a.Agent.Kind, Name: a.Agent.Name, Deleted: a.Agent.Deleted}
	case a.Agent.Kind == AgentMCP:
		return a.mcpAgent()
	case a.Kind == auth.KindServiceAccount && a.Origin.Kind == origin.MCP:
		return &AgentJSON{Kind: AgentServiceAccount, Name: cmp.Or(a.Name, "Service account")}
	case a.Origin.Kind == origin.MCP:
		return a.mcpAgent()
	}
	return nil
}

func (a Actor) mcpAgent() *AgentJSON {
	client := ClientName(a.Origin.Client)
	return &AgentJSON{Kind: AgentMCP, Name: cmp.Or(client, "MCP"), Client: nonEmpty(client)}
}

func nonEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}
