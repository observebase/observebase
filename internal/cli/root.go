package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"github.com/spf13/cobra"
)

type IO struct {
	In  io.Reader
	Out io.Writer
	Err io.Writer
}

type app struct {
	ctx       context.Context
	std       IO
	args      []string
	version   string
	server    string
	workspace string
	token     string
	json      bool
	quiet     bool
	open      bool

	prompt            promptOptions
	status            statusOptions
	continuing        continueOptions
	retrying          retryOptions
	list              pageOptions
	listOrder         string
	excludeAudit      bool
	versions          pageOptions
	show              showOptions
	remove            deleteOptions
	commentList       commentListOptions
	threadShow        pageOptions
	commentAdd        commentAddOptions
	commentReply      commentReplyOptions
	commentResolve    commentResolveOptions
	importing         importOptions
	run               runOptions
	withToken         bool
	browserLogin      bool
	writingLogin      bool
	openBrowser       func(string) error
	annotating        annotateOptions
	logs              logsOptions
	metricsQuery      metricsQueryOptions
	traces            tracesOptions
	grafanaImport     grafanaImportOptions
	health            healthOptions
	investigating     investigateOptions
	activity          activityOptions
	audit             auditOptions
	webhooks          webhooksOptions
	mailServer        mailServerOptions
	notifications     notificationsOptions
	modelProviders    modelProviderOptions
	users             usersOptions
	inbox             inboxOptions
	serviceAccounts   pageOptions
	workspaces        workspacesOptions
	savedSearchList   savedSearchListOptions
	serviceList       serviceListOptions
	serviceCreate     serviceChangeOptions
	serviceUpdate     serviceChangeOptions
	trashList         trashListOptions
	savedSearchSave   savedSearchSaveOptions
	savedSearchUpdate savedSearchUpdateOptions
	savedSearchMove   savedSearchMoveOptions
	agentList         customAgentListOptions
	agentVersions     pageOptions
	agentSave         customAgentFlags
	agentA2A          a2aAgentFlags
	agentDraft        draftFlags
	agentUpdate       customAgentFlags
	triggerFlags      triggerFlags
	searching         searchOptions
	describing        describeOptions
	mcpSourcesAdd     mcpSourcesWriteOptions
	mcpSourcesEdit    mcpSourcesWriteOptions
	mcpSourcesApprove mcpSourcesApproveOptions
}

type usageError struct{ message string }

func (e usageError) Error() string { return e.message }

func usagef(format string, args ...any) error {
	return usageError{message: fmt.Sprintf(format, args...)}
}

func Main(args []string, std IO, version string) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	a := &app{ctx: ctx, std: std, version: version, args: args}
	root := a.command()
	root.SetArgs(args)
	err := root.ExecuteContext(ctx)
	if err == nil {
		return 0
	}
	message := strings.TrimSpace(err.Error())
	switch {
	case message != "" && a.json:
		_, _ = fmt.Fprintln(std.Err, errorJSON(err, message))
	case message != "":
		_, _ = fmt.Fprintln(std.Err, message)
	}
	var usage usageError
	if errors.As(err, &usage) {
		return 2
	}
	return 1
}

func errorJSON(err error, message string) string {
	var start, end *int
	var api *apiError
	if errors.As(err, &api) {
		start, end = api.start, api.end
	}
	var runID, runState string
	var ended *runEnded
	if errors.As(err, &ended) {
		runID, runState = ended.id, ended.state
	}
	data, marshalErr := json.Marshal(struct {
		Error    string `json:"error"`
		Code     string `json:"code"`
		Start    *int   `json:"start,omitempty"`
		End      *int   `json:"end,omitempty"`
		RunID    string `json:"run_id,omitempty"`
		RunState string `json:"run_state,omitempty"`
	}{Error: message, Code: errorCode(err), Start: start, End: end, RunID: runID, RunState: runState})
	if marshalErr != nil {
		return message
	}
	return string(data)
}

func errorCode(err error) string {
	var usage usageError
	var api *apiError
	var transport transportFailure
	switch {
	case errors.As(err, &usage):
		return "usage"
	case errors.Is(err, errNoServer):
		return "no_server"
	case errors.Is(err, errUnauthorized):
		return "unauthenticated"
	case errors.Is(err, errInterrupted):
		return "interrupted"
	case errors.As(err, &api) && api.code != "":
		return api.code
	case errors.As(err, &api):
		return "http_" + strconv.Itoa(api.status)
	case errors.As(err, &transport):
		return "unreachable"
	}
	return "failed"
}

func Commands() *cobra.Command {
	quiet := IO{In: strings.NewReader(""), Out: io.Discard, Err: io.Discard}
	return (&app{std: quiet}).command()
}

