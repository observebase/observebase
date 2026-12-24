package cli

import (
	"strings"

	"github.com/spf13/cobra"
)

type modelFlag struct {
	name   string
	effort string
}

func (m *modelFlag) add(cmd *cobra.Command) {
	cmd.Flags().StringVar(&m.name, "model", "", "run on this model of the built-in agent, its ID or bare name from observebase models; without it the server's default")
	cmd.Flags().StringVar(&m.effort, "effort", "", "run with this reasoning effort, one the model takes (observebase models lists them); without it the model's default")
}

func (m modelFlag) apply(cmd *cobra.Command, payload map[string]any) error {
	for _, field := range []struct{ flag, value string }{{"model", m.name}, {"effort", m.effort}} {
		if !cmd.Flags().Changed(field.flag) {
			continue
		}
		value := strings.TrimSpace(field.value)
		if value == "" {
			return usagef("--%s must not be empty", field.flag)
		}
		payload[field.flag] = value
	}
	return nil
}
