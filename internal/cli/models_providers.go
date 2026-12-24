package cli

import (
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/spf13/cobra"
)

type modelProviderOptions struct {
	kind          string
	label         string
	baseURL       string
	keyFile       string
	models        []string
	defaultEffort string
	clearKey      bool
}

type modelProviderView struct {
	ID            string           `json:"id"`
	UID           string           `json:"uid"`
	Kind          string           `json:"kind"`
	Label         string           `json:"label"`
	BaseURL       *string          `json:"base_url"`
	KeySet        bool             `json:"key_set"`
	Models        []string         `json:"models"`
	DefaultEffort *string          `json:"default_effort"`
	Provisioned   bool             `json:"provisioned"`
	ModelList     fetchedModelList `json:"model_list"`
}

type environmentModelProvider struct {
	Provider  string           `json:"provider"`
	Host      *string          `json:"host"`
	Models    []modelEntry     `json:"models"`
	ModelList fetchedModelList `json:"model_list"`
}

type fetchedModelList struct {
	Models []struct {
		Hidden bool `json:"hidden"`
	} `json:"models"`
	Hidden    []string `json:"hidden"`
	FetchedAt *string  `json:"fetched_at"`
	Error     *struct {
		Message string `json:"message"`
	} `json:"error"`
}

func (l fetchedModelList) status() string {
	var parts []string
	if l.FetchedAt != nil {
		hidden := 0
		for _, m := range l.Models {
			if m.Hidden {
				hidden++
			}
		}
		line := fmt.Sprintf("%d models, %s", len(l.Models), when(*l.FetchedAt))
		if hidden > 0 {
			line += fmt.Sprintf(", %d hidden", hidden)
		}
		parts = append(parts, line)
	}
	if l.Error != nil {
		parts = append(parts, "last fetch failed: "+text(l.Error.Message))
	}
	if len(parts) == 0 {
		return "not fetched"
	}
	return strings.Join(parts, "; ")
}

type modelProviderList struct {
	DefaultModel *string                   `json:"default_model"`
	Environment  *environmentModelProvider `json:"environment"`
	Providers    []modelProviderView       `json:"providers"`
}

func (a *app) modelProvidersCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "providers",
		Short: "Add model providers to the workspace",
		Long: "providers manages the model providers a workspace can run on besides the one the server is configured with.\n" +
			"Every verb needs an Admin key, and a provider's key is write-only: it is read from a file or standard input and never printed.",
		Args: groupArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	cmd.AddCommand(a.modelProvidersListCommand(), a.modelProvidersRefreshCommand(), a.modelProvidersAddCommand(), a.modelProvidersEditCommand(), a.modelProvidersRemoveCommand(), a.modelProvidersHideCommand(), a.modelProvidersShowCommand())
	return cmd
}

func (a *app) modelProvidersListCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List the server's model provider and the workspace's providers",
		Long: "list prints the provider the server is configured with, shown as set by the server, then the providers an Admin added.\n" +
			"LISTED says how many models the built-in agent last fetched from each provider and when, or why the last fetch failed.",
		Args: noArgs,
		RunE: a.runModelProvidersList,
	}
}

func (a *app) modelProvidersRefreshCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "refresh",
		Short: "Fetch every provider's model list now",
		Long: "refresh makes the built-in agent list the models of the server's provider and of every added provider, then prints the providers as list does.\n" +
			"The lists are also fetched after a provider is saved, at start and every 6 hours.\n" +
			"A provider whose fetch fails keeps its last list and shows the reason in LISTED.",
		Args: noArgs,
		RunE: a.runModelProvidersRefresh,
	}
}

func (a *app) modelProvidersAddCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "add --kind <anthropic|openai|openai_compatible> --label <label> [--model <model> ...] [--base-url <address>] [--key-file <path|->]",
		Short: "Add a model provider",
		Long: "add stores a provider and lists its models as <provider id>/<model> in observebase models.\n" +
			"The provider's own model list is fetched after the save; each --model is a model to offer whatever that list holds.\n" +
			"--base-url is required for openai_compatible, such as a vLLM, Ollama or gateway address, and its domain joins the outbound allowlist.\n" +
			"The key is read from --key-file, or from standard input with --key-file -, and is encrypted with the workspace's key.\n" +
			"anthropic and openai need a key; openai_compatible may go without.",
		Example: "  printf '%s' \"$KEY\" | observebase models providers add --kind openai --label OpenAI --model gpt-5 --key-file -\n  observebase models providers add --kind openai_compatible --label vLLM --base-url http://vllm.internal:8000/v1 --model llama-3.3-70b",
		Args:    noArgs,
		RunE:    a.runModelProvidersAdd,
	}
	a.modelProviderFields(cmd)
	flags := cmd.Flags()
	flags.StringVar(&a.modelProviders.kind, "kind", "", "anthropic, openai or openai_compatible")
	return cmd
}