func (a *app) command() *cobra.Command {
	root := &cobra.Command{
		Use:           "observebase [flags] <prompt words...>",
		Short:         "Turn a prompt into a dashboard",
		Long:          "observebase sends a prompt to an Observebase server and prints the address of the dashboard the agent builds.",
		Example:       "  observebase checkout p99 latency, last 6h\n  observebase --revise --dashboard <id> add a panel for errors by pod\n  observebase dashboards list\n  observebase threads list <dashboard-id>\n  observebase import dashboard.json\n  observebase run Checkout health\n  observebase investigate why did checkout errors rise after 10:00\n  observebase annotate Deploy checkout v1.4.2 --tags deploy\n  observebase health\n  observebase open <dashboard-id>\n  observebase doctor\n  observebase logs '{app=\"shop\"}' --datasource loki --tail\n  observebase traces <trace-id> --datasource tempo\n  observebase grafana import <connection-id> --all\n  observebase activity --follow\n  observebase skill install\n  observebase webhooks list\n  observebase proposals list <dashboard-id>\n  observebase saved-searches list --kind logs\n  observebase search checkout latency --kind dashboard\n  observebase completion zsh",
		Args:          cobra.ArbitraryArgs,
		RunE:          a.runPrompt,
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	root.SetIn(a.std.In)
	root.SetOut(a.std.Out)
	root.SetErr(a.std.Err)
	root.SetFlagErrorFunc(func(_ *cobra.Command, err error) error { return usageError{message: err.Error()} })
	root.CompletionOptions.DisableDefaultCmd = true
	root.Version = a.version
	root.SetVersionTemplate("{{.Version}}\n")
	root.AddCommand(a.foldersCommand(), a.annotationsCommand(), a.alertsCommand())

	flags := root.PersistentFlags()
	flags.StringVar(&a.server, "server", "", "server address (env OBSERVEBASE_SERVER)")
	flags.StringVar(&a.workspace, "workspace", "", "workspace slug on a server that serves several (env OBSERVEBASE_WORKSPACE); a server address ending in /w/<slug> names it too")
	flags.StringVar(&a.token, "token", "", "service-account key; prefer env OBSERVEBASE_TOKEN or observebase login, since flags land in shell history and the process list")
	flags.BoolVar(&a.json, "json", false, "print the API response body instead of text")
	flags.BoolVarP(&a.quiet, "quiet", "q", false, "hide progress and confirmations; results and errors still print")
	a.addPromptFlags(root)
	a.addOpenFlag(root)

	root.AddCommand(a.completionCommand(), a.statusCommand(), a.cancelCommand(), a.continueCommand(), a.retryCommand(), a.rerunCommand(), a.concludeCommand(), a.resumeCommand(), a.saveAnswerCommand(), a.answerCommand(), a.answerQuestionCommand(), a.dashboardsCommand(), a.threadsCommand(), a.reactCommand(), a.importCommand(), a.runCommand(), a.investigateCommand(), a.loginCommand(), a.logoutCommand(), a.versionCommand(), a.annotateCommand(), a.healthCommand(), a.openCommand(), a.doctorCommand(), a.modelsCommand(), a.logsCommand(), a.tracesCommand(), a.metricsGroupCommand(), a.grafanaCommand(), a.activityCommand(), a.auditCommand(), a.skillCommand(), a.webhooksCommand(), a.mailServerCommand(), a.notificationsCommand(), a.workspaceCommand(), a.workspacesCommand(), a.membersCommand(), a.installSuperusersCommand(), a.usersCommand(), a.teamsCommand(), a.savedSearchesCommand(), a.serviceDirectoryCommand(), a.trashCommand(), a.agentsCommand(), a.searchCommand(), a.describeCommand(), a.observationsCommand(), a.proposalsCommand(), a.knowledgeCommand(), a.requestsCommand(), a.chatsCommand(), a.datasourcesCommand(), a.accessCommand(), a.mcpSourcesCommand(), a.sessionsCommand(), a.inboxCommand(), a.starsCommand(), a.homeDashboardCommand(), a.serviceAccountsCommand())
	root.Long += quotedCommandsNote(root)
	return root
}

func commandNames(root *cobra.Command) []string {
	names := []string{"help"}
	for _, c := range root.Commands() {
		names = append(names, c.Name())
		names = append(names, c.Aliases...)
	}
	slices.Sort(names)
	return slices.Compact(names)
}

func quotedCommandsNote(root *cobra.Command) string {
	return "\nA prompt whose first word is a command name (" + strings.Join(commandNames(root), ", ") + ") must be quoted as one argument.\nA lone word, or words whose first word nearly spells a command name, is refused as a probable typo; quote the words as one argument to send them as a prompt; a prompt with --dashboard is never refused."
}

func (a *app) versionCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print the version",
		Args:  noArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			_, _ = fmt.Fprintln(a.std.Out, a.version)
			return nil
		},
	}
}

func groupArgs(cmd *cobra.Command, args []string) error {
	if len(args) > 0 {
		return usagef("unknown command %q for %s", text(args[0]), cmd.CommandPath())
	}
	return nil
}

func noArgs(cmd *cobra.Command, args []string) error {
	if len(args) > 0 {
		return usagef("unexpected argument %q for %s", args[0], cmd.CommandPath())
	}
	return nil
}

func exactArgs(count int, names string) cobra.PositionalArgs {
	return func(cmd *cobra.Command, args []string) error {
		if len(args) != count {
			return usagef("%s takes %s", cmd.CommandPath(), names)
		}
		return nil
	}
}

func rangeArgs(least, most int, names string) cobra.PositionalArgs {
	return func(cmd *cobra.Command, args []string) error {
		if len(args) < least || len(args) > most {
			return usagef("%s takes %s", cmd.CommandPath(), names)
		}
		return nil
	}
}

func minimumArgs(count int, names string) cobra.PositionalArgs {
	return func(cmd *cobra.Command, args []string) error {
		if len(args) < count {
			return usagef("%s takes %s", cmd.CommandPath(), names)
		}
		return nil
	}
}
