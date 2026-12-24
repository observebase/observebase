import { EditorView } from "@codemirror/view"
import { act, fireEvent, screen, waitFor, within } from "@testing-library/react"
import { toast } from "sonner"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import type { DatasourceStatus } from "@/datasources/queries"
import { drafting } from "@/test/drafts"
import { fixture, type Partially } from "@/test/api-fixtures"
import {
  appEditor,
  appProblem,
  renderApp,
  type AppRoutes,
} from "@/test/app-router"
import { frame, str, t0 } from "@/test/panel-frames"
import { panelData, stubLayout } from "@/test/panel-render"
import { pageOf } from "@/test/paged"

function status(patch: Partially<DatasourceStatus>): DatasourceStatus {
  return fixture(componentSchemas.DatasourceStatus, {
    source: "file",
    healthy: true,
    health_state: "healthy",
    audience: "everyone",
    ...patch,
  })
}

const loki = status({ uid: "loki", type: "loki", name: "Loki" })
const search = status({
  uid: "es",
  type: "elasticsearch",
  name: "Search",
  index: "logs-*",
})
const ch = status({ uid: "ch", type: "clickhouse", name: "House" })

const agent = (available: boolean) =>
  fixture(componentSchemas.AgentInfo, { available })

const lines = panelData(
  [
    frame([
      { name: "@timestamp", type: "time", values: [t0 + 2000] },
      str("message", ["payment failed"]),
    ]),
  ],
  { rows: 1 }
)

function open(url: string, routes: AppRoutes = {}, available = true) {
  return renderApp(url, {
    principal: appEditor,
    routes: {
      "GET /datasources": pageOf("datasources", [loki, search, ch]),
      "GET /agent": agent(available),
      "POST /datasources/es/query": lines,
      "POST /datasources/loki/query": lines,
      "POST /datasources/ch/query": lines,
      "GET /datasources/es/labels": {
        datasource: "es",
        labels: ["level", "service"],
        truncated: false,
      },
      "GET /datasources/loki/labels": {
        datasource: "loki",
        labels: ["app"],
        truncated: false,
      },
      "POST /datasources/es/lint": { diagnostics: [] },
      ...routes,
    },
  })
}

function q(app: ReturnType<typeof open>): unknown {
  return (app.router.state.location.search as Record<string, unknown>).q
}

async function editor(label: string) {
  const view = EditorView.findFromDOM(
    await screen.findByRole("textbox", { name: label })
  )
  if (view === null) throw new Error("no editor")
  return view
}

async function write(label: string, text: string) {
  const view = await editor(label)
  act(() => {
    view.dispatch({
      changes: { from: 0, to: view.state.doc.length, insert: text },
    })
  })
  return view
}

function paste(target: Element, text: string) {
  fireEvent.paste(target, { clipboardData: { getData: () => text } })
}

function mode(name: string) {
  return screen.getByRole("radio", { name })
}

beforeEach(() => stubLayout(1200, 800))
afterEach(() => {
  toast.dismiss()
  localStorage.clear()
  vi.restoreAllMocks()
})

describe("query mode switch", () => {
  it("moves between modes with the arrow keys", async () => {
    const app = open("/logs/es?q=*")
    await screen.findByRole("list", { name: "Query results log lines" })
    await waitFor(() =>
      expect(mode("Write a query")).not.toHaveAttribute("aria-disabled")
    )
    mode("KQL").focus()
    await app.user.keyboard("{ArrowRight}")
    expect(mode("Write a query")).toHaveAttribute("aria-checked", "true")
    expect(mode("Write a query")).toHaveFocus()
    await app.user.keyboard("{ArrowDown}")
    expect(mode("Builder")).toHaveAttribute("aria-checked", "true")
    await app.user.keyboard("{ArrowUp}")
    expect(mode("Write a query")).toHaveAttribute("aria-checked", "true")
    await app.user.keyboard("{ArrowLeft}")
    expect(mode("KQL")).toHaveAttribute("aria-checked", "true")
    await app.user.keyboard("{Enter}")
    expect(mode("KQL")).toHaveAttribute("aria-checked", "true")
  })

  it("keeps Ask and the builder off when they cannot be used", async () => {
    const app = open(
      `/logs/es?q=${encodeURIComponent("lucene: a:1")}`,
      {},
      false
    )
    await screen.findByRole("list", { name: "Query results log lines" })
    expect(mode("Write a query")).toHaveAccessibleDescription(
      "Add a model key to ask in plain language"
    )
    expect(mode("Builder")).toHaveAccessibleDescription(
      "The builder cannot show this query. Edit it as KQL."
    )
    await app.user.click(mode("Write a query"))
    await app.user.click(mode("Builder"))
    expect(mode("KQL")).toHaveAttribute("aria-checked", "true")
    mode("KQL").focus()
    await app.user.keyboard("{ArrowRight}")
    expect(mode("KQL")).toHaveAttribute("aria-checked", "true")
  })

  it("opens the label browser as the Loki builder and closes it for code", async () => {
    const app = open(`/logs/loki?q=${encodeURIComponent('{app="api"}')}`)
    await screen.findByRole("list", { name: "Query results log lines" })
    await app.user.click(mode("Write a query"))
    expect(mode("Write a query")).toHaveAttribute("aria-checked", "true")
    await app.user.click(mode("Builder"))
    expect(
      await screen.findByRole("region", { name: "Label browser" })
    ).toBeInTheDocument()
    expect(mode("LogQL")).toHaveAttribute("aria-checked", "false")
    await app.user.click(mode("LogQL"))
    expect(
      screen.queryByRole("region", { name: "Label browser" })
    ).not.toBeInTheDocument()
  })

  it("opens on Write a query with the query that ran shown under it", async () => {
    open("/logs/ch")
    await screen.findByRole("list", { name: "Query results log lines" })
    expect(mode("Write a query")).toHaveAttribute("aria-checked", "true")
    expect((await editor("SQL query")).state.doc.toString()).toContain(
      "FROM otel_logs"
    )
  })

  it("offers no builder for ClickHouse", async () => {
    open("/logs/ch?q=SELECT%201")
    await screen.findByRole("radiogroup", { name: "Input mode" })
    expect(
      screen.queryByRole("radio", { name: "Builder" })
    ).not.toBeInTheDocument()
  })
})