func (a *app) modelProvidersEditCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "edit <provider id> [--label <label>] [--base-url <address>] [--key-file <path|->] [--clear-key] [--model <model> ...] [--default-effort <effort>]",
		Short: "Change a model provider",
		Long: "edit changes only the fields you pass; --model replaces the whole list of models.\n" +
			"A model that a custom agent, a queued run or a queued chat turn names cannot be taken away.\n" +
			"--clear-key removes the stored key, which only an openai_compatible provider allows.",
		Args: exactArgs(1, "a provider id"),
		RunE: a.runModelProvidersEdit,
	}
	a.modelProviderFields(cmd)
	cmd.Flags().BoolVar(&a.modelProviders.clearKey, "clear-key", false, "remove the stored key")
	return cmd
}

func (a *app) modelProviderFields(cmd *cobra.Command) {
	flags := cmd.Flags()
	flags.StringVar(&a.modelProviders.label, "label", "", "the provider's name, up to 60 characters")
	flags.StringVar(&a.modelProviders.baseURL, "base-url", "", "the address the provider is called at")
	flags.StringVar(&a.modelProviders.keyFile, "key-file", "", "read the key from this file, or - for standard input")
	flags.StringArrayVar(&a.modelProviders.models, "model", nil, "a model the provider serves; repeat for several")
	flags.StringVar(&a.modelProviders.defaultEffort, "default-effort", "", "the effort a run uses when it names none")
}

func (a *app) modelProvidersRemoveCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "remove <provider id>",
		Short: "Remove a model provider",
		Long:  "remove deletes a provider and its stored key.\nIt is refused while a custom agent, a queued run or a queued chat turn names one of its models; finished runs keep showing the model they ran on.",
		Args:  exactArgs(1, "a provider id"),
		RunE:  a.runModelProvidersRemove,
	}
}

func (a *app) runModelProvidersList(cmd *cobra.Command, _ []string) error {
	data, err := a.fetch(cmd.Context(), "model-providers", nil)
	if err != nil {
		return err
	}
	return a.printModelProviders(data)
}

func (a *app) runModelProvidersRefresh(cmd *cobra.Command, _ []string) error {
	c, err := a.newClient()
	if err != nil {
		return err
	}
	data, err := c.post(cmd.Context(), "model-providers/refresh", struct{}{})
	if err != nil {
		return err
	}
	return a.printModelProviders(data)
}

func (a *app) printModelProviders(data []byte) error {
	out := a.output()
	return render(out, data, func(list modelProviderList) error {
		if list.Environment != nil {
			out.line("Set by the server: %s%s; listed: %s", text(list.Environment.Provider), hostSuffix(list.Environment.Host), list.Environment.ModelList.status())
		} else {
			out.line("The server has no provider of its own; no prompt can run and none can be added.")
		}
		if len(list.Providers) == 0 {
			out.notice("No providers added")
			return nil
		}
		rows := make([][]string, 0, len(list.Providers))
		for _, p := range list.Providers {
			rows = append(rows, []string{text(p.ID), text(p.UID), providerLabel(p), text(p.Kind), orDash(p.BaseURL), yesNo(p.KeySet), text(strings.Join(p.Models, ", ")), orDash(p.DefaultEffort), p.ModelList.status()})
		}
		out.table([]string{"ID", "UID", "LABEL", "KIND", "BASE URL", "KEY", "MODELS", "DEFAULT EFFORT", "LISTED"}, rows)
		return nil
	})
}

func hostSuffix(host *string) string {
	if host == nil {
		return ""
	}
	return " at " + text(*host)
}

func (a *app) modelProviderKey(cmd *cobra.Command) (string, error) {
	stdinUsed := false
	return a.readDatasourceSecret(cmd.Context(), a.modelProviders.keyFile, &stdinUsed)
}

