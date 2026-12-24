import { screen, waitFor, within } from "@testing-library/react"
import { describe, expect, it } from "vitest"

import { fakeServer, problem } from "@/test/fake-server"
import { renderWithProviders } from "@/test/render"

import { MetricsBrowser } from "./metrics-browser"

type Routes = Parameters<typeof fakeServer>[0]

function browser(type: string, routes: Routes = {}) {
  const server = fakeServer({
    "GET /datasources/{uid}/metrics": {
      metrics: [{ name: "http_requests_total" }, { name: "http.duration" }],
      truncated: false,
    },
    "GET /datasources/{uid}/labels": {
      labels: ["job", "http.route"],
      truncated: false,
    },
    "GET /datasources/{uid}/labels/{name}/values": {
      values: ['a "quoted" value'],
      truncated: false,
    },
    ...routes,
  })
  const inserted: string[] = []
  const app = renderWithProviders(
    <MetricsBrowser
      datasourceUid="ds"
      datasourceType={type}
      onInsert={(plan) => inserted.push(plan("", 0, 0).insert)}
    />
  )
  const asked = (path: string) =>
    server
      .calls("GET", path)
      .map((request) => Object.fromEntries(new URLSearchParams(request.search)))
  return {
    ...app,
    inserted,
    asked,
    pick: async (name: string) =>
      app.user.click(await screen.findByRole("button", { name })),
  }
}

describe("the metrics browser", () => {
  it("inserts a Prometheus metric, then a matcher for one of its labels", async () => {
    const { pick, inserted, asked } = browser("prometheus")
    expect(screen.getByRole("button", { name: "Insert metric" })).toBeDisabled()
    await pick("http.duration")
    await pick("Insert metric")
    await pick("http.route")
    await pick('a "quoted" value')
    expect(inserted).toEqual([
      '{"http.duration"}',
      '{"http.route"="a \\"quoted\\" value"}',
    ])
    expect(asked("/datasources/ds/labels")).toEqual([
      { metric: "http.duration", limit: "100" },
    ])
  })

  it("goes back from a label's values, and to the labels of another metric", async () => {
    const { pick } = browser("prometheus")
    await pick("http_requests_total")
    await pick("job")
    expect(await screen.findByRole("list", { name: "Values" })).toBeVisible()
    await pick("Back to labels")
    expect(await screen.findByRole("list", { name: "Labels" })).toBeVisible()
    await pick("job")
    await pick("http.duration")
    expect(await screen.findByRole("list", { name: "Labels" })).toBeVisible()
  })

  it("offers ClickHouse its log and trace tables beside the metrics", async () => {
    const { user, pick, inserted, asked } = browser("clickhouse", {
      "GET /datasources/{uid}/metrics": ({ search }) => ({
        metrics: search.includes("search")
          ? []
          : [{ name: "queue's", table: "otel_metrics_sum" }],
        truncated: false,
      }),
    })
    await pick("queue's otel_metrics_sum")
    await pick("Insert metric")
    await pick("job")
    await waitFor(() =>
      expect(asked("/datasources/ds/labels")).toEqual([
        { metric: "queue's", table: "otel_metrics_sum", limit: "100" },
      ])
    )
    await user.type(
      screen.getByRole("textbox", { name: "Search metrics" }),
      "TRACES"
    )
    await waitFor(() =>
      expect(
        screen.queryByRole("button", { name: "otel_logs (table)" })
      ).toBeNull()
    )
    await pick("otel_traces (table)")
    await pick("Insert table")
    expect(inserted).toEqual(["MetricName = 'queue\\'s'", "otel_traces"])
  })

  it("searches the labels once there are more than it lists", async () => {
    const { user, pick, asked } = browser("prometheus", {
      "GET /datasources/{uid}/labels": ({ search }) =>
        search.includes("search")
          ? { labels: ["zone"], truncated: false }
          : { labels: ["job"], truncated: true },
    })
    await pick("http_requests_total")
    expect(await screen.findByText("Showing the first 100.")).toBeVisible()
    await user.type(
      screen.getByRole("textbox", { name: "Search labels" }),
      "zo"
    )
    expect(await screen.findByRole("button", { name: "zone" })).toBeVisible()
    expect(asked("/datasources/ds/labels").at(-1)).toEqual({
      search: "zo",
      metric: "http_requests_total",
      limit: "100",
    })
    expect(asked("/datasources/ds/metrics")).toHaveLength(1)
  })

  it("says when nothing matches, and retries a list that failed", async () => {
    let up = false
    const { user, pick } = browser("prometheus", {
      "GET /datasources/{uid}/labels": () =>
        up ? { labels: [], truncated: false } : problem(500, "internal"),
    })
    await pick("http_requests_total")
    const labels = within(await screen.findByRole("list", { name: "Labels" }))
    expect(await labels.findByText("Could not load names.")).toBeVisible()
    up = true
    await user.click(labels.getByRole("button", { name: "Retry" }))
    expect(await labels.findByText("No labels found.")).toBeVisible()
  })
})
