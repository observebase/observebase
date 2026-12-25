package cli

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

type adminData struct {
	Name     string   `json:"name"`
	Email    string   `json:"email"`
	FromRole string   `json:"from_role"`
	ToRole   string   `json:"to_role"`
	Manual   bool     `json:"manual"`
	Source   string   `json:"source"`
	Sessions int      `json:"sessions"`
	Grants   int      `json:"grants"`
	KeyName  string   `json:"key_name"`
	Client   string   `json:"client"`
	UserName string   `json:"user_name"`
	Reason   string   `json:"reason"`
	Changed  []string `json:"changed"`
	Domain   string   `json:"domain"`
	UID      string   `json:"uid"`
	Title    string   `json:"title"`
	Object   struct {
		Kind string `json:"kind"`
	} `json:"object"`
	RequestedBy struct {
		Name string `json:"name"`
	} `json:"requested_by"`
	Host               string                     `json:"host"`
	From               string                     `json:"from"`
	To                 string                     `json:"to"`
	URLChanged         bool                       `json:"url_changed"`
	TokenChanged       bool                       `json:"token_changed"`
	AddressChanged     bool                       `json:"address_changed"`
	SettingsChanged    bool                       `json:"settings_changed"`
	CredentialsChanged bool                       `json:"credentials_changed"`
	Renamed            json.RawMessage            `json:"renamed"`
	Expiry             json.RawMessage            `json:"expiry"`
	DescriptionChanged bool                       `json:"description_changed"`
	Role               json.RawMessage            `json:"role"`
	TakesRuns          json.RawMessage            `json:"takes_runs"`
	TakesA2ATasks      json.RawMessage            `json:"takes_a2a_tasks"`
	Changes            map[string]json.RawMessage `json:"changes"`
}

func (d activityData) admin() adminData {
	var out adminData
	_ = json.Unmarshal(d.raw, &out)
	return out
}

func quotedName(kind, name string) string {
	if name == "" {
		return "a " + kind
	}
	return "the " + kind + ` "` + text(name) + `"`
}

func changeText(raw json.RawMessage) string {
	var pair struct {
		From json.RawMessage `json:"from"`
		To   json.RawMessage `json:"to"`
	}
	if err := json.Unmarshal(raw, &pair); err == nil && pair.From != nil {
		return valueText(pair.From) + " to " + valueText(pair.To)
	}
	return text(strings.Trim(string(raw), `"`))
}

func valueText(raw json.RawMessage) string {
	var list []json.RawMessage
	if err := json.Unmarshal(raw, &list); err == nil {
		return fmt.Sprint(len(list))
	}
	return text(strings.Trim(string(raw), `"`))
}

func changes(parts map[string]json.RawMessage, order ...string) string {
	var out []string
	for _, key := range order {
		if raw := parts[key]; len(raw) > 0 {
			out = append(out, strings.ReplaceAll(key, "_", " ")+" "+changeText(raw))
		}
	}
	return strings.Join(out, ", ")
}

func describeAdmin(e activityEvent) (string, bool) {
	d := e.Data.admin()
	if line, ok := describeAccess(e.Type, d); ok {
		return line, true
	}
	if line, ok := describeUsers(e.Type, d); ok {
		return line, true
	}
	if line, ok := describePublicLink(e.Type, d); ok {
		return line, true
	}
	if line, ok := describeAccessRequest(e.Type, d); ok {
		return line, true
	}
	if line, ok := describeDatasourceAccess(e.Type, d); ok {
		return line, true
	}
	return describeIntegration(e.Type, d)
}