func (a *app) runModelProvidersAdd(cmd *cobra.Command, _ []string) error {
	opts := a.modelProviders
	if opts.kind == "" || strings.TrimSpace(opts.label) == "" {
		return usagef("pass --kind and --label")
	}
	body := map[string]any{"kind": opts.kind, "label": opts.label}
	if len(opts.models) > 0 {
		body["models"] = opts.models
	}
	flags := cmd.Flags()
	if flags.Changed("base-url") {
		body["base_url"] = opts.baseURL
	}
	if flags.Changed("default-effort") {
		body["default_effort"] = opts.defaultEffort
	}
	if flags.Changed("key-file") {
		key, err := a.modelProviderKey(cmd)
		if err != nil {
			return err
		}
		body["api_key"] = key
	}
	c, err := a.newClient()
	if err != nil {
		return err
	}
	data, err := c.post(cmd.Context(), "model-providers", body)
	if err != nil {
		return err
	}
	return a.printModelProvider(data, "Added")
}

func (a *app) runModelProvidersEdit(cmd *cobra.Command, args []string) error {
	id, err := parseID(args[0])
	if err != nil {
		return err
	}
	opts := a.modelProviders
	flags := cmd.Flags()
	body := map[string]any{}
	if flags.Changed("label") {
		body["label"] = opts.label
	}
	if flags.Changed("base-url") {
		body["base_url"] = opts.baseURL
	}
	if flags.Changed("model") {
		body["models"] = opts.models
	}
	if flags.Changed("default-effort") {
		body["default_effort"] = opts.defaultEffort
	}
	switch {
	case flags.Changed("key-file") && opts.clearKey:
		return usagef("pass --key-file or --clear-key, not both")
	case flags.Changed("key-file"):
		key, err := a.modelProviderKey(cmd)
		if err != nil {
			return err
		}
		body["api_key"] = key
	case opts.clearKey:
		body["api_key"] = ""
	}
	if len(body) == 0 {
		return usagef("pass at least one of --label, --base-url, --key-file, --clear-key, --model or --default-effort")
	}
	c, err := a.newClient()
	if err != nil {
		return err
	}
	data, err := c.patch(cmd.Context(), "model-providers/"+id, body)
	if err != nil {
		return err
	}
	return a.printModelProvider(data, "Updated")
}

func providerLabel(p modelProviderView) string {
	if p.Provisioned {
		return text(p.Label) + " (file)"
	}
	return text(p.Label)
}

func (a *app) printModelProvider(data []byte, verb string) error {
	out := a.output()
	return render(out, data, func(p modelProviderView) error {
		out.confirm("%s model provider %s", verb, text(p.ID))
		out.fields([][2]string{
			{"UID", text(p.UID)},
			{"Label", text(p.Label)},
			{"Kind", text(p.Kind)},
			{"Base URL", orDash(p.BaseURL)},
			{"Key", yesNo(p.KeySet)},
			{"Models", text(strings.Join(p.Models, ", "))},
			{"Default effort", orDash(p.DefaultEffort)},
			{"Listed", p.ModelList.status()},
		})
		return nil
	})
}

func (a *app) runModelProvidersRemove(cmd *cobra.Command, args []string) error {
	id, err := parseID(args[0])
	if err != nil {
		return err
	}
	c, err := a.newClient()
	if err != nil {
		return err
	}
	if _, err := c.delete(cmd.Context(), "model-providers/"+id); err != nil {
		return err
	}
	if !a.json {
		a.output().confirm("Removed model provider %s", text(id))
	}
	return nil
}

const (
	environmentProvider = "environment"
	maxHiddenModels     = 500
)

func (a *app) modelProvidersHideCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "hide <provider id|environment> <model> [<model> ...]",
		Short: "Stop the composer offering some of a provider's fetched models",
		Long: "hide adds the models to the provider's hidden models; environment names the server's own provider.\n" +
			"A hidden model stays hidden through later fetches and is not listed by observebase models.\n" +
			"A model typed with --model is always offered, so hiding it changes nothing.\n" +
			"Hiding a model that a custom agent, a queued run or a queued chat turn names is refused with provider_in_use.",
		Example: "  observebase models providers hide PROVIDER_ID gpt-4o-mini gpt-4o\n  observebase models providers hide environment claude-3-haiku",
		Args:    rangeArgs(2, maxHiddenModels+1, "a provider id or environment, then one or more models"),
		RunE:    a.hiddenModelsRun(union),
	}
}

