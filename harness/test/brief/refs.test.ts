import { describe, expect, test } from "bun:test"

import { contextLine } from "../../src/brief/refs"
import { runBrief } from "../../src/protocol"

describe("contextLine", () => {
  test("names the datasource, language, window and text of a query", () => {
    expect(
      contextLine({
        kind: "query",
        parent_id: "loki",
        name: "loki",
        language: "logql",
        query: '{app="payment"} |= "timeout"',
        from: "now-1h",
        to: "now",
      })
    ).toBe(
      '- query on loki (logql) over now-1h to now: "{app=\\"payment\\"} |= \\"timeout\\""'
    )
  })

  test("leaves out the language and the window a query does not have", () => {
    expect(
      contextLine({
        kind: "query",
        parent_id: "prom",
        name: "prom",
        query: "up",
      })
    ).toBe('- query on prom: "up"')
  })

  test("keeps a multi-line query on one line", () => {
    expect(contextLine({ kind: "query", name: "prom", query: "a\nb" })).toBe(
      '- query on prom: "a\\nb"'
    )
  })

  test("still writes the other kinds as before", () => {
    expect(contextLine({ kind: "time_range", from: "now-1h", to: "now" })).toBe(
      "- time range now-1h to now"
    )
  })

  test("is accepted in a run brief", () => {
    const parsed = runBrief.shape.request.shape.context.safeParse([
      { kind: "query", parent_id: "loki", language: "logql", query: "up" },
    ])
    expect(parsed.success).toBe(true)
  })
})
