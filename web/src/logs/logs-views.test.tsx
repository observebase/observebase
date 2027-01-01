import { screen, waitFor, within } from "@testing-library/react"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture } from "@/test/api-fixtures"
import type { AppRequest } from "@/test/app-router"
import { lastLogsQuery, openLogs, type LogsApp } from "@/test/logs-app"
import { t0 } from "@/test/panel-frames"
import { stubLayout } from "@/test/panel-render"

const minute = 60_000

function at(minutes: number) {
  return new Date(t0 + minutes * minute).toISOString()
}

function address(app: LogsApp) {
  return app.router.state.location.search as Record<string, unknown>
}

beforeEach(() => stubLayout(1200, 800))
afterEach(() => {
  localStorage.clear()
  vi.restoreAllMocks()
})

function jobName(index: number) {
  const letter = String.fromCharCode(97 + (index % 26))
  return letter.repeat(1 + Math.floor(index / 26))
}

describe("the patterns of the lines", () => {
  const patterns = fixture(componentSchemas.LogPatterns, {
    source: "server",
    lines_sampled: 1000,
    lines_matched: 1000,
    truncated: true,
    patterns: Array.from({ length: 60 }, (_, index) => ({
      pattern: `job ${jobName(index)} took <*>`,
      count: index === 0 ? 900 : 60 - index,
      sample: index === 0 ? "job a took 5ms" : "",
      first: at(0),
      last: at(index),
      trend: [],
      level: "info" as const,
    })),
  })
  const routes = { "POST /datasources/loki/log-patterns": patterns }

  function open() {
    return openLogs("loki", '{app="api"}', {
      routes,
      address: { view: "patterns" },
    })
  }

  async function firstRow() {
    return (await screen.findAllByRole("row"))[1]
  }

  it("pages through all of them, and expands and orders them", async () => {
    const app = open()
    expect(
      await screen.findByText("1-50 of at least 60 patterns")
    ).toBeInTheDocument()
    expect(app.sent("POST", "/datasources/loki/log-patterns")).toHaveLength(1)
    expect(await firstRow()).toHaveTextContent("90%")
    await app.user.click(
      screen.getByRole("button", {
        name: "Show a sample line of this pattern",
      })
    )
    expect(await screen.findByText("job a took 5ms")).toBeInTheDocument()
    await app.user.click(screen.getByRole("button", { name: "Next page" }))
    expect(
      await screen.findByText("51-60 of at least 60 patterns")
    ).toBeInTheDocument()
    await app.user.click(
      screen.getByRole("combobox", { name: "Sort patterns" })
    )
    await app.user.click(
      await screen.findByRole("option", { name: "Newest first" })
    )
    expect(
      await screen.findByText("1-50 of at least 60 patterns")
    ).toBeInTheDocument()
    expect(await firstRow()).toHaveTextContent(`job ${jobName(59)} took`)
  })

  it("starts another result on its first page", async () => {
    const app = open()
    await app.user.click(
      await screen.findByRole("button", { name: "Next page" })
    )
    expect(await screen.findByText(/^51-60 of/)).toBeInTheDocument()
    await app.router.navigate({
      to: ".",
      search: (now: object) => ({ ...now, q: '{app="web"}' }),
    } as never)
    expect(await screen.findByText(/^1-50 of/)).toBeInTheDocument()
  })

  it("filters a pattern out of the lines", async () => {
    const app = open()
    const [filterOut] = await screen.findAllByRole("button", {
      name: "Filter out this pattern",
    })
    if (filterOut === undefined) throw new Error("no pattern")
    await app.user.click(filterOut)
    await waitFor(() =>
      expect(lastLogsQuery(app, "loki")).toMatchObject({
        query: '{app="api"} !~ "job a took .*?"',
      })
    )
    expect(address(app)).not.toHaveProperty("view")
  })
})

