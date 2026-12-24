import { screen } from "@testing-library/react"
import { describe, expect, it } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture } from "@/test/api-fixtures"
import { renderWithProviders, testQueryClient } from "@/test/render"

import { compareBody, traceCompareQuery, type TraceCompare } from "./compare"
import { ComparePanel } from "./compare-panel"
import type { Selection } from "./scatter"
import type { TraceRow } from "./trace-rows"

const datasource = fixture(componentSchemas.DatasourceStatus, {
  uid: "ch",
  type: "clickhouse",
  name: "ClickHouse",
  source: "file",
  healthy: true,
  health_state: "healthy",
  audience: "everyone",
  trace_search: true,
})

const row = (traceId: string, start: number): TraceRow => ({
  traceId,
  start,
  service: "cart",
  span: "GET",
  durationMs: 100,
  spans: 1,
  errors: 0,
})

const rows = [row("a".repeat(32), 1000), row("b".repeat(32), 5000)]
const selection: Selection = { from: 0, to: 2000, minMs: 0, maxMs: null }
const range = { from: "now-1h", to: "now" }

const difference = (attribute: string, value: string) => ({
  attribute,
  value,
  selected_share: 1,
  baseline_share: 0,
  selected_count: 1,
  baseline_count: 0,
})

const result: TraceCompare = {
  selected: { requested: 1, read: 1 },
  baseline: { requested: 1, read: 1 },
  attributes: 2,
  partial: false,
  truncated: false,
  differences: [
    difference("name", "GET"),
    difference("span.rpc.system", "grpc"),
  ],
}

function renderPanel(filterFor: () => Record<string, string> | null) {
  const queryClient = testQueryClient()
  queryClient.setQueryData(
    traceCompareQuery(datasource.uid, compareBody(rows, selection, range))
      .queryKey,
    result
  )
  return renderWithProviders(
    <ComparePanel
      datasource={datasource}
      rows={rows}
      selection={selection}
      range={range}
      filterFor={filterFor}
      onFilter={() => undefined}
    />,
    { queryClient }
  )
}

describe("ComparePanel", () => {
  it("keeps a Filter button on a row the source cannot filter, disabled with the reason", async () => {
    renderPanel((): null => null)
    const buttons = await screen.findAllByRole("button", { name: /^Filter/ })
    expect(buttons).toHaveLength(2)
    for (const button of buttons) {
      expect(button).toHaveAttribute("aria-disabled", "true")
      expect(button).not.toHaveAttribute("title")
      expect(button.parentElement).toHaveAttribute(
        "title",
        "This source cannot narrow the search by this attribute."
      )
      expect(button).toHaveAccessibleDescription(
        "This source cannot narrow the search by this attribute."
      )
    }
  })

  it("enables the Filter button on a row it can filter", async () => {
    renderPanel(() => ({ span: "GET" }))
    const buttons = await screen.findAllByRole("button", { name: /^Filter/ })
    expect(buttons).toHaveLength(2)
    for (const button of buttons) {
      expect(button).not.toHaveAttribute("aria-disabled", "true")
    }
  })
})
