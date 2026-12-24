import type { ReactNode } from "react"
import { screen, waitFor, within } from "@testing-library/react"
import { describe, expect, it } from "vitest"

import type { DataPanel } from "@/spec"
import { dataPanel, frame, num, other, series, str } from "@/test/panel-frames"
import {
  anchorsOf,
  hitAt,
  renderPanel,
  preparePanelEnvironment,
} from "@/test/panel-render"

import { ActionProvider } from "../actions/action-context"
import { createFieldResolver } from "../field-config"
import { must } from "../must"
import { prepareFrames } from "../transforms"
import {
  fillTextColor,
  jsonView,
  pillHue,
  pillLabels,
} from "./cells/cell-model"
import { sparkRange, sparkShape } from "./cells/sparkline-shape"
import {
  clearFilter,
  distinctValues,
  filterRows,
  toggleValue,
} from "./column-filter"
import { footerRows, tableModel } from "./table-model"

preparePanelEnvironment(800, 400)

const hosts = frame([
  str("host", ["web-1", "db-1", "web-2"]),
  num("cpu", [42, 91, 7]),
  num("mem", [0.5, 0.9, null]),
  str("tags", ["prod, eu", "prod", ""]),
  str("meta", ['{"zone":"a"}', "[1,2]", "plain"]),
  other("trend", [[1, 3, 2], [null, 5], ["x"]]),
  str("icon", ["https://cdn.io/a.png", "", "/local.png"]),
  str("notes", ["**bold**", "_em_", "`code`"]),
])

function table(
  display: Record<string, unknown> = {},
  props: Partial<DataPanel> = {}
) {
  return dataPanel("table", {
    datasource: "pg",
    display,
    ...props,
  })
}

function grid() {
  return screen.getByRole("region", { name: "Panel table" })
}

function column(name: string) {
  return within(grid())
    .getAllByRole("gridcell")
    .filter((cell) => cell.getAttribute("col-id") === `field:${name}`)
    .map((cell) => cell.textContent)
}

async function renderTable(...args: Parameters<typeof renderPanel>) {
  const rendered = await renderPanel(...args)
  await within(grid()).findAllByRole("gridcell", {}, { timeout: 10_000 })
  return rendered
}

const cells = [
  {
    match: { field: "cpu" },
    cell: { type: "gauge", gaugeStyle: "lcd", valueMode: "color" },
    max: 100,
  },
  {
    match: { field: "mem" },
    cell: { type: "background", wholeRow: true },
    unit: "percentunit",
  },
  { match: { field: "tags" }, cell: { type: "pill" } },
  { match: { field: "meta" }, cell: { type: "json" }, inspect: true },
  { match: { field: "trend" }, cell: { type: "sparkline" }, style: "bars" },
  {
    match: { field: "icon" },
    cell: { type: "image", imageAlt: "Icon", imageTitle: "Host icon" },
  },
  {
    match: { field: "notes" },
    cell: { type: "markdown", dynamicHeight: true },
  },
]

