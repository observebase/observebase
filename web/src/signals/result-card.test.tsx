import { screen, within } from "@testing-library/react"
import { describe, expect, it, vi } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture } from "@/test/api-fixtures"
import { pageOf } from "@/test/paged"
import { fakeApi, renderSignedIn } from "@/test/signed-in"

import { ResultCard, searchDraft } from "./result-card"
import type { RunResult } from "./result-model"

const base = {
  datasource_uid: "loki",
  from: "2026-12-12T13:00:00Z",
  to: "2026-12-12T14:00:00Z",
}

const logs: RunResult = fixture(componentSchemas.RunResult, {
  ...base,
  signal: "logs",
  language: "logql",
  query: '{service="payment"} |= "timeout"',
  summary: "418 lines · 2 patterns",
  snapshot: {
    histogram: [
      { at: "2026-12-12T13:00:00Z", count: 2 },
      { at: "2026-12-12T13:30:00Z", count: 40 },
    ],
    patterns: [
      { pattern: "upstream timeout after <*> s", count: 1240, new: true },
      { pattern: "connection pool exhausted", count: 41, new: false },
    ],
    lines: [
      {
        at: "2026-12-12T13:59:58.114Z",
        text: "upstream timeout order=ord_88213",
      },
    ],
  },
})

const traces: RunResult = fixture(componentSchemas.RunResult, {
  ...base,
  datasource_uid: "tempo",
  signal: "traces",
  language: "traceql",
  query: "{ duration > 2s }",
  summary: "312 traces · slowest first",
  snapshot: {
    traces: [
      {
        id: "7c1e9a4b5d6f7081",
        root_span: "checkout POST /checkout",
        duration_ms: 31_400,
        spans: 48,
        error: true,
      },
      {
        id: "a03f51aa5d6f7081",
        root_span: "checkout POST /checkout",
        duration_ms: 6_300,
        spans: 39,
        error: false,
      },
    ],
  },
})

const metrics: RunResult = fixture(componentSchemas.RunResult, {
  ...base,
  datasource_uid: "prom",
  signal: "metrics",
  language: "promql",
  query: "histogram_quantile(0.95, rate(http_duration_bucket[5m]))",
  summary: "p95 now 1.8 s, was 420 ms",
  snapshot: {
    series: [
      {
        name: "checkout",
        points: [
          [1_000, 0.4],
          [2_000, 1.8],
        ],
      },
    ],
  },
})

function serve() {
  return fakeApi({
    "GET /datasources": pageOf("datasources", [
      fixture(componentSchemas.DatasourceStatus, {
        uid: "loki",
        name: "Loki prod",
        type: "loki",
      }),
    ]),
    "GET /dashboards": {
      dashboards: [
        fixture(componentSchemas.DashboardListItem, {
          id: "d1",
          title: "Checkout",
          permissions: { edit: true },
        }),
        fixture(componentSchemas.DashboardListItem, {
          id: "d2",
          title: "Read only",
          permissions: { edit: false },
        }),
      ],
      next_cursor: null,
    },
    "POST /runs": {
      request: fixture(componentSchemas.AgentRequest, {
        id: "r9",
        chat_id: "c9",
        status: "queued",
      }),
    },
  })
}

const origin = { chat: "c1", message: "m1" }

