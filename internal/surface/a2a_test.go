package surface

import (
	"encoding/json"
	"testing"

	"github.com/observebase/observebase/internal/agent/tools"
)

func TestNoMCPToolRegistersAnA2AAgent(t *testing.T) {
	t.Parallel()
	for _, tool := range tools.New(tools.Deps{LedgerTool: true}).List() {
		for _, raw := range []json.RawMessage{tool.InputSchema, tool.AgentInputSchema} {
			if len(raw) == 0 {
				continue
			}
			var schema struct {
				Properties map[string]json.RawMessage `json:"properties"`
			}
			if err := json.Unmarshal(raw, &schema); err != nil {
				t.Fatalf("%s: %v", tool.Name, err)
			}
			for _, field := range []string{"card_url", "protocol"} {
				if _, ok := schema.Properties[field]; ok {
					t.Errorf("%s takes %s, so an MCP tool could register an A2A agent", tool.Name, field)
				}
			}
		}
	}
}
