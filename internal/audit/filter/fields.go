package filter

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/observebase/observebase/internal/kql"
)

type Type string

const (
	TypeText   Type = "text"
	TypeEnum   Type = "enum"
	TypeInt    Type = "int"
	TypeUUID   Type = "uuid"
	TypeIP     Type = "ip"
	TypeDate   Type = "date"
	TypeTarget Type = "target"
)

type Field struct {
	Name        string
	Aliases     []string
	Type        Type
	Description string
	Values      []string
	column      string
	email       emailMatch
}

type emailMatch int

const (
	emailNone emailMatch = iota
	emailOrName
	emailOnly
)

const (
	durationField  = "duration_ms"
	occurredField  = "occurred_at"
	targetFieldKey = "target"
)

var (
	categoryValues   = []string{"auth", "access", "content", "conversation", "agent", "query", "admin", "system"}
	outcomeValues    = []string{"success", "denied", "failed", "unknown"}
	actorKindValues  = []string{"user", "service_account", "anonymous", "system"}
	initiatorValues  = []string{"user", "agent", "system"}
	authMethodValues = []string{"session", "cli_session", "api_key", "oauth", "public_link", "none"}
	originValues     = []string{"web", "cli", "mcp", "api", "agent", "job", "provision", "unknown"}
)

var fieldList = []Field{
	{Name: occurredField, Type: TypeDate, column: occurredField, Description: "When the event happened, as an RFC 3339 time or a date"},
	{Name: "id", Type: TypeUUID, column: "id", Description: "Event id"},
	{Name: "category", Type: TypeEnum, column: "category", Values: categoryValues, Description: "Kind of action: auth, access, content, conversation, agent, query, admin or system"},
	{Name: "action", Type: TypeText, column: "action", Description: "What was attempted, such as dashboard.update; end with * for a prefix such as dashboard.*"},
	{Name: "outcome", Type: TypeEnum, column: "outcome", Values: outcomeValues, Description: "success, denied, failed or unknown (a redirect or an unconfirmed commit)"},
	{Name: "reason", Type: TypeText, column: "reason", Description: "API error code of a refusal or failure, such as forbidden_role"},
	{Name: "status", Type: TypeInt, column: "status", Description: "HTTP status of the request"},
	{Name: durationField, Aliases: []string{"duration"}, Type: TypeInt, column: durationField, Description: "How long the action took, in milliseconds"},
	{Name: "actor_kind", Aliases: []string{"actor.kind"}, Type: TypeEnum, column: "actor_kind", Values: actorKindValues, Description: "Whose permissions were used: user, service_account, anonymous or system"},
	{Name: "actor_id", Aliases: []string{"actor.id"}, Type: TypeUUID, column: "actor_id", Description: "Id of the user or service account"},
	{Name: "actor_name", Aliases: []string{"actor", "actor.name"}, Type: TypeText, column: "actor_name", Description: "Name of the actor when the event happened; the short name actor also matches the actor's current email address"},
	{Name: "actor_email", Aliases: []string{"actor.email"}, Type: TypeText, column: "actor_id", email: emailOnly, Description: "Current email address of the user who acted, read from the user and never stored in the event; service accounts have none"},
	{Name: "actor_role", Aliases: []string{"actor.role"}, Type: TypeText, column: "actor_role", Description: "Role of the actor when the event happened"},
	{Name: "initiator", Type: TypeEnum, column: "initiator", Values: initiatorValues, Description: "Who started it: user, agent or system"},
	{Name: "agent_id", Type: TypeUUID, column: "agent_id", Description: "Id of the agent that acted"},
	{Name: "agent_name", Type: TypeText, column: "agent_name", Description: "Name of the agent that acted"},
	{Name: "run_id", Aliases: []string{"run"}, Type: TypeUUID, column: "run_id", Description: "Agent run that made the event"},
	{Name: "auth_method", Type: TypeEnum, column: "auth_method", Values: authMethodValues, Description: "How the caller proved who they are: session, cli_session, api_key, oauth, public_link or none"},
	{Name: "credential_id", Type: TypeText, column: "credential_id", Description: "Id of the session, key, grant or public link used, never the secret"},
	{Name: "origin", Type: TypeEnum, column: "origin", Values: originValues, Description: "Where it came from: web, cli, mcp, api, agent (a run's own tool calls), job, provision or unknown (an event whose origin was never recorded)"},
	{Name: "origin_client", Type: TypeText, column: "origin_client", Description: "Name of the connected client"},
	{Name: "tool", Type: TypeText, column: "tool", Description: "MCP or agent tool name"},
	{Name: "client_ip", Aliases: []string{"ip"}, Type: TypeIP, column: "client_ip", Description: "Address of the caller; accepts an address or a CIDR such as 10.4.0.0/16"},
	{Name: "user_agent", Type: TypeText, column: "user_agent", Description: "User agent header of the request"},
	{Name: "request_id", Aliases: []string{"request"}, Type: TypeUUID, column: "request_id", Description: "Request id, also returned as X-Request-Id"},
	{Name: "trace_id", Type: TypeText, column: "trace_id", Description: "Trace id of the request, when one was sent"},
	{Name: "http_method", Type: TypeText, column: "http_method", Description: "HTTP method of the request"},
	{Name: "route", Type: TypeText, column: "route", Description: "Route template of the request"},
	{Name: targetFieldKey, Type: TypeTarget, Description: "What the event was about as kind/id, such as dashboard/8f3c; kind alone and kind/id* also work"},
	{Name: "target_kind", Aliases: []string{"target.kind"}, Type: TypeText, column: "target_kind", Description: "Kind of the target, such as dashboard"},
	{Name: "target_id", Aliases: []string{"target.id"}, Type: TypeText, column: "target_id", Description: "Id of the target"},
	{Name: "target_name", Aliases: []string{"target.name"}, Type: TypeText, column: "target_name", Description: "Name of the target when the event happened"},
	{Name: "folder_id", Type: TypeUUID, column: "folder_id", Description: "Folder the target lives in"},
	{Name: "dashboard_id", Type: TypeUUID, column: "dashboard_id", Description: "Dashboard the event touched"},
	{Name: "observation_id", Type: TypeUUID, column: "observation_id", Description: "Observation the event touched"},
	{Name: "thread_id", Type: TypeUUID, column: "thread_id", Description: "Comment thread the event touched"},
	{Name: "chat_id", Type: TypeUUID, column: "chat_id", Description: "Chat the event touched"},
	{Name: "datasource_uid", Aliases: []string{"datasource"}, Type: TypeText, column: "datasource_uid", Description: "Datasource a query ran on"},
	{Name: "server_id", Type: TypeText, column: "server_id", Description: "Server replica that recorded the event"},
	{Name: "server_version", Type: TypeText, column: "server_version", Description: "Build of the server that recorded the event"},
}