func describeAccess(typ string, d adminData) (string, bool) {
	switch typ {
	case "user.role_changed":
		if d.Source != "" {
			return fmt.Sprintf("had the role of %s changed from %s to %s by the sign-in policy (%s)", text(d.Name), text(d.FromRole), text(d.ToRole), text(d.Source)), true
		}
		if !d.Manual {
			return fmt.Sprintf("cleared the role override of %s; the role is now %s (was %s)", text(d.Name), text(d.ToRole), text(d.FromRole)), true
		}
		return fmt.Sprintf("changed the role of %s from %s to %s", text(d.Name), text(d.FromRole), text(d.ToRole)), true
	case "user.signed_out_everywhere":
		return fmt.Sprintf("signed %s out everywhere (%d sessions, %d connected agents)", text(d.Name), d.Sessions, d.Grants), true
	case "service_account.created":
		return fmt.Sprintf("created %s (%s)", quotedName("service account", d.Name), changeText(d.Role)), true
	case "service_account.updated":
		parts := changes(map[string]json.RawMessage{"renamed": d.Renamed, "role": d.Role, "takes_runs": d.TakesRuns, "takes_a2a_tasks": d.TakesA2ATasks}, "renamed", "role", "takes_runs", "takes_a2a_tasks")
		if d.DescriptionChanged {
			parts = strings.Join(slices.DeleteFunc([]string{parts, "description"}, func(p string) bool { return p == "" }), ", ")
		}
		return "changed " + quotedName("service account", d.Name) + ": " + parts, true
	case "service_account.deleted":
		return "deleted " + quotedName("service account", d.Name), true
	case "service_account.key_created":
		return fmt.Sprintf("created the key %q for %s", text(d.KeyName), quotedName("service account", d.Name)), true
	case "service_account.key_updated":
		return fmt.Sprintf("changed the key %q of %s: %s", text(d.KeyName), quotedName("service account", d.Name), keyChanges(d)), true
	case "service_account.key_revoked":
		return fmt.Sprintf("revoked the key %q of %s", text(d.KeyName), quotedName("service account", d.Name)), true
	}
	return "", false
}

func keyChanges(d adminData) string {
	var parts []string
	if len(d.Renamed) > 0 {
		parts = append(parts, "renamed "+changeText(d.Renamed))
	}
	if len(d.Expiry) > 0 {
		var pair struct {
			From *string `json:"from"`
			To   *string `json:"to"`
		}
		_ = json.Unmarshal(d.Expiry, &pair)
		parts = append(parts, "expiry "+expiryText(pair.From)+" to "+expiryText(pair.To))
	}
	return strings.Join(parts, ", ")
}

func expiryText(at *string) string {
	if at == nil {
		return "never"
	}
	return text(*at)
}

func describeUsers(typ string, d adminData) (string, bool) {
	switch typ {
	case "user.invited":
		return fmt.Sprintf("invited %s as %s", text(d.Email), changeText(d.Role)), true
	case "user.invite_updated":
		return "changed the invite of " + text(d.Email) + ": " + changes(map[string]json.RawMessage{"role": d.Role}, "role"), true
	case "user.invite_withdrawn":
		return "withdrew the invite of " + text(d.Email), true
	case "user.provisioned":
		return "added " + text(d.Name) + " from the identity provider", true
	case "user.identity_changed":
		return "changed the " + strings.ReplaceAll(strings.Join(d.Changed, ", "), "_", " ") + " of " + text(d.Name) + " to what the identity provider says", true
	case "user.deactivated":
		return fmt.Sprintf("deactivated %s (%d sessions, %d connected agents)", text(d.Name), d.Sessions, d.Grants), true
	case "user.reactivated":
		return "reactivated " + text(d.Name), true
	case "user.removed":
		return "removed " + text(d.Name), true
	}
	return "", false
}

func describePublicLink(typ string, d adminData) (string, bool) {
	verb, ok := map[string]string{"public_link.created": "created", "public_link.updated": "changed the expiry of", "public_link.revoked": "revoked"}[typ]
	if !ok {
		return "", false
	}
	kind := "dashboard"
	if d.Object.Kind == "observation" {
		kind = "RCA"
	}
	return verb + " a public link to " + quotedName(kind, d.Title), true
}

