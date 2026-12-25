package cli

import (
	"fmt"

	"github.com/spf13/cobra"
)

type secretKeyRotation struct {
	Version  int `json:"version"`
	Resealed struct {
		Datasources        int `json:"datasources"`
		MCPSources         int `json:"mcp_sources"`
		GrafanaConnections int `json:"grafana_connections"`
		Webhooks           int `json:"webhooks"`
		ModelProviders     int `json:"model_providers"`
		A2AAgents          int `json:"a2a_agents"`
		MailServers        int `json:"mail_servers"`
		Unreadable         int `json:"unreadable"`
	} `json:"resealed"`
}

func (a *app) workspaceCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "workspace",
		Short: "Administer the workspace",
		Long:  "workspace holds the verbs that administer the workspace itself.\nEvery verb needs an Admin key.",
		Args:  groupArgs,
		RunE:  func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	cmd.AddCommand(a.workspaceRotateSecretKeyCommand(), a.workspaceSettingsCommand(), a.workspaceRenameCommand())
	return cmd
}

func (a *app) workspaceRotateSecretKeyCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "rotate-secret-key",
		Short: "Make a new key for the workspace's stored credentials",
		Long:  "rotate-secret-key makes a new data key for this workspace and seals every stored credential again with it: datasource credentials, MCP source headers, Grafana connection tokens, webhook signing secrets, model provider keys and the mail server's password.\nNothing about the credentials changes, so no datasource, source, connection, webhook or provider needs to be edited, and the old key stays only to open anything a slow server wrote meanwhile.\nIt prints how many of each were sealed again, and how many could not be read and were left as they are.",
		Args:  noArgs,
		RunE:  a.runWorkspaceRotateSecretKey,
	}
}

func (a *app) runWorkspaceRotateSecretKey(cmd *cobra.Command, _ []string) error {
	c, err := a.newClient()
	if err != nil {
		return err
	}
	data, err := c.post(cmd.Context(), "workspace/secret-key/rotate", struct{}{})
	if err != nil {
		return err
	}
	out := a.output()
	return render(out, data, func(r secretKeyRotation) error {
		out.confirm("Rotated the workspace's secret key to version %d", r.Version)
		out.fields([][2]string{
			{"Datasources", fmt.Sprint(r.Resealed.Datasources)},
			{"MCP sources", fmt.Sprint(r.Resealed.MCPSources)},
			{"Grafana connections", fmt.Sprint(r.Resealed.GrafanaConnections)},
			{"Webhooks", fmt.Sprint(r.Resealed.Webhooks)},
			{"Model providers", fmt.Sprint(r.Resealed.ModelProviders)},
			{"A2A agents", fmt.Sprint(r.Resealed.A2AAgents)},
			{"Mail servers", fmt.Sprint(r.Resealed.MailServers)},
		})
		if r.Resealed.Unreadable > 0 {
			out.notice("%d stored credentials could not be read with OBSERVEBASE_SECRET_KEY and were left as they are.", r.Resealed.Unreadable)
		}
		return nil
	})
}
