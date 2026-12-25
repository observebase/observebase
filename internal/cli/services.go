package cli

import (
	"net/url"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
)

const maxServicePage = 250

type serviceListOptions struct {
	pageOptions
	search string
	owner  string
}

type serviceChangeOptions struct {
	owner string
	links []string
}

type serviceOwner struct {
	Kind  string `json:"kind"`
	ID    string `json:"id"`
	Name  string `json:"name"`
	Email string `json:"email"`
}

type serviceLink struct {
	Title string `json:"title"`
	URL   string `json:"url"`
}

type serviceRow struct {
	ID         string        `json:"id"`
	Name       string        `json:"name"`
	Owner      *serviceOwner `json:"owner"`
	Links      []serviceLink `json:"links"`
	LastSeenAt string        `json:"last_seen_at"`
}

type serviceListBody struct {
	Services   []serviceRow `json:"services"`
	NextCursor *string      `json:"next_cursor"`
	TotalCount *int         `json:"total_count"`
}

type serviceMapBody struct {
	Services     []serviceRow `json:"services"`
	Dependencies []struct {
		CallerID   string `json:"caller_id"`
		CalleeID   string `json:"callee_id"`
		LastSeenAt string `json:"last_seen_at"`
	} `json:"dependencies"`
	Truncated bool `json:"truncated"`
}

type serviceDetailBody struct {
	serviceRow
	Calls    []serviceRow `json:"calls"`
	CalledBy []serviceRow `json:"called_by"`
}

func (o *serviceOwner) label() string {
	if o == nil {
		return "-"
	}
	return text(o.Name)
}

func (s serviceRow) seen() string {
	if s.LastSeenAt == "" {
		return "-"
	}
	return when(s.LastSeenAt)
}

func (a *app) serviceDirectoryCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "services",
		Short: "List, map, add, change and delete the services of the directory, with their owners and links",
		Long:  "services reads and changes the service directory: every service that was added or seen in telemetry, its owner, its links and the services it calls.\nThe server looks for new services and calls about once an hour. `observebase datasources services` asks the datasources themselves.",
		Args:  groupArgs,
		RunE:  func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	cmd.AddCommand(a.servicesListCommand(), a.servicesGetCommand(), a.servicesMapCommand(), a.servicesOwnersCommand(), a.servicesCreateCommand(), a.servicesUpdateCommand(), a.servicesDeleteCommand())
	return cmd
}

func (a *app) servicesListCommand() *cobra.Command {
	opts := &a.serviceList
	cmd := &cobra.Command{
		Use:   "list [--search <text>] [--owner user:<id>|user_group:<id>]",
		Short: "List services by name, with their owner and when each was last seen",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := opts.check(); err != nil {
				return err
			}
			query := opts.query()
			for name, value := range map[string]string{"search": opts.search, "owner": opts.owner} {
				if value != "" {
					query.Set(name, value)
				}
			}
			c, err := a.newClient()
			if err != nil {
				return err
			}
			data, err := c.getPages(cmd.Context(), "services", query, opts.all)
			if err != nil {
				return err
			}
			out := a.output()
			return render(out, data, func(page serviceListBody) error {
				rows := make([][]string, 0, len(page.Services))
				for _, s := range page.Services {
					rows = append(rows, []string{text(s.ID), text(s.Name), s.Owner.label(), strconv.Itoa(len(s.Links)), s.seen()})
				}
				out.table([]string{"ID", "NAME", "OWNER", "LINKS", "LAST SEEN"}, rows)
				opts.footer(out, len(page.Services), page.TotalCount, page.NextCursor)
				return nil
			})
		},
	}
	addNumberedPageFlags(cmd, &opts.pageOptions, maxServicePage)
	cmd.Flags().StringVar(&opts.search, "search", "", "only services whose name contains this text")
	cmd.Flags().StringVar(&opts.owner, "owner", "", "only services of this owner: user:<id> or user_group:<id>")
	return cmd
}

func (a *app) readServices(cmd *cobra.Command, path string, query url.Values, show func(*output, []byte) error) error {
	c, err := a.newClient()
	if err != nil {
		return err
	}
	data, err := c.get(cmd.Context(), path, query)
	if err != nil {
		return err
	}
	return show(a.output(), data)
}

func (a *app) servicesGetCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "get <service-id>",
		Short: "Print a service: its owner, its links, what it calls and what calls it",
		Args:  exactArgs(1, "one service id"),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := parseID(args[0])
			if err != nil {
				return err
			}
			return a.readServices(cmd, "services/"+id, nil, func(out *output, data []byte) error {
				return render(out, data, func(s serviceDetailBody) error {
					rows := [][]string{{"NAME", text(s.Name)}, {"OWNER", s.Owner.label()}, {"LAST SEEN", s.seen()}}
					for _, link := range s.Links {
						rows = append(rows, []string{"LINK", text(link.Title) + " " + text(link.URL)})
					}
					for _, n := range s.Calls {
						rows = append(rows, []string{"CALLS", text(n.Name) + ", last seen " + n.seen()})
					}
					for _, n := range s.CalledBy {
						rows = append(rows, []string{"CALLED BY", text(n.Name) + ", last seen " + n.seen()})
					}
					out.table([]string{"FIELD", "VALUE"}, rows)
					return nil
				})
			})
		},
	}
}