describe("table panel", () => {
  it("shows every field as a column with the plain cell", async () => {
    await renderTable(table(), [hosts])
    expect(
      within(grid())
        .getAllByRole("columnheader")
        .map((header) => header.textContent)
    ).toEqual(["host", "cpu", "mem", "tags", "meta", "trend", "icon", "notes"])
    expect(column("host")).toEqual(["web-1", "db-1", "web-2"])
  }, 20_000)

  it("draws each cell type", async () => {
    await renderTable(
      table({ cellHeight: "auto", maxRowHeight: 80 }, {
        thresholds: [{ color: "ok" }, { color: "critical", value: 80 }],
        overrides: cells,
      } as Partial<DataPanel>),
      [hosts]
    )
    expect(column("cpu")).toEqual(["42, OK", "91, Critical", "7, OK"])
    expect(column("tags")[0]).toBe("prodeu")
    expect(column("meta")).toEqual([
      '{"zone":"a"}{\n  "zone": "a"\n}',
      "[1,2][\n  1,\n  2\n]",
      "plain",
    ])
    expect(screen.getAllByAltText("Icon")[0]?.parentElement).toHaveAttribute(
      "title",
      "Host icon"
    )
    expect(column("icon")[1]).toBe("-")
    expect(within(grid()).getByText("bold").tagName).toBe("STRONG")
    expect(
      grid().querySelectorAll("svg rect, svg path").length
    ).toBeGreaterThan(0)
  }, 20_000)

  it("sorts by a header click, starting from the configured sort", async () => {
    const { user } = await renderTable(
      table({ sortBy: "cpu", sortDesc: true }),
      [hosts]
    )
    expect(column("host")).toEqual(["db-1", "web-1", "web-2"])
    await user.click(within(grid()).getByRole("button", { name: "cpu" }))
    expect(column("host")).toEqual(["web-1", "db-1", "web-2"])
    await user.click(within(grid()).getByRole("button", { name: "cpu" }))
    expect(column("host")).toEqual(["web-2", "web-1", "db-1"])
    await user.click(within(grid()).getByRole("button", { name: "mem" }))
    expect(column("host")).toEqual(["web-1", "db-1", "web-2"])
  }, 20_000)

  it("filters a column by its values", async () => {
    const { user } = await renderTable(
      table(
        {},
        {
          overrides: [{ match: { field: "host" }, filterable: true }],
        }
      ),
      [hosts]
    )
    await user.click(
      within(grid()).getByRole("button", { name: "Filter host" })
    )
    const values = await screen.findByRole("list", { name: "Values of host" })
    await user.click(within(values).getByRole("checkbox", { name: "web-2" }))
    await waitFor(() => expect(column("host")).toEqual(["web-2"]))
    expect(
      within(grid()).getByRole("button", { name: "Filter host (1 selected)" })
    ).toBeInTheDocument()
    await user.click(screen.getByRole("button", { name: "Clear filter" }))
    await waitFor(() => expect(column("host")).toHaveLength(3))
  }, 20_000)

  it("opens a cell's full value", async () => {
    const { user } = await renderTable(
      table(
        {},
        {
          overrides: [{ match: { field: "meta" }, inspect: true }],
        }
      ),
      [hosts]
    )
    await user.click(
      within(grid()).getAllByRole("button", {
        name: "Inspect value of meta",
      })[0] as HTMLElement
    )
    expect(
      await screen.findByRole("dialog", { name: "meta" })
    ).toHaveTextContent('"zone": "a"')
  }, 20_000)

  it("adds footer rows with reducers and a row count", async () => {
    await renderTable(
      table({
        footer: ["sum", "max"],
        footerFields: ["cpu"],
        footerCountRows: true,
      }),
      [hosts]
    )
    const footers = [...grid().querySelectorAll("[data-footer-label]")].map(
      (cell) => cell.closest('[role="row"]')?.textContent
    )
    expect(footers).toEqual(["Total140", "Max91", "Rows3"])
  }, 20_000)

  it("pages rows to fit the panel", async () => {
    const many = frame([
      num(
        "n",
        Array.from({ length: 40 }, (_, i) => i)
      ),
    ])
    const { user } = await renderTable(
      table({ pagination: true, cellHeight: "lg" }),
      [many],
      { height: 200 }
    )
    const status = screen.getByRole("status")
    expect(status).toHaveTextContent(/^Page 1 of \d+$/)
    expect(screen.getByRole("button", { name: "Previous page" })).toBeDisabled()
    await user.click(screen.getByRole("button", { name: "Next page" }))
    expect(screen.getByRole("button", { name: "Previous page" })).toBeEnabled()
  }, 20_000)

  it("puts one row per series with its labels and last value", async () => {
    await renderTable(table({ typeIcons: true, frozenColumns: 1 }, {}), [
      series({ job: "api" }, [1, 2]),
      series({ job: "web", zone: "b" }, [3, null]),
    ])
    expect(
      within(grid())
        .getAllByRole("gridcell")
        .filter((cell) => cell.getAttribute("col-id") === "label:job")
        .map((cell) => cell.textContent)
    ).toEqual(["api", "web"])
    expect(column("Value")).toEqual(["2", "3"])
    expect(
      within(grid()).getByRole("button", { name: /^job\W+text$/ })
    ).toBeInTheDocument()
  }, 20_000)

  it("shows one frame or a query column for several", async () => {
    const a = frame([num("x", [1])], { ref: "A" })
    const b = frame([num("x", [2])], { ref: "B" })
    await renderTable(table(), [a, b])
    expect(
      within(grid())
        .getAllByRole("gridcell")
        .filter((cell) => cell.getAttribute("col-id") === "query:ref")
        .map((cell) => cell.textContent)
    ).toEqual(["A", "B"])
  }, 20_000)

  it("expands a grouped row into its nested table", async () => {
    const panel = table(
      {},
      {
        transform: [
          {
            type: "groupToNestedTable",
            by: ["host"],
            aggregate: [{ field: "cpu", reducers: ["max"] }],
          },
        ],
      }
    )
    const { user } = await renderTable(panel, [
      frame([str("host", ["a", "a", "b"]), num("cpu", [1, 2, 3])]),
    ])
    await user.click(within(grid()).getByRole("button", { name: "Expand a" }))
    expect(
      within(grid()).getByRole("button", { name: "Collapse a" })
    ).toHaveAttribute("aria-expanded", "true")
  }, 20_000)

  it("links a cell and runs a cell action", async () => {
    const wrap = (ui: ReactNode) => (
      <ActionProvider
        value={{ dashboardId: "d", version: 1, latestVersion: 1, canRun: true }}
      >
        {ui}
      </ActionProvider>
    )
    const { user } = await renderTable(
      table(
        {},
        {
          overrides: [
            {
              match: { field: "host" },
              links: [
                {
                  title: "Open ${__value.raw}",
                  url: "https://x.io/${__value.raw}",
                },
              ],
            },
            {
              match: { field: "cpu" },
              cell: { type: "actions" },
              actions: [
                {
                  title: "Bump",
                  url: "https://hooks.io/${__value.raw}",
                  method: "POST",
                },
              ],
            },
          ],
        }
      ),
      [hosts],
      { wrap }
    )
    expect(within(grid()).getAllByRole("link")[0]).toHaveAttribute(
      "href",
      "https://x.io/web-1"
    )
    await user.click(
      within(grid()).getAllByRole("button", { name: "Bump" })[0] as HTMLElement
    )
    expect(await screen.findByRole("alertdialog")).toHaveTextContent(
      "POST to hooks.io"
    )
  }, 20_000)

  it("anchors a cell by its row and column", async () => {
    const { store } = await renderTable(table(), [hosts])
    const hit = await hitAt("table", store, { x: 5, y: 40 })
    expect(hit).toEqual(expect.objectContaining({ kind: "column" }))
    const anchors = await anchorsOf("table")
    expect(
      anchors.locate(store.current()?.layout, must(hit ?? undefined))
    ).not.toBeNull()
  }, 20_000)
})

