package cli

import (
	"strings"

	"github.com/spf13/cobra"
)

type modelEntry struct {
	ID            string   `json:"id"`
	Label         string   `json:"label"`
	Efforts       []string `json:"efforts"`
	DefaultEffort *string  `json:"default_effort"`
	Priced        bool     `json:"priced"`
}

type modelCatalogue struct {
	Models       []modelEntry `json:"models"`
	DefaultModel *string      `json:"default_model"`
}

func (a *app) modelsCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "models",
		Short: "List the models a run may use and the efforts each takes",
		Long: "models lists the models the built-in agent may run on, the default first, with the efforts each takes and whether the server can price its runs.\n" +
			"--model of a prompt, investigate, run or rerun takes an ID from the list, or its bare model name, and --effort takes one of that model's efforts.",
		Example: "  observebase models\n  observebase \"why is checkout slow\" --model anthropic/claude-haiku-5-5 --effort low",
		Args:    noArgs,
		RunE:    a.runModels,
	}
	cmd.AddCommand(a.modelProvidersCommand(), a.modelsDefaultCommand())
	return cmd
}

func (a *app) runModels(cmd *cobra.Command, _ []string) error {
	data, err := a.fetch(cmd.Context(), "models", nil)
	if err != nil {
		return err
	}
	out := a.output()
	return render(out, data, func(list modelCatalogue) error {
		if len(list.Models) == 0 {
			out.line("No model is connected; prompts cannot run. An Admin adds a provider in Settings, under Agents and models.")
			return nil
		}
		rows := make([][]string, 0, len(list.Models))
		for _, m := range list.Models {
			rows = append(rows, []string{text(m.ID), text(m.Label), effortsOf(m.Efforts), orDash(m.DefaultEffort), yesNo(m.Priced), defaultMark(list.DefaultModel, m.ID)})
		}
		out.table([]string{"ID", "LABEL", "EFFORTS", "DEFAULT EFFORT", "PRICED", "DEFAULT"}, rows)
		return nil
	})
}

func effortsOf(efforts []string) string {
	if len(efforts) == 0 {
		return "-"
	}
	cleaned := make([]string, len(efforts))
	for i, e := range efforts {
		cleaned[i] = text(e)
	}
	return strings.Join(cleaned, ", ")
}

func defaultMark(def *string, id string) string {
	if def != nil && *def == id {
		return "yes"
	}
	return "-"
}