func (a *app) servicesMapCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "map",
		Short: "Print which service calls which, most recently seen first",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return a.readServices(cmd, "services/map", nil, func(out *output, data []byte) error {
				return render(out, data, func(m serviceMapBody) error {
					names := map[string]string{}
					for _, s := range m.Services {
						names[s.ID] = text(s.Name)
					}
					rows := make([][]string, 0, len(m.Dependencies))
					for _, d := range m.Dependencies {
						rows = append(rows, []string{names[d.CallerID], names[d.CalleeID], when(d.LastSeenAt)})
					}
					out.table([]string{"CALLER", "CALLEE", "LAST SEEN"}, rows)
					if m.Truncated {
						out.notice("Only the %d most recently seen calls are listed.", len(m.Dependencies))
					}
					return nil
				})
			})
		},
	}
}

func (a *app) servicesOwnersCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "owners [text]",
		Short: "Find the users and user groups that can own a service",
		Args:  rangeArgs(0, 1, "at most one text to look for"),
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.readServices(cmd, "services/owners", url.Values{"search": args}, func(out *output, data []byte) error {
				return render(out, data, func(found struct {
					Owners []serviceOwner `json:"owners"`
				}) error {
					rows := make([][]string, 0, len(found.Owners))
					for _, o := range found.Owners {
						rows = append(rows, []string{text(o.Kind + ":" + o.ID), text(o.Name), text(o.Email)})
					}
					out.table([]string{"OWNER", "NAME", "EMAIL"}, rows)
					return nil
				})
			})
		},
	}
}

func addServiceChangeFlags(cmd *cobra.Command, opts *serviceChangeOptions) {
	cmd.Flags().StringVar(&opts.owner, "owner", "", "the owner: user:<id> or user_group:<id> from `observebase services owners`, or none")
	cmd.Flags().StringArrayVar(&opts.links, "link", nil, "a link as title=address; repeat it for each link, and give one empty value to remove them all")
}

func (o serviceChangeOptions) payload(cmd *cobra.Command) (map[string]any, error) {
	payload := map[string]any{}
	if cmd.Flags().Changed("owner") {
		kind, id, _ := strings.Cut(o.owner, ":")
		switch {
		case o.owner == "none":
			payload["owner"] = nil
		case (kind == "user" || kind == "user_group") && idPattern.MatchString(id):
			payload["owner"] = map[string]string{"kind": kind, "id": id}
		default:
			return nil, usagef("--owner must be user:<id>, user_group:<id> or none")
		}
	}
	if cmd.Flags().Changed("link") {
		links := []serviceLink{}
		for _, raw := range o.links {
			if raw == "" && len(o.links) == 1 {
				break
			}
			title, address, ok := strings.Cut(raw, "=")
			if !ok || title == "" || address == "" {
				return nil, usagef("--link must be title=address")
			}
			links = append(links, serviceLink{Title: title, URL: address})
		}
		payload["links"] = links
	}
	return payload, nil
}

func (a *app) reportService(data []byte, verb string) error {
	out := a.output()
	return render(out, data, func(s serviceRow) error {
		out.confirm("%s service %s (%s)", verb, text(s.Name), text(s.ID))
		return nil
	})
}

func (a *app) servicesCreateCommand() *cobra.Command {
	opts := &a.serviceCreate
	cmd := &cobra.Command{
		Use:     "create <name> [--owner user:<id>|user_group:<id>] [--link title=address]",
		Short:   "Add a service, by the name telemetry uses",
		Long:    "create adds a service to the directory, where everyone in the workspace can read it. It needs the Editor role.",
		Example: "  observebase services create checkout --owner user_group:<id> --link Runbook=https://wiki.example.com/checkout",
		Args:    exactArgs(1, "one service name"),
		RunE: func(cmd *cobra.Command, args []string) error {
			payload, err := opts.payload(cmd)
			if err != nil {
				return err
			}
			payload["name"] = args[0]
			c, err := a.newClient()
			if err != nil {
				return err
			}
			data, err := c.post(cmd.Context(), "services", payload)
			if err != nil {
				return err
			}
			return a.reportService(data, "Added")
		},
	}
	addServiceChangeFlags(cmd, opts)
	return cmd
}

func (a *app) servicesUpdateCommand() *cobra.Command {
	opts := &a.serviceUpdate
	cmd := &cobra.Command{
		Use:   "update <service-id> [--owner user:<id>|user_group:<id>|none] [--link title=address]",
		Short: "Change the owner or the links of a service",
		Long:  "update changes only what you give: --owner sets or removes the owner, and --link replaces every link, so repeat the ones to keep. It needs the Editor role.",
		Args:  exactArgs(1, "one service id"),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := parseID(args[0])
			if err != nil {
				return err
			}
			payload, err := opts.payload(cmd)
			if err != nil {
				return err
			}
			if len(payload) == 0 {
				return usagef("give --owner, --link or both")
			}
			c, err := a.newClient()
			if err != nil {
				return err
			}
			data, err := c.patch(cmd.Context(), "services/"+id, payload)
			if err != nil {
				return err
			}
			return a.reportService(data, "Updated")
		},
	}
	addServiceChangeFlags(cmd, opts)
	return cmd
}

func (a *app) servicesDeleteCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "delete <service-id>",
		Short: "Delete a service with its owner, links and calls",
		Long:  "delete removes the service from the directory. A service that telemetry still names comes back, without an owner or links, the next time the server looks. It needs the Editor role.",
		Args:  exactArgs(1, "one service id"),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := parseID(args[0])
			if err != nil {
				return err
			}
			c, err := a.newClient()
			if err != nil {
				return err
			}
			if _, err := c.delete(cmd.Context(), "services/"+id); err != nil {
				return err
			}
			if !a.json {
				a.output().confirm("Deleted service %s", text(id))
			}
			return nil
		},
	}
}