describe("ResultCard", () => {
  it.each([
    [
      "logs",
      { ...logs, snapshot: { histogram: [], patterns: [], lines: [] } },
      "Open in Logs",
    ],
    ["traces", { ...traces, snapshot: { traces: [] } }, "Open in Traces"],
    ["metrics", { ...metrics, snapshot: { series: [] } }, "Open in Metrics"],
  ])("takes one line when no %s matched", async (_, result, open) => {
    fakeApi({ "GET /datasources": pageOf("datasources", []) })
    await renderSignedIn(<ResultCard result={result} origin={null} />)
    expect(await screen.findByText(/^No matches in /)).toBeVisible()
    expect(screen.getByText(result.query)).toBeVisible()
    expect(screen.getByRole("link", { name: open })).toBeVisible()
    expect(screen.queryByRole("button", { name: "Save search" })).toBeNull()
  })

  it("shows a logs card with its code strip, patterns and lines", async () => {
    serve()
    await renderSignedIn(<ResultCard result={logs} origin={origin} />)
    const card = screen.getByRole("region", { name: "LogQL result" })
    expect(within(card).getByText("LogQL")).toBeVisible()
    expect(
      within(card).getByText('{service="payment"} |= "timeout"')
    ).toBeVisible()
    expect(await within(card).findByText("Loki prod")).toBeVisible()
    expect(
      within(card).getByRole("button", { name: "Copy query" })
    ).toBeVisible()
    expect(within(card).getByText("upstream timeout after <*> s")).toBeVisible()
    expect(within(card).getByText("new")).toBeVisible()
    expect(within(card).getByText("1,240")).toBeVisible()
    expect(
      within(card).getByText("upstream timeout order=ord_88213")
    ).toBeVisible()
    expect(
      within(card).getByRole("img", { name: "Lines over time" })
    ).toBeVisible()
    expect(
      within(card).getByRole("button", { name: "Save search" })
    ).toBeVisible()
    expect(
      within(card).queryByRole("button", { name: "Add to a dashboard" })
    ).toBeNull()
  })

  it("opens the explorer with the query, the range and the chat", async () => {
    serve()
    await renderSignedIn(<ResultCard result={logs} origin={origin} />)
    const link = screen.getByRole("link", { name: "Open in Logs · 418 lines" })
    const target = new URL(link.getAttribute("href") ?? "", "http://x")
    expect(target.pathname).toBe("/logs/loki")
    expect(target.searchParams.get("q")).toBe(
      '{service="payment"} |= "timeout"'
    )
    expect(target.searchParams.get("from")).toBe(
      String(Date.parse("2026-12-12T13:00:00Z"))
    )
    expect(target.searchParams.get("chat")).toBe("c1")
    expect(target.searchParams.get("message")).toBe("m1")
  })

  it("shows a traces card as rows with the failed one marked", async () => {
    serve()
    await renderSignedIn(<ResultCard result={traces} origin={origin} />)
    const card = screen.getByRole("region", { name: "TraceQL result" })
    expect(within(card).getByText("7c1e9a")).toBeVisible()
    expect(within(card).getByText("31.4 s")).toBeVisible()
    expect(within(card).getByText("48 spans")).toBeVisible()
    expect(within(card).getAllByText("Failed")).toHaveLength(1)
    expect(
      within(card).getByRole("link", { name: "Open in Traces · 312 traces" })
    ).toBeVisible()
    expect(
      within(card).queryByRole("button", { name: "Add to a dashboard" })
    ).toBeNull()
  })

  it("labels the values and the times of a metrics chart", async () => {
    serve()
    const minute = 60_000
    const start = Date.parse("2026-12-12T13:00:00Z")
    const points = Array.from({ length: 61 }, (_, index) => [
      start + index * minute,
      index / 40,
    ])
    await renderSignedIn(
      <ResultCard
        result={{ ...metrics, snapshot: { series: [{ name: "a", points }] } }}
        origin={null}
      />
    )
    for (const label of ["0.0", "0.5", "1.0", "1.5"]) {
      expect(screen.getByText(label)).toBeVisible()
    }
    expect(screen.getAllByText(/^\d\d:(00|15|30|45)$/)).toHaveLength(3)
  })

  it("draws a metric that stays at zero", async () => {
    serve()
    const points = [
      [1_000, 0],
      [2_000, 0],
    ]
    await renderSignedIn(
      <ResultCard
        result={{ ...metrics, snapshot: { series: [{ name: "a", points }] } }}
        origin={null}
      />
    )
    expect(screen.getByRole("img", { name: "a" }).innerHTML).not.toContain(
      "NaN"
    )
  })

  it("starts a revise run on the picked dashboard with the query", async () => {
    const api = serve()
    const { user } = await renderSignedIn(
      <ResultCard result={metrics} origin={null} />
    )
    await user.click(screen.getByRole("button", { name: "Add to a dashboard" }))
    expect(
      screen.queryByRole("button", { name: "Read only" })
    ).not.toBeInTheDocument()
    await user.click(await screen.findByRole("button", { name: "Checkout" }))
    await vi.waitFor(() => expect(api.sent("POST", "/runs")).toHaveLength(1))
    const body = api.sent("POST", "/runs")[0]?.body
    expect(body).toMatchObject({ kind: "revise", dashboard_id: "d1" })
    expect(JSON.stringify(body)).toContain(
      "histogram_quantile(0.95, rate(http_duration_bucket[5m]))"
    )
  })

  it("shows a metrics card as a chart that can go onto a dashboard", async () => {
    serve()
    await renderSignedIn(<ResultCard result={metrics} origin={null} />)
    const card = screen.getByRole("region", { name: "PromQL result" })
    expect(within(card).getByRole("img", { name: "checkout" })).toBeVisible()
    expect(
      within(card).getByRole("link", { name: "Open in Metrics" })
    ).toBeVisible()
    expect(
      within(card).getByRole("button", { name: "Add to a dashboard" })
    ).toBeVisible()
  })
})

describe("searchDraft", () => {
  it("saves the card's window as epoch milliseconds", () => {
    expect(searchDraft(logs)).toMatchObject({
      kind: "logs",
      datasource_uid: "loki",
      from: String(Date.parse("2026-12-12T13:00:00Z")),
      to: String(Date.parse("2026-12-12T14:00:00Z")),
    })
  })

  it("keeps a time it cannot read as it was stored", () => {
    expect(searchDraft({ ...logs, from: "soon" })).toMatchObject({
      from: "soon",
    })
  })
})
