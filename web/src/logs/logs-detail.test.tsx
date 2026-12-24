import { screen, waitFor, within } from "@testing-library/react"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"

import type { WireFrame } from "@/dashboards/queries"
import { lastLogsQuery, openLogs, type LogsApp } from "@/test/logs-app"
import { frame, str, t0 } from "@/test/panel-frames"
import { stubLayout } from "@/test/panel-render"

import type { NewPill } from "./pills"

const time: WireFrame["fields"][number] = {
  name: "Timestamp",
  type: "time",
  values: [t0],
}

function open(
  uid: string,
  query: string,
  frames: WireFrame[],
  pills: NewPill[] = []
) {
  return openLogs(uid, query, { frames, pills })
}

async function openLine(app: LogsApp, message: string, title: string) {
  const list = await screen.findByRole("list", {
    name: "Query results log lines",
  })
  await app.user.click(
    within(list).getByRole("button", { name: new RegExp(message) })
  )
  return within(await screen.findByRole("complementary", { name: title }))
}

function rowsOf(panel: Awaited<ReturnType<typeof openLine>>, title: string) {
  const group = within(panel.getByRole("region", { name: title }))
  const names = group.getAllByRole("term").map((item) => item.textContent)
  const values = group
    .getAllByRole("definition")
    .filter((_, index) => index % 2 === 0)
    .map((item) => item.textContent)
  return Object.fromEntries(names.map((name, index) => [name, values[index]]))
}

beforeEach(() => stubLayout(1200, 800))
afterEach(() => {
  localStorage.clear()
  vi.restoreAllMocks()
})

describe("the detail of a ClickHouse row", () => {
  const row = [
    frame([
      time,
      str("SeverityText", ["ERROR"]),
      str("Body", ["payment failed"]),
      str("ServiceName", ["api"]),
      str("user", ["o'neil"]),
    ]),
  ]
  const query = "SELECT * FROM otel_logs WHERE a = 1 LIMIT 5"

  it("parts columns from attributes and leaves out the line itself", async () => {
    const app = open("ch", query, row)
    const panel = await openLine(app, "payment failed", "Line")
    expect(rowsOf(panel, "Columns")).toMatchObject({ ServiceName: "api" })
    expect(rowsOf(panel, "Columns")).not.toHaveProperty("Body")
    expect(rowsOf(panel, "Attributes")).toEqual({ user: "o'neil" })
    expect(
      panel.queryByRole("button", { name: "Require user" })
    ).not.toBeInTheDocument()
  })

  it("filters on an attribute with its value quoted for SQL", async () => {
    const app = open("ch", query, row)
    const panel = await openLine(app, "payment failed", "Line")
    await app.user.click(
      panel.getByRole("button", { name: "Exclude user o'neil" })
    )
    await waitFor(() =>
      expect(lastLogsQuery(app, "ch")).toMatchObject({
        query:
          "SELECT * FROM otel_logs WHERE a = 1 AND LogAttributes['user'] != 'o\\'neil' LIMIT 5",
      })
    )
  })
})

describe("the detail of a search document", () => {
  const document = [
    frame([
      { name: "@timestamp", type: "time", values: [t0] },
      str("message", ["payment failed"]),
      str("level", ["error"]),
      str("_index", ["logs-1"]),
      str("host.name", ["web-1"]),
    ]),
  ]

  it("lets a field be required, but not the index it came from", async () => {
    const app = open("es", "*", document)
    const panel = await openLine(app, "payment failed", "Document")
    expect(rowsOf(panel, "Other fields")).toMatchObject({
      "host.name": "web-1",
    })
    expect(
      panel.queryByRole("button", { name: "Include _index logs-1" })
    ).not.toBeInTheDocument()
    await app.user.click(
      panel.getByRole("button", { name: "Require host.name" })
    )
    await waitFor(() =>
      expect(lastLogsQuery(app, "es")).toMatchObject({ query: "host.name:*" })
    )
  })

  it("offers no filter that is already on, or that Lucene cannot take", async () => {
    const pill = { kind: "is", field: "host.name", value: "web-1" } as const
    const app = open("es", "*", document, [
      { ...pill, negate: false, pinned: false, paused: false },
    ])
    const panel = await openLine(app, "payment failed", "Document")
    expect(
      panel.getByRole("button", { name: "Include host.name web-1" })
    ).toHaveAttribute("aria-disabled", "true")
    expect(
      panel.getByRole("button", { name: "Exclude host.name web-1" })
    ).not.toHaveAttribute("aria-disabled", "true")
    app.unmount()
    const lucene = await openLine(
      open("es", "lucene: status:500", document),
      "payment failed",
      "Document"
    )
    expect(
      lucene.getByRole("button", { name: "Exclude host.name web-1" })
    ).toHaveAttribute("aria-disabled", "true")
  })
})

describe("the detail of a Loki line", () => {
  it("keeps parsed fields and metadata apart from indexed labels", async () => {
    const app = open("loki", '{app="api"} | json', [
      frame([time, str("Line", ["payment failed"]), str("status", ["500"])], {
        labels: { app: "api", pod: "api-1", trace_id: "abc" },
      }),
    ])
    const panel = await openLine(app, "payment failed", "Line")
    expect(rowsOf(panel, "Labels")).toEqual({ app: "api" })
    expect(rowsOf(panel, "Parsed fields")).toEqual({ status: "500" })
    expect(rowsOf(panel, "Structured metadata")).toEqual({
      pod: "api-1",
      trace_id: "abc",
    })
    await app.user.click(
      panel.getByRole("button", { name: "Include pod api-1" })
    )
    await waitFor(() =>
      expect(lastLogsQuery(app, "loki")).toMatchObject({
        query: '{app="api"} | json | pod="api-1"',
      })
    )
  })

  it("shows the line as JSON with every label of its stream", async () => {
    const app = open("loki", '{app="api"}', [
      frame([time, str("Line", ["payment failed"]), str("level", ["error"])], {
        labels: { app: "api", level: "error" },
      }),
    ])
    const panel = await openLine(app, "payment failed", "Line")
    await app.user.click(panel.getByRole("tab", { name: "JSON" }))
    const shown = (await panel.findByText(/"message"/)).textContent
    expect(JSON.parse(shown)).toMatchObject({
      time: new Date(t0).toISOString(),
      level: "Error",
      message: "payment failed",
      labels: { app: "api", level: "error" },
    })
  })
})
