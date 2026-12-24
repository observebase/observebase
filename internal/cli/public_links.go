package cli

import (
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"
)

type publicLinkCreator struct {
	Kind string `json:"kind"`
	Name string `json:"name"`
	actorText
}

type publicLinkRow struct {
	ID             string            `json:"id"`
	Revision       int               `json:"revision"`
	Prefix         string            `json:"prefix"`
	Label          string            `json:"label"`
	Variables      string            `json:"variables"`
	ExpiresAt      *string           `json:"expires_at"`
	CreatedBy      publicLinkCreator `json:"created_by"`
	LastViewedAt   *string           `json:"last_viewed_at"`
	State          string            `json:"state"`
	UnusableReason *string           `json:"unusable_reason"`
}

type publicLinkList struct {
	PublicLinks []publicLinkRow `json:"public_links"`
}

type createdPublicLink struct {
	Link publicLinkRow `json:"link"`
	URL  string        `json:"url"`
}

var relativeExpiry = regexp.MustCompile(`^([1-9][0-9]{0,5})([mhd])$`)

func parseExpiry(raw string, now time.Time) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	if _, err := time.Parse(time.RFC3339, raw); err == nil {
		return raw, nil
	}
	if match := relativeExpiry.FindStringSubmatch(raw); match != nil {
		count, _ := strconv.Atoi(match[1])
		return now.Add(time.Duration(count) * atUnits[match[2]]).UTC().Format(time.RFC3339), nil
	}
	return "", usagef("--expires %q is not a time; use a span from now with m, h or d such as 7d, or an RFC 3339 time such as 2026-12-01T00:00:00Z", text(raw))
}

func (r publicLinkRow) expires() string {
	if r.ExpiresAt == nil {
		return "never"
	}
	return when(*r.ExpiresAt)
}

func (r publicLinkRow) lastViewed() string {
	if r.LastViewedAt == nil {
		return "-"
	}
	return when(*r.LastViewedAt)
}

func (r publicLinkRow) status() string {
	if r.UnusableReason != nil && r.State != "expired" {
		return "not usable (" + text(*r.UnusableReason) + ")"
	}
	return text(r.State)
}

func (r publicLinkRow) creator() string {
	if r.CreatedBy.Label != "" {
		return text(r.CreatedBy.String())
	}
	return text(r.CreatedBy.Name)
}

func orNone(s string) string {
	if s == "" {
		return "-"
	}
	return text(s)
}

func (a *app) publicLinksCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "public-links",
		Short: "Create, list and revoke the public links of a dashboard",
		Long:  "public-links manages the addresses that open a dashboard read only for anyone who has them, with no sign-in.\nEach command needs Manage on the dashboard's folder; a key has it as an Admin or on a folder it created.\nA dashboard in My Dashboards or in a folder only Admins can read takes no links.",
		Args:  groupArgs,
		RunE:  func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	cmd.AddCommand(a.publicLinksListCommand(), a.publicLinksCreateCommand(), a.publicLinksUpdateCommand(), a.publicLinksRevokeCommand())
	return cmd
}

func (a *app) publicLinksListCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "list <dashboard-id>",
		Short: "List the public links of a dashboard, newest first",
		Long:  "list prints each link's id, the first characters of its address, label, variables mode, expiry, status, last view and creator.\nThe addresses themselves are never shown again after a link is created.",
		Args:  exactArgs(1, "one dashboard id"),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := parseID(args[0])
			if err != nil {
				return err
			}
			return a.observationCall(cmd, http.MethodGet, "dashboards/"+id+"/public-links", nil, func(out *output, data []byte) error {
				listed, err := decode[publicLinkList](data)
				if err != nil {
					return err
				}
				if len(listed.PublicLinks) == 0 {
					out.notice("No public links yet")
					return nil
				}
				rows := make([][]string, 0, len(listed.PublicLinks))
				for _, l := range listed.PublicLinks {
					rows = append(rows, []string{text(l.ID), text(l.Prefix), orNone(l.Label), text(l.Variables), l.expires(), l.status(), l.lastViewed(), l.creator()})
				}
				out.table([]string{"ID", "PREFIX", "LABEL", "VARIABLES", "EXPIRES", "STATUS", "LAST VIEWED", "CREATED BY"}, rows)
				return nil
			})
		},
	}
}