func (a *app) modelProvidersShowCommand() *cobra.Command {
	return &cobra.Command{
		Use:     "show <provider id|environment> <model> [<model> ...]",
		Short:   "Offer hidden models of a provider in the composer again",
		Long:    "show takes the models off the provider's hidden models; environment names the server's own provider.\nA model that was not hidden stays as it is.",
		Example: "  observebase models providers show PROVIDER_ID gpt-4o-mini",
		Args:    rangeArgs(2, maxHiddenModels+1, "a provider id or environment, then one or more models"),
		RunE:    a.hiddenModelsRun(without),
	}
}

func union(first, second []string) []string {
	out := append([]string{}, first...)
	for _, s := range second {
		if !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	return out
}

func without(first, second []string) []string {
	return slices.DeleteFunc(append([]string{}, first...), func(s string) bool { return slices.Contains(second, s) })
}

func providerID(arg string) (string, error) {
	if arg == environmentProvider {
		return arg, nil
	}
	return parseID(arg)
}

func (list modelProviderList) hidden(id string) ([]string, bool) {
	if id == environmentProvider {
		if list.Environment == nil {
			return nil, false
		}
		return list.Environment.ModelList.Hidden, true
	}
	for _, p := range list.Providers {
		if p.ID == id {
			return p.ModelList.Hidden, true
		}
	}
	return nil, false
}

func (a *app) hiddenModelsRun(change func(hidden, models []string) []string) func(*cobra.Command, []string) error {
	return func(cmd *cobra.Command, args []string) error {
		id, err := providerID(args[0])
		if err != nil {
			return err
		}
		models := make([]string, 0, len(args)-1)
		for _, m := range args[1:] {
			if m = strings.TrimSpace(m); m == "" {
				return usagef("a model id cannot be empty")
			}
			models = append(models, m)
		}
		c, err := a.newClient()
		if err != nil {
			return err
		}
		data, err := c.get(cmd.Context(), "model-providers", nil)
		if err != nil {
			return err
		}
		list, err := decode[modelProviderList](data)
		if err != nil {
			return err
		}
		hidden, ok := list.hidden(id)
		if !ok {
			return fmt.Errorf("the workspace has no model provider %s; observebase models providers list prints the ids", text(id))
		}
		data, err = c.send(cmd.Context(), http.MethodPut, "model-providers/"+id+"/hidden-models", map[string][]string{"models": change(hidden, models)})
		if err != nil {
			return err
		}
		out := a.output()
		return render(out, data, func(list modelProviderList) error {
			now, _ := list.hidden(id)
			if len(now) == 0 {
				out.confirm("Model provider %s hides no models", text(id))
				return nil
			}
			out.confirm("Model provider %s hides %s", text(id), text(strings.Join(now, ", ")))
			return nil
		})
	}
}

const automaticDefault = "automatic"

func (a *app) modelsDefaultCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "default <model id|automatic>",
		Short: "Choose the model a run uses when it names none",
		Long: "default sets the workspace's default model to an id that observebase models lists.\n" +
			"automatic goes back to the server's own model when it has a provider, else the first model of the oldest provider.\n" +
			"It needs an Admin key.",
		Example: "  observebase models default anthropic/claude-sonnet-5-5\n  observebase models default automatic",
		Args:    exactArgs(1, "a model id or automatic"),
		RunE: func(cmd *cobra.Command, args []string) error {
			var chosen *string
			if id := strings.TrimSpace(args[0]); id != automaticDefault {
				if id == "" {
					return usagef("a model id cannot be empty")
				}
				chosen = &id
			}
			c, err := a.newClient()
			if err != nil {
				return err
			}
			data, err := c.send(cmd.Context(), http.MethodPut, "model-providers/default-model", map[string]*string{"model": chosen})
			if err != nil {
				return err
			}
			out := a.output()
			return render(out, data, func(list modelProviderList) error {
				if list.DefaultModel == nil {
					out.confirm("The default model is automatic")
					return nil
				}
				out.confirm("The default model is %s", text(*list.DefaultModel))
				return nil
			})
		},
	}
}