func describeAccessRequest(typ string, d adminData) (string, bool) {
	object := quotedName("dashboard", d.Title)
	if d.Object.Kind == "observation" {
		object = quotedObservation(d.Title)
	}
	switch typ {
	case "access_request.opened":
		return "asked for comment access to " + object, true
	case "access_request.granted":
		who := text(d.RequestedBy.Name)
		if who == "" {
			who = "someone"
		}
		return "granted comment access to " + object + " asked for by " + who, true
	}
	return "", false
}

func describeDatasourceAccess(typ string, d adminData) (string, bool) {
	who := text(d.RequestedBy.Name)
	if who == "" {
		who = "someone"
	}
	switch typ {
	case "datasource_access.requested":
		return "asked Admins for read access to the datasource " + text(d.UID), true
	case "datasource_access.granted":
		return "granted read access to " + quotedName("datasource", d.Name) + " asked for by " + who + "; everyone can read it now", true
	case "datasource_access.declined":
		return "declined read access to " + quotedName("datasource", d.Name) + " asked for by " + who, true
	case "datasource_access.canceled":
		return "canceled their request for read access to " + quotedName("datasource", d.Name), true
	}
	return "", false
}

func describeIntegration(typ string, d adminData) (string, bool) {
	switch typ {
	case "webhook.created":
		return "created " + quotedName("webhook", d.Name) + " to " + text(d.Host), true
	case "webhook.updated":
		return changedText(quotedName("webhook", d.Name), d, "name", "host", "enabled", "event_types"), true
	case "webhook.secret_rotated":
		return "rotated the secret of " + quotedName("webhook", d.Name), true
	case "webhook.deleted":
		return "deleted " + quotedName("webhook", d.Name), true
	case "mcp_client.connected":
		return fmt.Sprintf("connected %s for %s", quotedName("agent", d.Client), text(d.UserName)), true
	case "mcp_client.disconnected":
		return fmt.Sprintf("disconnected %s of %s (%s)", quotedName("agent", d.Client), text(d.UserName), text(d.Reason)), true
	case "outbound_domain.added":
		return "allowed the outbound domain " + text(d.Domain), true
	case "outbound_domain.removed":
		return "removed the outbound domain " + text(d.Domain), true
	case "grafana_connection.created":
		return "connected Grafana " + text(d.Host) + " as " + quotedName("connection", d.Name), true
	case "grafana_connection.updated":
		return changedText(quotedName("Grafana connection", d.Name), d, "name", "host"), true
	case "grafana_connection.deleted":
		return "removed " + quotedName("Grafana connection", d.Name), true
	}
	return describeDatasource(typ, d)
}

func describeDatasource(typ string, d adminData) (string, bool) {
	switch typ {
	case "datasource.created":
		return "added " + quotedName("datasource", d.Name) + " at " + text(d.Host), true
	case "datasource.updated":
		return changedText(quotedName("datasource", d.Name), d, "name", "host"), true
	case "datasource.audience_changed":
		return "changed the audience of " + quotedName("datasource", d.Name) + " from " + text(d.From) + " to " + text(d.To), true
	case "datasource.deleted":
		return "deleted " + quotedName("datasource", d.Name), true
	}
	return "", false
}

func changedText(subject string, d adminData, order ...string) string {
	out := "changed " + subject
	if parts := changes(d.Changes, order...); parts != "" {
		out += ": " + parts
	}
	return out + secretNote(d)
}

func secretNote(d adminData) string {
	var notes []string
	if d.TokenChanged {
		notes = append(notes, "token replaced")
	}
	if d.CredentialsChanged {
		notes = append(notes, "credentials replaced")
	}
	if !d.TokenChanged && (d.URLChanged || d.AddressChanged) {
		notes = append(notes, "address changed")
	}
	if d.SettingsChanged {
		notes = append(notes, "settings changed")
	}
	if len(notes) == 0 {
		return ""
	}
	return " (" + strings.Join(notes, ", ") + ")"
}
