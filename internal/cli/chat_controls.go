package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/spf13/cobra"
)

const (
	maxScopeNames = 20
	maxExtraCalls = 20
)

type scopeFlags struct {
	datasources []string
	services    []string
}

func (s *scopeFlags) add(cmd *cobra.Command) {
	flags := cmd.Flags()
	flags.StringArrayVar(&s.datasources, "datasource", nil, "a datasource uid the run may read, from observebase datasources list; repeat it for more, at most 20; without it the chat's, else every one you can read")
	flags.StringArrayVar(&s.services, "service", nil, "a service the run is told to focus on; repeat it for more, at most 20")
}

func (s scopeFlags) apply(payload map[string]any) error {
	for field, names := range map[string][]string{"datasource_uids": s.datasources, "services": s.services} {
		if len(names) == 0 {
			continue
		}
		checked, err := scopeNames(field, names)
		if err != nil {
			return err
		}
		payload[field] = checked
	}
	return nil
}

func scopeNames(field string, names []string) ([]string, error) {
	flag := "--datasource"
	if field == "services" {
		flag = "--service"
	}
	if len(names) > maxScopeNames {
		return nil, usagef("%s takes at most %d values", flag, maxScopeNames)
	}
	out := make([]string, 0, len(names))
	for _, name := range names {
		name = strings.TrimSpace(name)
		if name == "" {
			return nil, usagef("%s must not be empty", flag)
		}
		out = append(out, name)
	}
	return out, nil
}

type windowFlags struct {
	from string
	to   string
}

func (w windowFlags) check() error {
	if (w.from == "") != (w.to == "") {
		return usagef("--from and --to go together")
	}
	return nil
}

type chatScopeOptions struct {
	window   windowFlags
	timeZone string
	asOf     string
	scope    scopeFlags
	clear    bool
}

func (o chatScopeOptions) body(cmd *cobra.Command) (map[string]any, error) {
	changed := false
	for _, name := range []string{"from", "to", "time-zone", "as-of", "datasource", "service"} {
		changed = changed || cmd.Flags().Changed(name)
	}
	switch {
	case o.clear && changed:
		return nil, usagef("--clear takes no other flag: it unsets the whole scope")
	case !o.clear && !changed:
		return nil, usagef("name the scope with --from and --to, --time-zone, --as-of, --datasource or --service, or clear it with --clear")
	}
	if err := o.window.check(); err != nil {
		return nil, err
	}
	body := map[string]any{}
	if o.window.from != "" {
		body["from"], body["to"] = o.window.from, o.window.to
	}
	if o.timeZone != "" {
		body["time_zone"] = o.timeZone
	}
	if o.asOf != "" {
		body["as_of"] = o.asOf
	}
	return body, o.scope.apply(body)
}

type chatScope struct {
	From           *string  `json:"from"`
	To             *string  `json:"to"`
	TimeZone       *string  `json:"time_zone"`
	AsOf           *string  `json:"as_of"`
	DatasourceUIDs []string `json:"datasource_uids"`
	Services       []string `json:"services"`
}

func (a *app) chatsScopeCommand() *cobra.Command {
	var opts chatScopeOptions
	cmd := &cobra.Command{
		Use:   "scope <chat-id>",
		Short: "Set or clear the scope every later turn of one of your chats uses",
		Long: "scope replaces the scope of one of your chats: the window, the time zone, the replay time, the datasources and the services.\n" +
			"Each later turn takes every part it does not send itself from the scope; a revise takes only the time zone, the datasources and the services.\n" +
			"A part left out is unset, so name every part you want kept; --clear unsets them all. Turns already asked keep the scope they ran with.\n" +
			"--as-of needs the Admin role. Only the owner of a chat can change its scope; a Superuser who can read it gets chat_read_only.",
		Example: "  observebase chats scope <chat-id> --from now-6h --to now --datasource prom --service checkout\n  observebase chats scope <chat-id> --clear",
		Args:    exactArgs(1, "one chat id"),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := parseID(args[0])
			if err != nil {
				return err
			}
			body, err := opts.body(cmd)
			if err != nil {
				return err
			}
			payload, err := json.Marshal(body)
			if err != nil {
				return fmt.Errorf("encode the request: %w", err)
			}
			c, err := a.newClient()
			if err != nil {
				return err
			}
			data, err := c.do(cmd.Context(), http.MethodPut, "chats/"+id+"/scope", nil, payload)
			if err != nil {
				return notAChat(err, id)
			}
			chat, err := decode[struct {
				Scope *chatScope `json:"scope"`
			}](data)
			if err != nil {
				return err
			}
			out := a.output()
			if a.json {
				out.body(data)
				return nil
			}
			printChatScope(out, id, chat.Scope)
			return nil
		},
	}
	flags := cmd.Flags()
	flags.StringVar(&opts.window.from, "from", "", "start of the window, such as now-6h or epoch milliseconds; needs --to")
	flags.StringVar(&opts.window.to, "to", "", "end of the window, such as now or epoch milliseconds; needs --from")
	flags.StringVar(&opts.timeZone, "time-zone", "", "the IANA time zone answers write times in, such as Asia/Kolkata")
	flags.StringVar(&opts.asOf, "as-of", "", "Admin only: the time later turns replay as of, as epoch milliseconds or an RFC 3339 time in the past")
	opts.scope.add(cmd)
	flags.BoolVar(&opts.clear, "clear", false, "unset the whole scope")
	return cmd
}

