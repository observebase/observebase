package tools

var unrecordedCalls = map[string]bool{
	nameImportGrafana: true,
	nameCallMCPTool:   true,
	nameProposeAction: true,
}

func RecordsCall(name string) bool {
	return !unrecordedCalls[name]
}
