package cli

import (
	"strings"

	"github.com/spf13/cobra"
)

const maxContextRefs = 20

type contextFlags struct {
	refs []string
}

func (c *contextFlags) add(cmd *cobra.Command) {
	cmd.Flags().StringArrayVar(&c.refs, "context", nil, "a typed reference the question carries, as dashboard:<id>, panel:<dashboard id>/<panel id>, observation:<id>, saved_search:<id>, datasource:<uid>, service:<name> or service:<datasource uid>/<name>, time_range:<from>..<to>, query:<datasource uid>/<language>/<query>, user:<user id>, agent:<observebase, connection or service account id> or run:<id of an automated run>; repeat it for more, at most 20")
}

func (c contextFlags) apply(payload map[string]any) error {
	if len(c.refs) == 0 {
		return nil
	}
	if len(c.refs) > maxContextRefs {
		return usagef("--context takes at most %d values", maxContextRefs)
	}
	refs := make([]map[string]string, 0, len(c.refs))
	for _, raw := range c.refs {
		ref, err := parseContextRef(raw)
		if err != nil {
			return err
		}
		refs = append(refs, ref)
	}
	payload["context"] = refs
	return nil
}

func parseContextRef(raw string) (map[string]string, error) {
	kind, rest, ok := strings.Cut(strings.TrimSpace(raw), ":")
	rest = strings.TrimSpace(rest)
	if !ok || rest == "" {
		return nil, usagef("--context %q must be <kind>:<reference>", raw)
	}
	switch kind {
	case "dashboard", "observation", "saved_search", "datasource", "user", "agent", "run":
		return map[string]string{"kind": kind, "id": rest}, nil
	case "panel":
		parent, id, ok := strings.Cut(rest, "/")
		if !ok || parent == "" || id == "" {
			return nil, usagef("--context panel takes <dashboard id>/<panel id>")
		}
		return map[string]string{"kind": kind, "id": id, "parent_id": parent}, nil
	case "service":
		return parseServiceRef(rest)
	case "query":
		return parseQueryRef(rest)
	case "time_range":
		from, to, ok := strings.Cut(rest, "..")
		if !ok || from == "" || to == "" {
			return nil, usagef("--context time_range takes <from>..<to>")
		}
		return map[string]string{"kind": kind, "from": from, "to": to}, nil
	}
	return nil, usagef("--context kind must be dashboard, panel, observation, saved_search, datasource, service, time_range, user, agent, query or run")
}

func parseQueryRef(rest string) (map[string]string, error) {
	parent, rest, ok := strings.Cut(rest, "/")
	language, text, nested := strings.Cut(rest, "/")
	if !ok || !nested || parent == "" || language == "" || strings.TrimSpace(text) == "" {
		return nil, usagef("--context query takes <datasource uid>/<language>/<query>")
	}
	return map[string]string{"kind": "query", "parent_id": parent, "language": language, "query": text}, nil
}

func parseServiceRef(rest string) (map[string]string, error) {
	parent, name, nested := strings.Cut(rest, "/")
	switch {
	case !nested:
		return map[string]string{"kind": "service", "id": rest}, nil
	case parent == "" || name == "":
		return nil, usagef("--context service takes <name> or <datasource uid>/<name>")
	}
	return map[string]string{"kind": "service", "id": name, "parent_id": parent}, nil
}