func printChatScope(out *output, id string, scope *chatScope) {
	if scope == nil {
		out.confirm("Cleared the scope of chat %s", id)
		return
	}
	out.confirm("Set the scope of chat %s", id)
	window := "-"
	if scope.From != nil && scope.To != nil {
		window = text(*scope.From) + " to " + text(*scope.To)
	}
	out.fields([][2]string{
		{"Window", window},
		{"Time zone", orDash(scope.TimeZone)},
		{"As of", orDash(scope.AsOf)},
		{"Datasources", joinedOrDash(scope.DatasourceUIDs)},
		{"Services", joinedOrDash(scope.Services)},
	})
}

func joinedOrDash(names []string) string {
	if len(names) == 0 {
		return "-"
	}
	cleaned := make([]string, len(names))
	for i, name := range names {
		cleaned[i] = text(name)
	}
	return strings.Join(cleaned, ", ")
}

type rerunOptions struct {
	window   windowFlags
	timeZone string
	asOf     string
	live     bool
	model    modelFlag
	noWait   bool
	timeout  time.Duration
}

func (o rerunOptions) body(cmd *cobra.Command) (map[string]any, error) {
	switch {
	case o.timeout <= 0:
		return nil, usagef("--timeout must be positive")
	case o.live && o.asOf != "":
		return nil, usagef("--live excludes --as-of")
	}
	if err := o.window.check(); err != nil {
		return nil, err
	}
	body := map[string]any{}
	if o.window.from != "" {
		body["from"], body["to"] = o.window.from, o.window.to
	}
	if o.timeZone != "" {
		body["time_zone"] = o.timeZone
	}
	switch {
	case o.live:
		body["as_of"] = nil
	case o.asOf != "":
		body["as_of"] = o.asOf
	}
	if err := o.model.apply(cmd, body); err != nil {
		return nil, err
	}
	if len(body) == 0 {
		return nil, usagef("a re-run changes something: give --from and --to, --as-of, --live, --time-zone, --model or --effort")
	}
	return body, nil
}

func (a *app) rerunCommand() *cobra.Command {
	var opts rerunOptions
	cmd := &cobra.Command{
		Use:   "rerun <run-id>",
		Short: "Ask a finished question again over another window, time, time zone, model or effort",
		Long: "rerun asks a finished question of yours again in the same chat, over another window, as of another time, in another time zone, on another model or with another effort, so you can compare the answers; it waits like a prompt does.\n" +
			"A part you leave out keeps the original's, the model and effort included, and the datasources and services always stay. --live runs on the live clock instead of the original's replay time.\n" +
			"Only the user who asked or a Superuser can re-run a question, an ask from Home or a chat or an investigation; a replay time needs the Admin role.",
		Example: "  observebase rerun <run-id> --from now-24h --to now\n  observebase rerun <run-id> --time-zone Asia/Kolkata\n  observebase rerun <run-id> --live",
		Args:    exactArgs(1, "one run id"),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := parseID(args[0])
			if err != nil {
				return err
			}
			body, err := opts.body(cmd)
			if err != nil {
				return err
			}
			payload, err := json.Marshal(body)
			if err != nil {
				return fmt.Errorf("encode the request: %w", err)
			}
			c, err := a.newClient()
			if err != nil {
				return err
			}
			ctx := cmd.Context()
			data, err := c.do(ctx, http.MethodPost, "runs/"+id+"/rerun", nil, payload)
			if err != nil {
				return ownRunError(err, id, "re-run")
			}
			return a.reportQueued(ctx, c, data, opts.noWait, opts.timeout)
		},
	}
	flags := cmd.Flags()
	flags.StringVar(&opts.window.from, "from", "", "start of the new window, such as now-24h or epoch milliseconds; needs --to")
	flags.StringVar(&opts.window.to, "to", "", "end of the new window, such as now or epoch milliseconds; needs --from")
	flags.StringVar(&opts.timeZone, "time-zone", "", "the IANA time zone the answer writes times in, such as Asia/Kolkata")
	flags.StringVar(&opts.asOf, "as-of", "", "Admin only: the time to replay as of, as epoch milliseconds or an RFC 3339 time in the past")
	flags.BoolVar(&opts.live, "live", false, "run on the live clock instead of the original's replay time")
	opts.model.add(cmd)
	flags.BoolVar(&opts.noWait, "no-wait", false, "print the new run id and exit without waiting")
	flags.DurationVar(&opts.timeout, "timeout", defaultTimeout, "stop waiting after this long; the run keeps running on the server")
	a.addOpenFlag(cmd)
	return cmd
}