var eventColumns = []string{
	"id", "seq", "occurred_at", "category", "action", "outcome", "reason", "status", "duration_ms",
	"actor_kind", "actor_id", "actor_name", "actor_role", "initiator", "agent_id", "agent_name", "run_id",
	"auth_method", "credential_id", "origin", "origin_client", "tool", "client_ip", "user_agent",
	"request_id", "trace_id", "http_method", "route", "target_kind", "target_id", "target_name",
	"folder_id", "dashboard_id", "observation_id", "thread_id", "chat_id", "datasource_uid", "data",
	"server_id", "server_version",
}

var (
	fieldIndex = withEmailMatching(indexFields(fieldList))
	fieldNames = knownNames(fieldList)
)

func Fields() []Field {
	out := make([]Field, len(fieldList))
	for i, f := range fieldList {
		f.Values = slices.Clone(f.Values)
		f.Aliases = slices.Clone(f.Aliases)
		out[i] = f
	}
	return out
}

func indexFields(list []Field) map[string]*Field {
	index := make(map[string]*Field, 3*len(list))
	for i := range list {
		f := &list[i]
		index[f.Name] = f
		for _, alias := range f.Aliases {
			index[alias] = f
		}
	}
	return index
}

func withEmailMatching(index map[string]*Field) map[string]*Field {
	either := *index["actor_name"]
	either.email = emailOrName
	index["actor"] = &either
	return index
}

func knownNames(list []Field) []string {
	var names []string
	for _, f := range list {
		names = append(names, f.Name)
		names = append(names, f.Aliases...)
	}
	return names
}

func lookupField(name string) (*Field, bool) {
	f, ok := fieldIndex[strings.ToLower(name)]
	return f, ok
}

func (f Field) Groupable() bool {
	return f.groupable()
}

func (f *Field) groupable() bool {
	return f.Type != TypeTarget && f.email != emailOnly
}

func (f *Field) textExpr() string {
	switch f.Type {
	case TypeIP:
		return "host(" + f.column + ")"
	case TypeTarget:
		return "concat(target_kind, chr(47) || target_id)"
	case TypeText:
		return f.column
	default:
		return f.column + "::text"
	}
}