func (a *app) publicLinksCreateCommand() *cobra.Command {
	var label, variables, expires string
	var vars []string
	cmd := &cobra.Command{
		Use:   "create <dashboard-id> [--label <text>] [--variables frozen|free] [--var <name=value>]... [--expires <span or time>]",
		Short: "Create a public link to a dashboard and print its address once",
		Long:  "create makes an address that opens the dashboard's latest version read only, with no sign-in, and prints it to standard output.\nThe address is shown only now, because the server keeps only a hash of it.\nWith --variables frozen, the default, the link always uses the --var values and each variable's default otherwise; with free, viewers choose among each variable's options, and every --var value must be one of them.",
		Example: "  observebase dashboards public-links create <dashboard-id> --label \"Wall screen\" --expires 30d\n" +
			"  observebase dashboards public-links create <dashboard-id> --variables free --var env=prod",
		Args: exactArgs(1, "one dashboard id"),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := parseID(args[0])
			if err != nil {
				return err
			}
			if variables != "frozen" && variables != "free" {
				return usagef("--variables must be frozen or free, not %q", text(variables))
			}
			payload := map[string]any{"variables": variables}
			if label != "" {
				payload["label"] = label
			}
			if len(vars) > 0 {
				values, err := variableValues(vars)
				if err != nil {
					return err
				}
				payload["selections"] = values
			}
			at, err := parseExpiry(expires, time.Now())
			if err != nil {
				return err
			}
			if at != "" {
				payload["expires_at"] = at
			}
			return a.observationCall(cmd, http.MethodPost, "dashboards/"+id+"/public-links", payload, printCreatedLink("observebase dashboards public-links revoke"))
		},
	}
	flags := cmd.Flags()
	flags.StringVar(&label, "label", "", "what the link is for, up to 80 characters")
	flags.StringVar(&variables, "variables", "frozen", "frozen keeps the --var values; free lets viewers choose among each variable's options")
	flags.StringArrayVar(&vars, "var", nil, "a variable value as name=value; repeat it for more values")
	flags.StringVar(&expires, "expires", "", "when the link stops working: a span from now such as 7d or 12h, or an RFC 3339 time; default never")
	return cmd
}

func printCreatedLink(revoke string) func(*output, []byte) error {
	return func(out *output, data []byte) error {
		created, err := decode[createdPublicLink](data)
		if err != nil {
			return err
		}
		out.notice("Created public link %s, expires %s", text(created.Link.ID), created.Link.expires())
		out.line("%s", text(created.URL))
		out.notice("The address is shown only now; copy it. Revoke the link with `%s`.", revoke)
		return nil
	}
}

const updateExpiresHelp = "when the link stops working: a span from now such as 7d or 12h, an RFC 3339 time, or never"

func (a *app) updateLinkCommand(use, short, collection, example string) *cobra.Command {
	var expires string
	cmd := &cobra.Command{
		Use:     use,
		Short:   short,
		Long:    "update changes when the link stops working and keeps its address.\nA later time, or never, makes an expired link open again.",
		Example: example,
		Args:    exactArgs(2, "one id and one link id"),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := parseID(args[0])
			if err != nil {
				return err
			}
			linkID, err := parseID(args[1])
			if err != nil {
				return err
			}
			var at any
			if strings.TrimSpace(expires) != "never" {
				stamp, err := parseExpiry(expires, time.Now())
				if err != nil {
					return err
				}
				if stamp == "" {
					return usagef("--expires is required; give a span such as 7d, an RFC 3339 time, or never")
				}
				at = stamp
			}
			return a.observationCall(cmd, http.MethodPatch, collection+"/"+id+"/public-links/"+linkID, map[string]any{"expires_at": at}, func(out *output, data []byte) error {
				changed, err := decode[publicLinkRow](data)
				if err != nil {
					return err
				}
				out.confirm("Changed public link %s, expires %s", text(changed.ID), changed.expires())
				return nil
			})
		},
	}
	cmd.Flags().StringVar(&expires, "expires", "", updateExpiresHelp)
	return cmd
}

func (a *app) publicLinksUpdateCommand() *cobra.Command {
	return a.updateLinkCommand("update <dashboard-id> <link-id> --expires <span, time or never>", "Change when a public link of a dashboard expires", "dashboards",
		"  observebase dashboards public-links update <dashboard-id> <link-id> --expires 30d\n  observebase dashboards public-links update <dashboard-id> <link-id> --expires never")
}

func (a *app) rcaLinksUpdateCommand() *cobra.Command {
	return a.updateLinkCommand("update <observation-id> <link-id> --expires <span, time or never>", "Change when a public link of an RCA revision expires", "observations",
		"  observebase o rca-links update <observation-id> <link-id> --expires 7d")
}

func (a *app) publicLinksRevokeCommand() *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:   "revoke <dashboard-id> <link-id> --yes",
		Short: "Revoke a public link of a dashboard",
		Long:  "revoke deletes the link, so its address stops working at once for everyone who has it.\nIt cannot be undone, so --yes is required; create a new link to share the dashboard again.",
		Args:  exactArgs(2, "one dashboard id and one link id"),
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.revokeLink(cmd, args, yes, "dashboards")
		},
	}
	cmd.Flags().BoolVar(&yes, "yes", false, "confirm that the link's address stops working for everyone")
	return cmd
}