func (a *app) concludeCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "conclude <run-id>",
		Short: "Ask an investigation to save its answer now",
		Long:  "conclude asks a running investigation of yours to stop exploring and save its answer now, with the evidence it already read.\nThe run keeps running and ends as any run does, usually within seconds; nothing is canceled and nothing it read is lost.\nAn investigation that failed at its call budget (call_ceiling, model_call_limit or budget_exhausted) concludes in a new run that keeps what it read and only saves the answer; conclude prints that run.\nobservebase status --wait follows it to its answer.",
		Args:  exactArgs(1, "one run id"),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := parseID(args[0])
			if err != nil {
				return err
			}
			c, err := a.newClient()
			if err != nil {
				return err
			}
			data, err := c.do(cmd.Context(), http.MethodPost, "runs/"+id+"/conclude", nil, nil)
			if err != nil {
				return ownRunError(err, id, "ask to conclude")
			}
			envelope, err := decode[requestEnvelope](data)
			if err != nil {
				return err
			}
			out := a.output()
			if a.json {
				out.body(data)
				return nil
			}
			printRequest(out, envelope.Request)
			return nil
		},
	}
}

func (a *app) resumeCommand() *cobra.Command {
	var opts continueOptions
	cmd := &cobra.Command{
		Use:   "resume <run-id>",
		Short: "Resume a failed investigation or chat question, keeping what it read",
		Long:  "resume starts a new run that picks up an investigation or a chat question of yours where it failed, keeping what it read, then waits like a prompt does.\nAn investigation resumes after rate_limited, provider_error or call_timeout (not provider_auth, which fails the same way until the server's API key is replaced) and keeps its budget; a question asked in a chat with no dashboard that read something and left no build also resumes after model_call_limit, budget_exhausted or run_timeout, with fresh limits.\nA run that something already continued or retried cannot be resumed.",
		Args:  exactArgs(1, "one run id"),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := parseID(args[0])
			if err != nil {
				return err
			}
			if opts.timeout <= 0 {
				return usagef("--timeout must be positive")
			}
			var body []byte
			if cmd.Flags().Changed("note") {
				if body, err = json.Marshal(map[string]string{"note": opts.note}); err != nil {
					return fmt.Errorf("encode the request: %w", err)
				}
			}
			c, err := a.newClient()
			if err != nil {
				return err
			}
			ctx := cmd.Context()
			data, err := c.do(ctx, http.MethodPost, "runs/"+id+"/resume", nil, body)
			if err != nil {
				return ownRunError(err, id, "resume")
			}
			return a.reportQueued(ctx, c, data, opts.noWait, opts.timeout)
		},
	}
	cmd.Flags().StringVar(&opts.note, "note", "", "an instruction for the resumed run")
	cmd.Flags().BoolVar(&opts.noWait, "no-wait", false, "print the new run id and exit without waiting")
	cmd.Flags().DurationVar(&opts.timeout, "timeout", defaultTimeout, "stop waiting after this long; the investigation keeps running on the server")
	return cmd
}

func ownRunError(err error, id, verb string) error {
	var api *apiError
	if !errors.As(err, &api) {
		return err
	}
	var body struct {
		State  string `json:"state"`
		Reason string `json:"reason"`
	}
	_ = json.Unmarshal(api.raw, &body)
	switch {
	case api.status == http.StatusForbidden && api.code == "forbidden_role":
		return fmt.Errorf("you may not %s %s: a replay time needs the Admin role, and your role or folders must allow starting it", verb, id)
	case api.status == http.StatusForbidden:
		return fmt.Errorf("only the user who started run %s can %s it", id, verb)
	case api.status == http.StatusConflict && api.code == "not_concludable":
		return fmt.Errorf("run %s is not a running investigation or one stopped at its call budget, so it cannot be asked to conclude%s", id, stateAndReason(body.State, body.Reason))
	case api.status == http.StatusConflict && api.code == "not_continuable":
		return fmt.Errorf("run %s cannot be resumed: only an investigation that failed on a model provider error, and that nothing continued or retried yet, can%s", id, stateAndReason(body.State, body.Reason))
	case api.status == http.StatusConflict && api.code == "invalid_transition":
		return fmt.Errorf("run %s cannot be re-run: only your own finished ask from Home or a chat, or investigation, can%s", id, stateAndReason(body.State, body.Reason))
	}
	return err
}

func stateAndReason(state, reason string) string {
	var parts []string
	if state != "" {
		parts = append(parts, "it is "+text(requestStateWord(state)))
	}
	if reason != "" {
		parts = append(parts, "reason "+text(reason))
	}
	if len(parts) == 0 {
		return ""
	}
	return " (" + strings.Join(parts, ", ") + ")"
}
