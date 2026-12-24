import { screen, waitFor, within } from "@testing-library/react"
import { toast } from "sonner"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"

import { setEditorText } from "@/test/dashboard-app"
import { lastLogsQuery, openLogs, type LogsApp } from "@/test/logs-app"
import { stubLayout } from "@/test/panel-render"

import { decodePills, type NewPill } from "./pills"

const plain = { negate: false, pinned: false, paused: false }

function open(uid: string, query: string, pills: NewPill[] = []) {
  return openLogs(uid, query, { pills })
}

function pillsInAddress(app: LogsApp) {
  const { f } = app.router.state.location.search as Record<string, unknown>
  return decodePills(typeof f === "string" ? f : undefined)
}

async function editPill(app: LogsApp, name: string) {
  await app.user.click(
    await screen.findByRole("button", { name: `Filter ${name}` })
  )
  await app.user.click(await screen.findByRole("button", { name: "Edit" }))
  return within(await screen.findByRole("dialog"))
}

type Form = Awaited<ReturnType<typeof editPill>>

async function retype(app: LogsApp, field: HTMLElement, text: string) {
  await app.user.clear(field)
  await app.user.type(field, text)
}

function save(app: LogsApp, form: Form) {
  return app.user.click(
    form.getByRole("button", { name: "Save", hidden: true })
  )
}

beforeEach(() => stubLayout(1200, 800))
afterEach(() => {
  toast.dismiss()
  localStorage.clear()
  vi.restoreAllMocks()
})

describe("editing a filter", () => {
  it("keeps a filter on a parsed Loki field out of the stream selector", async () => {
    const app = open("loki", '{app="api"}', [
      { ...plain, kind: "is", field: "user", value: "ada", line: true },
    ])
    const form = await editPill(app, "user: ada")
    await retype(app, form.getByLabelText("Value"), "bob")
    await save(app, form)
    await screen.findByRole("button", { name: "Filter user: bob" })
    await waitFor(() =>
      expect(lastLogsQuery(app, "loki")).toMatchObject({
        query: '{app="api"} | user="bob"',
      })
    )
  })

  it("asks the streams for a Loki filter moved to another field", async () => {
    const app = open("loki", '{app="api"}', [
      { ...plain, kind: "is", field: "user", value: "ada", line: true },
    ])
    const form = await editPill(app, "user: ada")
    await retype(app, form.getByRole("combobox", { name: "Field" }), "env")
    await save(app, form)
    await waitFor(() =>
      expect(lastLogsQuery(app, "loki")).toMatchObject({
        query: '{app="api", env="ada"}',
      })
    )
  })

  it("turns one value into several and stays pinned", async () => {
    const app = open("es", "*", [
      { ...plain, kind: "is", field: "level", value: "error", pinned: true },
    ])
    const form = await editPill(app, "level: error")
    await app.user.click(form.getByRole("combobox", { name: "Operator" }))
    await app.user.click(
      await screen.findByRole("option", { name: "is one of" })
    )
    const add = form.getByRole("combobox", { name: "Add a value" })
    await app.user.type(add, "{Enter}warn{Enter}fatal{Enter}")
    await app.user.click(
      form.getByRole("button", { name: "Remove value warn", hidden: true })
    )
    await save(app, form)
    await waitFor(() =>
      expect(pillsInAddress(app)).toMatchObject([
        {
          ...plain,
          kind: "oneOf",
          field: "level",
          values: ["error", "fatal"],
          pinned: true,
        },
      ])
    )
    await waitFor(() =>
      expect(lastLogsQuery(app, "es")).toMatchObject({
        query: 'level:("error" or "fatal")',
      })
    )
  })

  it("splits a range with two bounds into two filters", async () => {
    const app = open("es", "*", [
      { ...plain, kind: "range", field: "status", op: ">=", value: "400" },
    ])
    const form = await editPill(app, "status >= 400")
    expect(form.getByLabelText("At least")).toHaveValue("400")
    await app.user.type(form.getByLabelText("At most"), "499")
    await save(app, form)
    await waitFor(() =>
      expect(lastLogsQuery(app, "es")).toMatchObject({
        query: "status >= 400 and status <= 499",
      })
    )
  })

  it.each([
    [">", "Greater than", "At most", "status > 450"],
    ["<", "Less than", "At least", "status < 450"],
  ] as const)(
    "keeps the %s of a range filter whose value changes",
    async (op, bound, other, query) => {
      const app = open("es", "*", [
        { ...plain, kind: "range", field: "status", op, value: "400" },
      ])
      const form = await editPill(app, `status ${op} 400`)
      expect(form.getByLabelText(other)).toHaveValue("")
      await retype(app, form.getByLabelText(bound), "450")
      await save(app, form)
      await waitFor(() =>
        expect(lastLogsQuery(app, "es")).toMatchObject({ query })
      )
    }
  )

  it("keeps a missing-field filter excluding", async () => {
    const app = open("es", "*", [
      { ...plain, kind: "exists", field: "user", negate: true },
    ])
    const form = await editPill(app, "NOT user: exists")
    await retype(app, form.getByRole("combobox", { name: "Field" }), "team")
    await save(app, form)
    await waitFor(() =>
      expect(lastLogsQuery(app, "es")).toMatchObject({ query: "not team:*" })
    )
  })

  it("cannot be saved without a value", async () => {
    const app = open("es", "*", [
      { ...plain, kind: "is", field: "level", value: "error" },
    ])
    const form = await editPill(app, "level: error")
    await app.user.clear(form.getByLabelText("Value"))
    expect(
      form.getByRole("button", { name: "Save", hidden: true })
    ).toBeDisabled()
  })
})

describe("filters and the query", () => {
  it("drops filters that are not pinned on a new query, and brings them back", async () => {
    const app = open("es", "*", [
      { ...plain, kind: "is", field: "level", value: "error" },
      { ...plain, kind: "is", field: "env", value: "prod", pinned: true },
    ])
    await screen.findByRole("button", { name: "Filter level: error" })
    await setEditorText("KQL query", "status:500")
    await app.user.click(screen.getByRole("button", { name: "Run query" }))
    expect(
      await screen.findByText("1 filter cleared; pinned filters kept")
    ).toBeInTheDocument()
    await waitFor(() =>
      expect(lastLogsQuery(app, "es")).toMatchObject({
        query: 'status:500 and env:"prod"',
      })
    )
    await app.user.click(screen.getByRole("button", { name: "Undo" }))
    await waitFor(() =>
      expect(lastLogsQuery(app, "es")).toMatchObject({
        query: 'status:500 and level:"error" and env:"prod"',
      })
    )
  })

  it("says which filters a source or a query cannot take", async () => {
    const app = open("ch", "SELECT * FROM otel_logs", [
      { ...plain, kind: "is", field: "ServiceName", value: "api" },
      { ...plain, kind: "exists", field: "TraceId" },
    ])
    const filters = within(await screen.findByRole("list", { name: "Filters" }))
    const [service, trace] = filters.getAllByRole("listitem")
    expect(service).toHaveTextContent("not applied to this query")
    expect(trace).toHaveTextContent("not applied on ClickHouse")
    await waitFor(() =>
      expect(lastLogsQuery(app, "ch")).toMatchObject({
        query: "SELECT * FROM otel_logs",
      })
    )
  })

  it("says filters wait for KQL under a Lucene query", async () => {
    open("es", "lucene: status:500", [
      { ...plain, kind: "is", field: "level", value: "error" },
    ])
    expect(
      await screen.findByText(
        "Filters are not applied: switch the query to KQL."
      )
    ).toBeInTheDocument()
  })
})