func (f *Field) nullColumn() string {
	if f.Type == TypeTarget {
		return "target_kind"
	}
	return f.column
}

func kqlFields() kql.Fields {
	kinds := map[Type]kql.FieldKind{TypeInt: kql.Number, TypeDate: kql.Date, TypeIP: kql.IP}
	out := make(kql.Fields, len(fieldIndex))
	for name, f := range fieldIndex {
		kind, ok := kinds[f.Type]
		if !ok {
			kind = kql.Keyword
		}
		out[name] = kind
	}
	return out
}

func Known(name string) bool {
	if strings.Contains(name, "*") {
		return len(matchingFields(name)) > 0
	}
	_, ok := lookupField(name)
	return ok
}

func matchingFields(pattern string) []*Field {
	var out []*Field
	for i := range fieldList {
		f := &fieldList[i]
		if f.Type != TypeTarget && globMatch(pattern, f.Name) {
			out = append(out, f)
		}
	}
	return out
}

func globMatch(pattern, name string) bool {
	parts := strings.Split(pattern, "*")
	if len(parts) == 1 {
		return pattern == name
	}
	if !strings.HasPrefix(name, parts[0]) || !strings.HasSuffix(name, parts[len(parts)-1]) {
		return false
	}
	name = name[len(parts[0]):]
	for _, part := range parts[1 : len(parts)-1] {
		at := strings.Index(name, part)
		if at < 0 {
			return false
		}
		name = name[at+len(part):]
	}
	return len(name) >= len(parts[len(parts)-1])
}

func nearest(name string, candidates []string) string {
	name = strings.ToLower(name)
	for _, c := range candidates {
		if len(name) >= 3 && strings.HasPrefix(c, name) {
			return c
		}
	}
	limit := max(1, len(name)/3)
	best, bestDistance := "", limit+1
	for _, c := range candidates {
		if d := editDistance(name, c); d < bestDistance {
			best, bestDistance = c, d
		}
	}
	return best
}

func editDistance(a, b string) int {
	prev := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur := make([]int, len(b)+1)
		cur[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev = cur
	}
	return prev[len(b)]
}

const maxFieldSuggestions = 3

func nearestFields(name string, candidates []string) []string {
	name = strings.ToLower(name)
	flat := strings.NewReplacer(".", "_").Replace(name)
	dotted := strings.Contains(name, ".")
	type ranked struct {
		name     string
		distance int
		style    int
	}
	var nearby []ranked
	add := func(c string, distance int) {
		style := 0
		if strings.Contains(c, ".") != dotted {
			style = 1
		}
		nearby = append(nearby, ranked{c, distance, style})
	}
	for _, c := range candidates {
		flatC := strings.ReplaceAll(c, ".", "_")
		if len(flat) >= 3 && strings.HasPrefix(flatC, flat) {
			add(c, 0)
		} else if d := editDistance(flat, flatC); d <= max(2, len(flat)/4) {
			add(c, d)
		}
	}
	if root, _, found := strings.Cut(flat, "_"); found && len(nearby) == 0 {
		for _, c := range candidates {
			if strings.HasPrefix(strings.ReplaceAll(c, ".", "_"), root+"_") {
				add(c, 1)
			}
		}
	}
	slices.SortStableFunc(nearby, func(a, b ranked) int {
		return cmp.Or(cmp.Compare(a.distance, b.distance), cmp.Compare(a.style, b.style))
	})
	out := make([]string, 0, maxFieldSuggestions)
	named := map[string]bool{}
	for _, r := range nearby {
		if f, ok := fieldIndex[r.name]; ok && !named[f.Name] && len(out) < maxFieldSuggestions {
			named[f.Name] = true
			out = append(out, r.name)
		}
	}
	return out
}

func unknownFieldMessage(name string) string {
	suggestions := nearestFields(name, fieldNames)
	switch len(suggestions) {
	case 0:
		return fmt.Sprintf("unknown field %q", name)
	case 1:
		return fmt.Sprintf("unknown field %q; did you mean %q?", name, suggestions[0])
	}
	last := len(suggestions) - 1
	quoted := make([]string, last)
	for i, s := range suggestions[:last] {
		quoted[i] = strconv.Quote(s)
	}
	return fmt.Sprintf("unknown field %q; did you mean %s or %q?", name, strings.Join(quoted, ", "), suggestions[last])
}