describe("query bar", () => {
  it("runs with the modifier and Enter, and checks KQL first", async () => {
    const app = open("/logs/es?q=*")
    await screen.findByRole("list", { name: "Query results log lines" })
    const view = await write("KQL query", "level : error")
    fireEvent.keyDown(view.contentDOM, { key: "Enter" })
    expect(q(app)).toBe("*")
    fireEvent.keyDown(view.contentDOM, { key: "Enter", ctrlKey: true })
    await waitFor(() => expect(q(app)).toBe("level : error"))
    await write("KQL query", "level :")
    await app.user.click(screen.getByRole("button", { name: "Run query" }))
    expect(
      await screen.findByText("A value is missing, column 7")
    ).toBeInTheDocument()
    expect(q(app)).toBe("level : error")
    await write("KQL query", "  ")
    expect(screen.getByRole("button", { name: "Run query" })).toHaveAttribute(
      "title",
      "Write a query first."
    )
  })

  it("runs a Lucene-looking query as Lucene when asked", async () => {
    const app = open(`/logs/es?q=${encodeURIComponent("a:1 AND (b:2")}`)
    const [switchButton] = await screen.findAllByRole("button", {
      name: "Switch to Lucene",
    })
    if (switchButton === undefined) throw new Error("no switch")
    await app.user.click(switchButton)
    await waitFor(() => expect(q(app)).toBe("lucene: a:1 AND (b:2"))
  })

  it("changes the query language from the picker", async () => {
    const app = open("/logs/es?q=level%20%3A%20error")
    await screen.findByRole("list", { name: "Query results log lines" })
    await app.user.click(screen.getByRole("combobox", { name: "Language" }))
    await app.user.click(await screen.findByRole("option", { name: "Lucene" }))
    expect((await editor("KQL query")).state.doc.toString()).toBe(
      "lucene: level : error"
    )
  })

  it("fills the query, range and filters from a pasted Discover link", async () => {
    const app = open("/logs/es?q=*")
    await screen.findByRole("list", { name: "Query results log lines" })
    paste(
      (await editor("KQL query")).contentDOM,
      "https://kibana.example.com/app/discover#/?_g=(time:(from:now-15m,to:now))&_a=(columns:!(message),query:(language:kuery,query:'level:error'),filters:!((meta:(key:service,type:phrase,negate:!f,params:(query:api)))))"
    )
    await waitFor(() => expect(q(app)).toBe("level:error"))
    expect(app.router.state.location.search).toMatchObject({
      from: "now-15m",
      to: "now",
      cols: "message",
    })
    const note = screen.getByText(
      "Filled from a Discover link: query, time range, 1 column, 1 filter."
    )
    await app.user.click(within(note).getByRole("button", { name: "Dismiss" }))
    expect(note).not.toBeInTheDocument()
  })

  it("says when a pasted Discover link cannot be read", async () => {
    open("/logs/es?q=*")
    await screen.findByRole("list", { name: "Query results log lines" })
    paste(
      (await editor("KQL query")).contentDOM,
      "https://kibana.example.com/app/discover#/?_a=(a:1)x"
    )
    expect(
      await screen.findByText("That Discover link could not be read.")
    ).toBeInTheDocument()
  })

  it("keeps the query when a pasted Discover link has none", async () => {
    const app = open("/logs/es?q=*")
    await screen.findByRole("list", { name: "Query results log lines" })
    paste(
      (await editor("KQL query")).contentDOM,
      "https://kibana.example.com/app/discover#/?_g=(time:(from:now-6h,to:now))"
    )
    await waitFor(() =>
      expect(app.router.state.location.search).toMatchObject({
        from: "now-6h",
      })
    )
    expect(q(app)).toBe("*")
  })

  it("leaves a pasted line that is not a Discover link to the editor", async () => {
    open("/logs/es?q=*")
    await screen.findByRole("list", { name: "Query results log lines" })
    paste((await editor("KQL query")).contentDOM, "level : error")
    expect(screen.queryByText(/Discover link/)).not.toBeInTheDocument()
  })

  it("imports a Discover link given to Ask", async () => {
    const app = open("/logs/es?q=*")
    await screen.findByRole("list", { name: "Query results log lines" })
    await app.user.click(mode("Write a query"))
    paste(
      await screen.findByRole("textbox", { name: "Question" }),
      "https://kibana.example.com/app/discover#/?_a=(query:(language:kuery,query:'service:api'))"
    )
    await waitFor(() => expect(q(app)).toBe("service:api"))
    expect(mode("KQL")).toHaveAttribute("aria-checked", "true")
  })

  it("runs the drafted query, leaves Ask on an edit and asks again", async () => {
    const app = open("/logs/es?q=*", {
      ...drafting("/datasources/es/draft-query", {
        query: "level : error",
        language: "kql",
        trace_filters: null,
        explanation: "Finds errors.",
        warnings: [],
      }),
    })
    await screen.findByRole("list", { name: "Query results log lines" })
    await app.user.click(mode("Write a query"))
    await app.user.type(
      await screen.findByRole("textbox", { name: "Question" }),
      "errors{Enter}"
    )
    await waitFor(() => expect(q(app)).toBe("level : error"))
    expect(await screen.findByText("Finds errors.")).toBeInTheDocument()
    await app.user.click(screen.getByRole("button", { name: "Edit as KQL" }))
    expect(mode("KQL")).toHaveAttribute("aria-checked", "true")
    await app.user.click(
      await screen.findByRole("button", { name: "Write again" })
    )
    expect(
      await screen.findByRole("textbox", { name: "Question" })
    ).toHaveValue("errors")
    await write("KQL query", "level : warn")
    expect(mode("KQL")).toHaveAttribute("aria-checked", "true")
  })

  it("goes back to code when a question cannot become a query", async () => {
    const app = open("/logs/es?q=*", {
      ...drafting(
        "/datasources/es/draft-query",
        appProblem(422, "cannot_translate", "Nothing measures that.")
      ),
    })
    await screen.findByRole("list", { name: "Query results log lines" })
    await app.user.click(mode("Write a query"))
    await app.user.type(
      await screen.findByRole("textbox", { name: "Question" }),
      "why{Enter}"
    )
    expect(
      await screen.findByText("I could not turn that into a query.")
    ).toBeInTheDocument()
    expect(mode("KQL")).toHaveAttribute("aria-checked", "true")
  })

  it("names fields the mapping does not have and offers a fix", async () => {
    const app = open(`/logs/es?q=${encodeURIComponent("Service : api")}`, {
      "POST /datasources/es/lint": {
        diagnostics: [
          {
            severity: "warning",
            message: 'unknown field "Service"',
            start: 0,
            end: 6,
          },
        ],
      },
    })
    expect(
      await screen.findByText("Service is not in the logs-* mapping")
    ).toBeInTheDocument()
    await app.user.click(screen.getByRole("button", { name: "Use service" }))
    await waitFor(async () =>
      expect((await editor("KQL query")).state.doc.toString()).toBe(
        "service : api"
      )
    )
    await write("KQL query", "Service : api and level : error")
    await app.user.click(
      await screen.findByRole("button", { name: "Remove this clause" })
    )
    await waitFor(async () =>
      expect((await editor("KQL query")).state.doc.toString()).toBe(
        "level : error"
      )
    )
  })

  it("names the last good run when a run fails", async () => {
    let fail = false
    const app = open("/logs/es?q=*", {
      "POST /datasources/es/query": () =>
        fail ? appProblem(502, "datasource_unavailable", "Bad gateway") : lines,
    })
    await screen.findByRole("list", { name: "Query results log lines" })
    fail = true
    await write("KQL query", "level : error")
    await app.user.click(screen.getByRole("button", { name: "Run query" }))
    expect(
      await screen.findByText(
        / did not answer \(Bad gateway\)\. The last good run was .*, 1 hits\.$/
      )
    ).toBeInTheDocument()
    expect(
      screen.getByRole("link", { name: "Check the datasource" })
    ).toHaveAttribute("href", "/datasources")
  })
})
