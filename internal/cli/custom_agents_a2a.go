package cli

import (
	"github.com/spf13/cobra"
)

type a2aAgentFlags struct {
	cardURL      string
	name         string
	auth         string
	secretStdin  bool
	clientID     string
	role         string
	writeMode    string
	allowPrivate bool
	datasources  []string
	folders      []string
	tellUsers    []string
	tellTeams    []string
}

type a2aAgentRow struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	A2A  *struct {
		Binding     string `json:"binding"`
		EndpointURL string `json:"endpoint_url"`
	} `json:"a2a"`
}

func (a *app) agentsAddCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "add --a2a <card url> [flags]",
		Short: "Add an outside agent that speaks A2A from its agent card",
		Long: "add fetches the agent card through the outbound domain allowlist and saves the agent with the first interface over JSONRPC or HTTP+JSON.\n" +
			"The card URL can be the card itself or the agent's base URL, and the name defaults to the one on the card.\n" +
			"The secret is read from standard input, sealed with the workspace's data key and never printed.\n" +
			"It needs an Admin key, and no agent or MCP tool can add an agent.",
		Example: "  observebase agents add --a2a https://triage.example.com\n" +
			"  printf '%s' \"$TOKEN\" | observebase agents add --a2a https://triage.example.com --auth bearer --secret-stdin --role editor --write-mode direct",
		Args: noArgs,
		RunE: a.runAgentsAdd,
	}
	f := &a.agentA2A
	flags := cmd.Flags()
	flags.StringVar(&f.cardURL, "a2a", "", "the agent card's URL, or the agent's base URL")
	flags.StringVar(&f.name, "name", "", "the name, 1 to 120 characters, unique ignoring case; default the card's name")
	flags.StringVar(&f.auth, "auth", "", "how the server signs its calls: bearer, api_key or oauth2_client_credentials; none by default")
	flags.BoolVar(&f.secretStdin, "secret-stdin", false, "read the token, API key or OAuth client secret from standard input")
	flags.StringVar(&f.clientID, "client-id", "", "the OAuth client id, with --auth oauth2_client_credentials")
	flags.StringVar(&f.role, "role", "", "the role the agent acts with: viewer (default), editor or admin")
	flags.StringVar(&f.writeMode, "write-mode", "", "propose (default) to propose its dashboard changes, or direct to save them at once")
	flags.BoolVar(&f.allowPrivate, "allow-private", false, "let the server reach the agent at a private address or over plain http")
	flags.StringSliceVar(&f.datasources, "datasource", nil, "the datasource uids its runs may read, comma separated or repeated")
	flags.StringSliceVar(&f.folders, "folder", nil, "the folder ids its runs may read, comma separated or repeated")
	flags.StringSliceVar(&f.tellUsers, "tell-user", nil, "the user ids its answers are for")
	flags.SetNormalizeFunc(tellTeamIsTellUserGroup)
	flags.StringSliceVar(&f.tellTeams, "tell-user-group", nil, "the user group ids its answers are for")
	return cmd
}

func (a *app) runAgentsAdd(cmd *cobra.Command, _ []string) error {
	f := a.agentA2A
	if f.cardURL == "" {
		return usagef("--a2a <card url> is required")
	}
	if (f.auth != "") != f.secretStdin {
		return usagef("--auth and --secret-stdin go together")
	}
	payload := map[string]any{"protocol": "a2a", "card_url": f.cardURL}
	flags := cmd.Flags()
	for flag, entry := range map[string]struct {
		key   string
		value string
	}{"name": {"name", f.name}, "auth": {"auth_kind", f.auth}, "client-id": {"client_id", f.clientID}, "role": {"role", f.role}, "write-mode": {"write_mode", f.writeMode}} {
		if flags.Changed(flag) {
			payload[entry.key] = entry.value
		}
	}
	if f.allowPrivate {
		payload["allow_private"] = true
	}
	for flag, entry := range map[string]struct {
		key  string
		list []string
	}{"datasource": {"datasource_uids", f.datasources}, "folder": {"folder_ids", f.folders}, "tell-user": {"tell_user_ids", f.tellUsers}, "tell-user-group": {"tell_team_ids", f.tellTeams}} {
		if flags.Changed(flag) {
			payload[entry.key] = entry.list
		}
	}
	if f.secretStdin {
		stdinUsed := false
		secret, err := a.readDatasourceSecret(cmd.Context(), "-", &stdinUsed)
		if err != nil {
			return err
		}
		payload["secret"] = secret
	}
	c, err := a.newClient()
	if err != nil {
		return err
	}
	data, err := c.post(cmd.Context(), "custom-agents", payload)
	if err != nil {
		return err
	}
	out := a.output()
	return render(out, data, func(added a2aAgentRow) error {
		out.notice("Added A2A agent %s", text(added.ID))
		out.line("%s", text(added.Name))
		if added.A2A != nil {
			out.line("%s at %s", text(added.A2A.Binding), text(added.A2A.EndpointURL))
		}
		return nil
	})
}
