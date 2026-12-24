import { describe, expect, it } from "vitest"

import { queryLanguage } from "./query-language"

describe("the language of a signal's query", () => {
  it.each([
    ["metrics", "prometheus", "up", "promql"],
    ["logs", "loki", '{a="b"}', "logql"],
    ["logs", "clickhouse", "select 1", "sql"],
    ["logs", "elasticsearch", "level:error", "kql"],
    ["logs", "opensearch", "lucene: level:error", "lucene"],
    ["traces", "tempo", "{}", "traceql"],
    ["traces", "jaeger", "service=a", "tags"],
    ["traces", "clickhouse", "select 1", "sql"],
  ] as const)("is %s on %s", (signal, type, query, language) => {
    expect(queryLanguage(signal, { type }, query)).toBe(language)
  })

  it("follows the default of an index", () => {
    const source = { type: "opensearch", query_language: "lucene" } as const
    expect(queryLanguage("logs", source, "level:error")).toBe("lucene")
    expect(queryLanguage("logs", source, "kql: level:error")).toBe("kql")
  })
})
