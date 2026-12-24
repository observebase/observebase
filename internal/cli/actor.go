package cli

type actorText struct {
	Label     string `json:"label"`
	ActingFor *struct {
		Name string `json:"name"`
	} `json:"acting_for"`
	Agent *struct {
		Kind   string  `json:"kind"`
		Name   string  `json:"name"`
		Client *string `json:"client"`
	} `json:"agent"`
	RunID *string `json:"run_id"`
}

func (a actorText) String() string {
	if a.Agent == nil || a.ActingFor == nil {
		return a.Label
	}
	switch a.Agent.Kind {
	case "builtin":
		return a.Label + " for " + a.ActingFor.Name
	case "mcp":
		if a.RunID != nil {
			return a.Agent.Name + " (" + a.ActingFor.Name + "'s agent)"
		}
		client := a.Agent.Name
		if a.Agent.Client != nil {
			client = *a.Agent.Client
		}
		return a.ActingFor.Name + " (via " + client + ")"
	}
	return a.Label
}