func (a *app) revokeLink(cmd *cobra.Command, args []string, yes bool, collection string) error {
	id, err := parseID(args[0])
	if err != nil {
		return err
	}
	linkID, err := parseID(args[1])
	if err != nil {
		return err
	}
	if !yes {
		return usagef("revoking %s stops its address for everyone and cannot be undone; rerun with --yes", linkID)
	}
	c, err := a.newClient()
	if err != nil {
		return err
	}
	if _, err := c.delete(cmd.Context(), collection+"/"+id+"/public-links/"+linkID); err != nil {
		return err
	}
	if !a.json {
		a.output().confirm("Revoked public link %s", text(linkID))
	}
	return nil
}

func revisionArg(raw string) (string, error) {
	revision, err := strconv.Atoi(raw)
	if err != nil || revision < 1 {
		return "", usagef("%q is not a revision; a revision is a positive number", text(raw))
	}
	return strconv.Itoa(revision), nil
}

func (a *app) rcaLinksCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "rca-links",
		Short: "Create, list and revoke the public links of a published RCA revision",
		Long:  "rca-links manages the addresses that open one published RCA revision read only for anyone who has them, with no sign-in.\nA link shows the frozen revision and never runs a query.\nEach command needs Manage on the observation's folder; an observation in My Dashboards or in a folder only Admins can read takes no links.",
		Args:  groupArgs,
		RunE:  func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	cmd.AddCommand(a.rcaLinksListCommand(), a.rcaLinksCreateCommand(), a.rcaLinksUpdateCommand(), a.rcaLinksRevokeCommand())
	return cmd
}

func (a *app) rcaLinksListCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "list <observation-id> <revision>",
		Short: "List the public links of one RCA revision, newest first",
		Args:  exactArgs(2, "one observation id and a revision number"),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := parseID(args[0])
			if err != nil {
				return err
			}
			revision, err := revisionArg(args[1])
			if err != nil {
				return err
			}
			return a.observationCall(cmd, http.MethodGet, "observations/"+id+"/rcas/"+revision+"/public-links", nil, func(out *output, data []byte) error {
				listed, err := decode[publicLinkList](data)
				if err != nil {
					return err
				}
				if len(listed.PublicLinks) == 0 {
					out.notice("No public links yet")
					return nil
				}
				rows := make([][]string, 0, len(listed.PublicLinks))
				for _, l := range listed.PublicLinks {
					rows = append(rows, []string{text(l.ID), strconv.Itoa(l.Revision), text(l.Prefix), l.expires(), l.status(), l.lastViewed(), l.creator()})
				}
				out.table([]string{"ID", "REVISION", "PREFIX", "EXPIRES", "STATUS", "LAST VIEWED", "CREATED BY"}, rows)
				return nil
			})
		},
	}
}

func (a *app) rcaLinksCreateCommand() *cobra.Command {
	var expires string
	cmd := &cobra.Command{
		Use:     "create <observation-id> <revision> [--expires <span or time>]",
		Short:   "Create a public link to an RCA revision and print its address once",
		Long:    "create makes an address that opens the revision read only, with no sign-in, and prints it to standard output.\nThe address is shown only now, because the server keeps only a hash of it.\nAn observation has at most 20 links across its revisions.",
		Example: "  observebase o rca-links create <observation-id> 2 --expires 7d",
		Args:    exactArgs(2, "one observation id and a revision number"),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := parseID(args[0])
			if err != nil {
				return err
			}
			revision, err := revisionArg(args[1])
			if err != nil {
				return err
			}
			at, err := parseExpiry(expires, time.Now())
			if err != nil {
				return err
			}
			payload := map[string]any{}
			if at != "" {
				payload["expires_at"] = at
			}
			return a.observationCall(cmd, http.MethodPost, "observations/"+id+"/rcas/"+revision+"/public-links", payload, printCreatedLink("observebase o rca-links revoke"))
		},
	}
	cmd.Flags().StringVar(&expires, "expires", "", "when the link stops working: a span from now such as 7d or 12h, or an RFC 3339 time; default never")
	return cmd
}

func (a *app) rcaLinksRevokeCommand() *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:   "revoke <observation-id> <link-id> --yes",
		Short: "Revoke a public link of an RCA revision",
		Long:  "revoke deletes the link, so its address stops working at once for everyone who has it.\nA revision can be withdrawn only once its live links are revoked.\nIt cannot be undone, so --yes is required.",
		Args:  exactArgs(2, "one observation id and one link id"),
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.revokeLink(cmd, args, yes, "observations")
		},
	}
	cmd.Flags().BoolVar(&yes, "yes", false, "confirm that the link's address stops working for everyone")
	return cmd
}
