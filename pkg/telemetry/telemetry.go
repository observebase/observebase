package telemetry

const (
	Logs    = "logs"
	Traces  = "traces"
	Metrics = "metrics"
)

func SignalsOf(datasourceType string) []string {
	switch datasourceType {
	case "loki", "elasticsearch", "opensearch":
		return []string{Logs}
	case "tempo", "jaeger":
		return []string{Traces}
	case "prometheus":
		return []string{Metrics}
	case "clickhouse":
		return []string{Logs, Traces}
	}
	return nil
}
