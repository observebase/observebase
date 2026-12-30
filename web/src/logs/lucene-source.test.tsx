import { fireEvent, screen, waitFor, within } from "@testing-library/react"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture } from "@/test/api-fixtures"
import { setEditorText } from "@/test/dashboard-app"
import { lastLogsQuery, openLogs, type LogsApp } from "@/test/logs-app"
import { stubLayout } from "@/test/panel-render"

const plain = { negate: false, pinned: false, paused: false }
const levelIsError = {
  ...plain,
  kind: "is" as const,
  field: "level",
  value: "error",
}

function address(app: LogsApp) {
  return app.router.state.location.search as Record<string, unknown>
}

async function choose(app: LogsApp, form: string) {
  await app.user.click(screen.getByRole("combobox", { name: "Language" }))
  await app.user.click(await screen.findByRole("option", { name: form }))
}

beforeEach(() => stubLayout(1200, 800))
afterEach(() => {
  localStorage.clear()
  vi.restoreAllMocks()
})

describe("a source that reads Lucene by default", () => {
  it("names the language of a query without a prefix", async () => {
    const app = openLogs("lucene", "level:error AND status:500")
    expect(await screen.findByRole("radio", { name: "Lucene" })).toBeVisible()
    expect(
      screen.getByRole("combobox", { name: "Language" })
    ).toHaveTextContent("Lucene")
    expect(
      screen.getByRole("link", { name: "Lucene reference" })
    ).toBeInTheDocument()
    await waitFor(() =>
      expect(lastLogsQuery(app, "lucene")).toMatchObject({
        query: "level:error AND status:500",
      })
    )
  })

  it("keeps the kql: prefix when KQL is chosen, and drops it for Lucene", async () => {
    const app = openLogs("lucene", "status:500")
    await screen.findByRole("radio", { name: "Lucene" })
    await choose(app, "KQL")
    await app.user.click(screen.getByRole("button", { name: "Run query" }))
    await waitFor(() => expect(address(app).q).toBe("kql: status:500"))
    await choose(app, "Lucene")
    await app.user.click(screen.getByRole("button", { name: "Run query" }))
    await waitFor(() => expect(address(app).q).toBe("status:500"))
  })

  it("does not check Lucene text as KQL", async () => {
    const app = openLogs("lucene", "*")
    await screen.findByRole("radio", { name: "Lucene" })
    await setEditorText("Lucene query", "status:{500 TO 599}")
    await app.user.click(screen.getByRole("button", { name: "Run query" }))
    await waitFor(() =>
      expect(lastLogsQuery(app, "lucene")).toMatchObject({
        query: "status:{500 TO 599}",
      })
    )
    expect(await screen.findByText("payment failed")).toBeInTheDocument()
  })

  it("writes filters on the opening query as KQL", async () => {
    const app = openLogs("lucene", "*", { pills: [levelIsError] })
    await waitFor(() =>
      expect(lastLogsQuery(app, "lucene")).toMatchObject({
        query: 'kql: level:"error"',
      })
    )
  })

  it("leaves a Lucene query alone and says why the filters wait", async () => {
    const app = openLogs("lucene", "status:500", { pills: [levelIsError] })
    expect(
      await screen.findByText(
        "Filters are not applied: switch the query to KQL."
      )
    ).toBeInTheDocument()
    await waitFor(() =>
      expect(lastLogsQuery(app, "lucene")).toMatchObject({
        query: "status:500",
      })
    )
  })

  it("keeps the builder and the line filters off a Lucene query", async () => {
    const app = openLogs("lucene", "status:500", {
      address: { editor: "builder" },
    })
    expect(
      await screen.findByRole("radio", { name: "Builder" })
    ).toHaveAttribute("aria-disabled", "true")
    await app.user.click(await screen.findByText("payment failed"))
    expect(
      await screen.findByRole("button", {
        name: "Exclude message payment failed",
      })
    ).toHaveAttribute("aria-disabled", "true")
  })

  it("writes the first filter of the builder as KQL", async () => {
    const app = openLogs("lucene", "*", { address: { editor: "builder" } })
    await app.user.click(
      await screen.findByRole("button", { name: "Add a filter" })
    )
    const form = within(await screen.findByRole("dialog"))
    await app.user.type(form.getByRole("combobox", { name: "Field" }), "level")
    await app.user.type(form.getByLabelText("Value"), "error")
    await app.user.click(
      form.getByRole("button", { name: "Add filter", hidden: true })
    )
    await waitFor(() => expect(address(app).q).toBe("kql: * and level : error"))
  })

  it("keeps a counted value as KQL", async () => {
    const app = openLogs("lucene", "*", {
      routes: {
        "POST /datasources/lucene/log-facets": fixture(
          componentSchemas.LogFacets,
          {
            fields: [
              {
                name: "level",
                kind: "keyword",
                values: [{ value: "error", count: 3 }],
              },
            ],
          }
        ),
      },
    })
    const fields = within(
      await screen.findByRole("complementary", { name: "Fields" })
    )
    await app.user.click(await fields.findByRole("button", { name: /level/ }))
    await app.user.click(
      await screen.findByRole("button", { name: "Include level error" })
    )
    await waitFor(() => expect(address(app).q).toBe('kql: level:"error"'))
  })

  it("keeps the lines of a pattern as KQL", async () => {
    const app = openLogs("lucene", "*", {
      address: { view: "patterns" },
      routes: {
        "POST /datasources/lucene/log-patterns": fixture(
          componentSchemas.LogPatterns,
          {
            source: "elasticsearch",
            patterns: [{ pattern: "payment failed", count: 3 }],
          }
        ),
      },
    })
    await app.user.click(
      await screen.findByRole("button", { name: "Filter out this pattern" })
    )
    await waitFor(() =>
      expect(address(app).q).toBe(
        'kql: not (message:"payment" and message:"failed")'
      )
    )
  })

  it("adds a filter from a line", async () => {
    const app = openLogs("lucene", "*")
    await app.user.click(await screen.findByText("payment failed"))
    await app.user.click(
      await screen.findByRole("button", {
        name: "Exclude message payment failed",
      })
    )
    await waitFor(() =>
      expect(lastLogsQuery(app, "lucene")).toMatchObject({
        query: 'kql: not message:"payment failed"',
      })
    )
  })

  it("runs a pasted Discover query in the language it was written in", async () => {
    const app = openLogs("lucene", "*")
    await screen.findByRole("radio", { name: "Lucene" })
    fireEvent.paste(screen.getByRole("textbox", { name: "Lucene query" }), {
      clipboardData: {
        getData: () =>
          "https://kibana.example.com/app/discover#/?_a=(query:(language:kuery,query:'a:1%20or%20b:2'))",
      },
    })
    await waitFor(() => expect(address(app).q).toBe("kql: a:1 or b:2"))
  })
})