describe("table model", () => {
  const panel = table({ footer: ["mean", "count"] })
  const prepared = prepareFrames(panel, [hosts])
  const fields = createFieldResolver(panel)

  it("reduces footers over number columns", () => {
    const model = tableModel(prepared, fields, "UTC")
    expect(
      footerRows(model.columns, model.rows, {
        footer: ["mean", "count"],
        footerCountRows: true,
      }).map((row) => [row.label, row.cells.filter((cell) => cell !== null)])
    ).toEqual([
      ["Mean", ["47", "0.7"]],
      ["Count", ["3", "2"]],
      ["Rows", ["3"]],
    ])
  })

  it("filters rows by kept values", () => {
    const model = tableModel(prepared, fields, "UTC")
    const textOf = (row: (typeof model.rows)[number]) =>
      String(row.values["field:host"])
    expect(distinctValues(model.rows, textOf)).toEqual({
      values: ["db-1", "web-1", "web-2"],
      total: 3,
    })
    const filters = toggleValue(new Map(), "field:host", "db-1")
    expect(
      filterRows(model.rows, filters, (_key, row) => textOf(row)).map(textOf)
    ).toEqual(["db-1"])
    expect(toggleValue(filters, "field:host", "db-1").size).toBe(0)
    expect(clearFilter(filters, "field:host").size).toBe(0)
  })

  it("reads pills, json and fill text", () => {
    expect(pillLabels("a, b, a, ")).toEqual(["a", "b"])
    expect(pillLabels(null)).toEqual([])
    expect(pillHue("a")).toBeGreaterThanOrEqual(1)
    expect(jsonView("[1]")).toEqual({ summary: "[1]", pretty: "[\n  1\n]" })
    expect(jsonView("{bad")).toBeNull()
    expect(jsonView({ long: "x".repeat(100) })?.summary).toHaveLength(80)
    expect(fillTextColor(null, () => null)).toBeUndefined()
    expect(fillTextColor("#000", () => [0, 0, 0])).toBe("#ffffff")
  })

  it.each([
    ["line", "linear"],
    ["line", "smooth"],
    ["line", "stepBefore"],
    ["line", "stepAfter"],
    ["bars", "linear"],
    ["points", "linear"],
  ] as const)(
    "shapes a %s sparkline with %s interpolation",
    (style, interpolation) => {
      const shape = sparkShape([1, null, 3, 2], {
        style,
        interpolation,
        lineWidth: 1,
        fill: 20,
        points: "always",
        pointSize: 4,
        spanNulls: false,
      })
      expect(
        shape.paths.length + shape.bars.length + shape.dots.length
      ).toBeGreaterThan(0)
    }
  )

  it("ranges a sparkline by its values and limits", () => {
    expect(sparkRange([1, 3], {})).toEqual({ low: 1, high: 3 })
    expect(sparkRange([1, 3], { softMin: 0, softMax: 10 })).toEqual({
      low: 0,
      high: 10,
    })
    expect(sparkRange([2, 2], { min: 5, max: 1 }).low).toBeLessThanOrEqual(5)
  })
})