describe("the filter builder", () => {
  async function editFilter(app: LogsApp, name: string) {
    await app.user.click(
      await screen.findByRole("button", { name: `Edit filter ${name}` })
    )
    return within(await screen.findByRole("dialog"))
  }

  function open(query: string) {
    return openLogs("es", query, { address: { editor: "builder" } })
  }

  async function choose(app: LogsApp, operator: string) {
    await app.user.click(
      within(screen.getByRole("dialog")).getByRole("combobox", {
        name: "Operator",
      })
    )
    await app.user.click(await screen.findByRole("option", { name: operator }))
  }

  it("shows a query that names KQL and keeps the name", async () => {
    const app = open("kql: level : error and boom")
    expect(
      await screen.findByRole("button", { name: "Edit filter boom" })
    ).toBeInTheDocument()
    await app.user.click(
      screen.getByRole("button", { name: "Remove filter boom" })
    )
    await waitFor(() => expect(address(app).q).toBe("kql: level : error"))
  })

  it("changes one filter and keeps the others", async () => {
    const app = open("level : error and duration > 250")
    const form = await editFilter(app, "duration > 250")
    await choose(app, "is less than or equal to")
    await app.user.clear(form.getByLabelText("Value"))
    await app.user.type(form.getByLabelText("Value"), "90")
    await app.user.click(
      form.getByRole("button", { name: "Update filter", hidden: true })
    )
    await waitFor(() =>
      expect(address(app).q).toBe("level : error and duration <= 90")
    )
  })

  it("asks for several values, quoting the ones that need it", async () => {
    const app = open("level : error")
    const form = await editFilter(app, "level : error")
    await choose(app, "is one of")
    await app.user.type(
      form.getByRole("combobox", { name: "Add a value" }),
      "{Enter}very bad{Enter}oops{Enter}"
    )
    await app.user.click(
      form.getByRole("button", { name: "Remove value oops", hidden: true })
    )
    await app.user.click(
      form.getByRole("button", { name: "Update filter", hidden: true })
    )
    await waitFor(() =>
      expect(address(app).q).toBe('level : (error or "very bad")')
    )
  })

  it("searches every field without asking for one", async () => {
    const app = open("level : error")
    const form = await editFilter(app, "level : error")
    await choose(app, "contains")
    expect(
      form.queryByRole("combobox", { name: "Field" })
    ).not.toBeInTheDocument()
    await app.user.click(
      form.getByRole("button", { name: "Update filter", hidden: true })
    )
    await waitFor(() => expect(address(app).q).toBe("error"))
  })
})

describe("a query that cannot be read", () => {
  it("runs the offered repair", async () => {
    const app = openLogs("es", "(level : error and service : api")
    await app.user.click(
      await screen.findByRole("button", {
        name: /: \(level : error\) and service : api$/,
      })
    )
    await waitFor(() =>
      expect(lastLogsQuery(app, "es")).toMatchObject({
        query: "(level : error) and service : api",
      })
    )
  })

  it("moves the repaired query to the builder without running it", async () => {
    const app = openLogs("es", "level : (error or fatal")
    await app.user.click(
      await screen.findByRole("button", { name: "Open in the builder" })
    )
    expect(
      await screen.findByRole("button", {
        name: "Edit filter level : error or fatal",
      })
    ).toBeInTheDocument()
    expect(app.sent("POST", "/datasources/es/query")).toHaveLength(0)
  })
})

describe("the field panel", () => {
  it("reads the values of a field the counts left out", async () => {
    const app = openLogs("loki", '{app="api"}', {
      routes: {
        "POST /datasources/loki/log-facets": (sent: AppRequest) => {
          const asked = JSON.stringify(sent.body).includes('"fields":["app"]')
          return fixture(componentSchemas.LogFacets, {
            sampled: false,
            lines_sampled: 0,
            truncated: false,
            fields: asked
              ? [
                  {
                    name: "app",
                    kind: "label",
                    exact: true,
                    truncated: false,
                    values: [{ value: "api", count: 3 }],
                  },
                ]
              : [],
          })
        },
      },
    })
    const panel = within(
      await screen.findByRole("complementary", { name: "Fields" })
    )
    await app.user.click(await panel.findByRole("button", { name: "app" }))
    await app.user.click(
      await panel.findByRole("button", { name: "Exclude app api" })
    )
    await waitFor(() => expect(address(app).q).toBe('{app="api"} | app!="api"'))
  })

  it("stays hidden once it was hidden", async () => {
    const app = openLogs("loki", '{app="api"}')
    await app.user.click(
      await screen.findByRole("button", { name: "Hide fields" })
    )
    app.unmount()
    const again = openLogs("loki", '{app="api"}')
    await again.user.click(
      await screen.findByRole("button", { name: "Show fields" })
    )
    expect(
      await screen.findByRole("button", { name: "Hide fields" })
    ).toBeInTheDocument()
  })
})
