package cli

import (
	"strconv"
	"strings"

	"github.com/spf13/cobra"
)

const limitPrefix = "limit."

type workspaceSettingsView struct {
	Slug     string `json:"slug"`
	Name     string `json:"name"`
	Settings []struct {
		Key         string  `json:"key"`
		Value       string  `json:"value"`
		Default     string  `json:"default"`
		Source      string  `json:"source"`
		Environment *string `json:"environment"`
	} `json:"settings"`
	Limits struct {
		Datasources     int     `json:"datasources"`
		AgentRunsPerDay int     `json:"agent_runs_per_day"`
		DailySpendUSD   float64 `json:"daily_spend_usd"`
	} `json:"limits"`
	CanChangeLimits bool `json:"can_change_limits"`
}

func (a *app) workspaceSettingsCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "settings",
		Short: "Show or change the workspace's settings and limits",
		Long:  "settings shows the workspace's name, its settings and the limits on it.\nA setting the server gives, from its environment or settings file, shows `Set by the server` and cannot be changed here.\n`settings set` and `settings reset` change them, and every change is audited.\nLimits are written as `limit.datasources`, `limit.agent_runs_per_day` and `limit.daily_spend_usd`, and 0 removes one.",
		Args:  noArgs,
		RunE:  a.runWorkspaceSettings,
	}
	cmd.AddCommand(a.workspaceSettingsSetCommand(), a.workspaceSettingsResetCommand())
	return cmd
}

func (a *app) workspaceSettingsSetCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "set <key> <value> [<key> <value>...]",
		Short: "Change settings or limits",
		Long:  "set changes one or more settings or limits, all together or not at all.\nWrite a value as the environment does: `72h` for a duration, `2.5` for dollars.",
		Args: func(cmd *cobra.Command, args []string) error {
			if len(args) == 0 || len(args)%2 != 0 {
				return usagef("%s takes pairs of a key and a value", cmd.CommandPath())
			}
			return nil
		},
		RunE: a.runWorkspaceSettingsSet,
	}
}

func (a *app) workspaceSettingsResetCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "reset <key> [<key>...]",
		Short: "Return settings to their defaults or remove limits",
		Long:  "reset returns each setting to its default and removes each limit.",
		Args:  rangeArgs(1, 64, "one or more keys"),
		RunE:  a.runWorkspaceSettingsReset,
	}
}

func (a *app) runWorkspaceSettings(cmd *cobra.Command, _ []string) error {
	c, err := a.newClient()
	if err != nil {
		return err
	}
	data, err := c.get(cmd.Context(), "workspace/settings", nil)
	if err != nil {
		return err
	}
	out := a.output()
	return render(out, data, func(v workspaceSettingsView) error { return showWorkspaceSettings(out, v) })
}

func showWorkspaceSettings(out *output, v workspaceSettingsView) error {
	out.fields([][2]string{{"Name", v.Name}, {"Slug", v.Slug}})
	rows := make([][]string, 0, len(v.Settings)+3)
	for _, s := range v.Settings {
		source := "Set here"
		switch s.Source {
		case "environment":
			source = "Set by the server"
			if s.Environment != nil {
				source += " (" + *s.Environment + ")"
			}
		case "default":
			source = "Default"
		}
		rows = append(rows, []string{s.Key, s.Value, source})
	}
	rows = append(rows,
		[]string{limitPrefix + "datasources", strconv.Itoa(v.Limits.Datasources), ""},
		[]string{limitPrefix + "agent_runs_per_day", strconv.Itoa(v.Limits.AgentRunsPerDay), ""},
		[]string{limitPrefix + "daily_spend_usd", strconv.FormatFloat(v.Limits.DailySpendUSD, 'f', -1, 64), ""},
	)
	out.table([]string{"Setting", "Value", "Source"}, rows)
	return nil
}

func (a *app) runWorkspaceSettingsSet(cmd *cobra.Command, args []string) error {
	changes := map[string]any{}
	for i := 0; i < len(args); i += 2 {
		if err := addChange(changes, args[i], &args[i+1]); err != nil {
			return err
		}
	}
	return a.sendWorkspaceSettings(cmd, changes)
}

func (a *app) runWorkspaceSettingsReset(cmd *cobra.Command, args []string) error {
	changes := map[string]any{}
	for _, key := range args {
		if err := addChange(changes, key, nil); err != nil {
			return err
		}
	}
	return a.sendWorkspaceSettings(cmd, changes)
}

func addChange(changes map[string]any, key string, value *string) error {
	if name, isLimit := strings.CutPrefix(key, limitPrefix); isLimit {
		limits, _ := changes["limits"].(map[string]any)
		if limits == nil {
			limits = map[string]any{}
			changes["limits"] = limits
		}
		if value == nil {
			limits[name] = nil
			return nil
		}
		number, err := strconv.ParseFloat(*value, 64)
		if err != nil {
			return usagef("%s takes a number, not %q", key, *value)
		}
		limits[name] = number
		return nil
	}
	settings, _ := changes["settings"].(map[string]any)
	if settings == nil {
		settings = map[string]any{}
		changes["settings"] = settings
	}
	if value == nil {
		settings[key] = nil
		return nil
	}
	settings[key] = *value
	return nil
}

func (a *app) sendWorkspaceSettings(cmd *cobra.Command, changes map[string]any) error {
	c, err := a.newClient()
	if err != nil {
		return err
	}
	data, err := c.patch(cmd.Context(), "workspace/settings", changes)
	if err != nil {
		return err
	}
	out := a.output()
	return render(out, data, func(v workspaceSettingsView) error {
		out.confirm("Changed the settings of %s", v.Name)
		return showWorkspaceSettings(out, v)
	})
}

func (a *app) workspaceRenameCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "rename <name>",
		Short: "Rename the workspace",
		Long:  "rename changes the workspace's name, 1 to 80 characters on one line.\nThe slug, which names its provisioning folder, does not change.",
		Args:  exactArgs(1, "the new name"),
		RunE:  a.runWorkspaceRename,
	}
}

func (a *app) runWorkspaceRename(cmd *cobra.Command, args []string) error {
	c, err := a.newClient()
	if err != nil {
		return err
	}
	data, err := c.patch(cmd.Context(), "workspace", map[string]string{"name": args[0]})
	if err != nil {
		return err
	}
	out := a.output()
	return render(out, data, func(v workspaceSettingsView) error {
		out.confirm("Renamed the workspace to %s", v.Name)
		return nil
	})
}
