import type { DatasourceStatus } from "@/datasources/queries"

const typeNames: Record<string, string> = {
  loki: "Loki",
  clickhouse: "ClickHouse",
  tempo: "Tempo",
  elasticsearch: "Elasticsearch",
  opensearch: "OpenSearch",
}

export function typeName(type: string): string {
  return typeNames[type] ?? type
}

export function eligibleDatasources(
  list: readonly DatasourceStatus[] | undefined,
  accepts: (datasource: DatasourceStatus) => boolean
): DatasourceStatus[] {
  return (list ?? []).filter(accepts)
}

export function ofTypes(
  types: readonly string[]
): (datasource: DatasourceStatus) => boolean {
  return (datasource) => types.includes(datasource.type)
}
