import { createRef } from "react"
import { act, screen, within } from "@testing-library/react"
import { toast } from "sonner"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import type { PreparedFrame } from "@/panels/transforms/names"
import type { DataPanel, Variable } from "@/spec"
import { fixture } from "@/test/api-fixtures"
import { renderWithProviders } from "@/test/render"

import {
  InspectPane,
  wantsWideInspect,
  type InspectTarget,
} from "./inspect-pane"

const toBlob = vi.fn<() => Promise<Blob | null>>()
vi.mock("html-to-image", () => ({ toBlob: () => toBlob() }))

const t0 = Date.UTC(2026, 11, 1, 10, 0, 0)

const panel: DataPanel = {
  id: "p1",
  type: "timeseries",
  title: "Requests",
  datasource: "prom",
  gridPos: { x: 0, y: 0, w: 12, h: 8 },
  queries: [
    { ref: "A", query: 'rate(http_requests_total{job="$job"}[5m])' },
    { ref: "B", query: "up", hide: true, datasource: "${ds}" },
    { ref: "C", expression: { type: "math", math: "$A * 2" } },
    { ref: "D", source: { panel: "p0" } },
    {
      ref: "E",
      expression: { type: "reduce", expression: "A", reducer: "mean" },
    },
  ],
} as DataPanel

const frames = [
  {
    ref: "A",
    fields: [
      { name: "time", type: "time", values: [t0, t0 + 60_000] },
      { name: "value", type: "number", values: [0.25, null] },
    ],
  },
] as PreparedFrame[]

const data = fixture(componentSchemas.PanelData, {
  frames: [],
  meta: {
    kind: "range",
    from: "2026-12-01T09:00:00Z",
    to: "2026-12-01T10:00:00Z",
    step_ms: 15_000,
    cached: true,
    executed_at: "2026-12-01T10:00:05Z",
    source_panel: "p0",
    queries: [
      {
        ref: "A",
        kind: "range",
        step_ms: 15_000,
        executed: 'rate(http_requests_total{job="api"}[5m])',
      },
      { ref: "C", kind: "range", step_ms: 1500 },
    ],
  },
})

const variables = [{ name: "job" }, { name: "ds" }] as Variable[]

function target(patch: Partial<InspectTarget> = {}): InspectTarget {
  const body = createRef<HTMLElement>()
  ;(body as { current: HTMLElement | null }).current =
    document.createElement("div")
  return {
    panel,
    title: "Requests",
    data,
    frames,
    queryKey: ["inspect-test"],
    selections: { job: ["api"], ds: ["prom-eu"] },
    body,
    refetch: vi.fn(),
    ...patch,
  }
}

function mount(
  tab: "data" | "query" | "stats",
  value: InspectTarget | null = target()
) {
  const onTabChange = vi.fn()
  const onClose = vi.fn()
  const view = renderWithProviders(
    <InspectPane
      title="Requests"
      tab={tab}
      target={value}
      variables={variables}
      zone="UTC"
      onClose={onClose}
      onTabChange={onTabChange}
    />
  )
  return { ...view, onTabChange, onClose }
}

beforeEach(() => {
  vi.stubGlobal(
    "URL",
    Object.assign(URL, {
      createObjectURL: vi.fn(() => "blob:x"),
      revokeObjectURL: vi.fn(),
    })
  )
})

afterEach(() => {
  vi.unstubAllGlobals()
  vi.restoreAllMocks()
})

describe("InspectPane", () => {
  it("waits for data on every tab while the panel has none", () => {
    for (const tab of ["data", "query", "stats"] as const) {
      const { unmount } = mount(tab, null)
      expect(
        screen.getByText(/Waiting for the panel's data/)
      ).toBeInTheDocument()
      unmount()
    }
  })

  it("shows the panel's rows formatted, and raw on request", async () => {
    const { user } = mount("data")
    expect(
      screen.getByText("2 rows, after the panel's transforms.")
    ).toBeInTheDocument()
    const grid = await screen.findByRole("grid", { name: "Requests data" })
    expect(within(grid).getByText("2026-12-01 10:00:00")).toBeInTheDocument()
    await user.click(screen.getByRole("checkbox", { name: "Formatted data" }))
    expect(
      within(grid).getByText("2026-12-01T10:00:00.000Z")
    ).toBeInTheDocument()
    expect(within(grid).getByText("0.25")).toBeInTheDocument()
  })

  it("downloads every row as CSV named after the panel", async () => {
    const click = vi
      .spyOn(HTMLAnchorElement.prototype, "click")
      .mockImplementation(() => {})
    const { user } = mount("data")
    await user.click(screen.getByRole("button", { name: "Download CSV" }))
    expect(click).toHaveBeenCalledOnce()
    expect(click.mock.contexts[0]).toHaveProperty("download", "requests.csv")
  })

  it("saves the panel as a PNG and reports a drawing failure", async () => {
    const click = vi
      .spyOn(HTMLAnchorElement.prototype, "click")
      .mockImplementation(() => {})
    const failed = vi.spyOn(toast, "error")
    toBlob.mockResolvedValueOnce(new Blob(["png"])).mockResolvedValueOnce(null)
    const { user } = mount("data")
    await user.click(screen.getByRole("button", { name: "Save as PNG" }))
    await vi.waitFor(() => expect(click).toHaveBeenCalledOnce())
    expect(click.mock.contexts[0]).toHaveProperty("download", "requests.png")
    await user.click(await screen.findByRole("button", { name: "Save as PNG" }))
    await vi.waitFor(() =>
      expect(failed).toHaveBeenCalledWith("Could not save the panel as PNG")
    )
  })

  it("pages many rows instead of cutting them", async () => {
    const many = [
      {
        ref: "A",
        fields: [
          {
            name: "n",
            type: "number",
            values: Array.from({ length: 501 }, (_, i) => i),
          },
        ],
      },
    ] as PreparedFrame[]
    const { user } = mount("data", target({ frames: many }))
    expect(
      screen.getByText("501 rows, after the panel's transforms.")
    ).toBeInTheDocument()
    expect(screen.getByText("1-50 of 501 rows")).toBeInTheDocument()
    await user.click(screen.getByRole("button", { name: "Next page" }))
    expect(screen.getByText("51-100 of 501 rows")).toBeInTheDocument()
    await user.click(screen.getByRole("button", { name: "Page 11" }))
    expect(screen.getByText("501 of 501 rows")).toBeInTheDocument()
  })

  it("lists each query with its datasource, step, as-run text and variables", () => {
    mount("query")
    const a = screen.getByRole("region", { name: "Query A" })
    expect(within(a).getByText("prom")).toBeInTheDocument()
    expect(within(a).getByText("15s")).toBeInTheDocument()
    expect(within(a).getByLabelText("Query A as run")).toHaveTextContent(
      'job="api"'
    )
    expect(within(a).getByText("$job").nextSibling).toHaveTextContent("api")

    const b = screen.getByRole("region", { name: "Query B" })
    expect(within(b).getByText("prom-eu")).toBeInTheDocument()
    expect(
      within(b).getByText("Hidden, so it does not run")
    ).toBeInTheDocument()

    const c = screen.getByRole("region", { name: "Query C" })
    expect(within(c).getByText("Server-side expression")).toBeInTheDocument()
    expect(within(c).getByText("1500ms")).toBeInTheDocument()

    const d = screen.getByRole("region", { name: "Query D" })
    expect(within(d).getByText("Another panel's results")).toBeInTheDocument()
    expect(within(d).getByText("Reuses panel p0")).toBeInTheDocument()
    expect(within(d).getByText("Not run yet")).toBeInTheDocument()

    const e = screen.getByRole("region", { name: "Query E" })
    expect(within(e).getByText(/"reducer":"mean"/)).toBeInTheDocument()
  })

  it("shows only the step each query ran with, not the panel's requested one", () => {
    mount(
      "query",
      target({ data: { ...data, meta: { ...data.meta, step_ms: 8000 } } })
    )
    expect(screen.queryByText("8s")).toBeNull()
    const a = screen.getByRole("region", { name: "Query A" })
    expect(within(a).getByText("Step").nextSibling).toHaveTextContent("15s")
  })

  it("describes a query with no datasource and an instant response", () => {
    const instant = {
      ...data,
      meta: {
        ...data.meta,
        step_ms: 0,
        queries: [{ ref: "A", kind: "instant" as const, step_ms: 0 }],
      },
    }
    const unsourced: DataPanel = {
      ...panel,
      queries: [{ ref: "A", query: "up" }],
    }
    delete unsourced.datasource
    mount(
      "query",
      target({
        panel: unsourced,
        data: instant,
      })
    )
    expect(screen.getByText("Default")).toBeInTheDocument()
    expect(screen.getByText("Instant")).toBeInTheDocument()
  })

  it("sums up the response and runs it again", async () => {
    const value = target()
    const { user } = mount("stats", value)
    const facts = Object.fromEntries(
      [...document.querySelectorAll("dt")].map((term) => [
        term.textContent,
        term.nextElementSibling?.textContent,
      ])
    )
    expect(facts).toMatchObject({
      "Request time": "Measured on the next request",
      "From the cache": "Yes",
      "Results of": "p0",
      Frames: "1",
      Series: "1",
      Points: "1",
      Rows: "2",
      "First time": "2026-12-01 10:00:00",
      "Last time": "2026-12-01 10:01:00",
    })
    await user.click(screen.getByRole("button", { name: "Run again" }))
    expect(value.refetch).toHaveBeenCalledOnce()
  })

  it("times the panel's request through the query cache", async () => {
    const { queryClient } = mount("stats")
    let finish: (value: string) => void = () => {}
    const pending = queryClient.query({
      queryKey: ["inspect-test"],
      queryFn: () => new Promise<string>((resolve) => (finish = resolve)),
    })
    expect(await screen.findByText("Running")).toBeInTheDocument()
    expect(screen.getByRole("button", { name: "Run again" })).toBeDisabled()
    await act(async () => {
      finish("done")
      await pending
    })
    expect(screen.getByText(/^\d+ ms$/)).toBeInTheDocument()

    const failing = queryClient.query({
      queryKey: ["inspect-test"],
      queryFn: () => Promise.reject(new Error("down")),
      staleTime: 0,
    })
    await act(async () => {
      await failing.catch(() => {})
    })
    expect(screen.getByText(/^\d+ ms, failed$/)).toBeInTheDocument()
  })

  it("shows no times for frames without any", () => {
    mount("stats", target({ frames: [{ ref: "A", fields: [] }] }))
    expect(screen.getAllByText("None")).toHaveLength(2)
  })

  it("changes tab and closes through its callbacks", async () => {
    const { user, onTabChange, onClose } = mount("data")
    await user.click(screen.getByRole("tab", { name: "Stats" }))
    expect(onTabChange).toHaveBeenCalledWith("stats", expect.anything())
    await user.click(screen.getByRole("button", { name: "Close panel" }))
    expect(onClose).toHaveBeenCalledOnce()
  })

  it("opens wider for the panels whose data is wide", () => {
    expect(wantsWideInspect({ type: "table" })).toBe(true)
    expect(wantsWideInspect({ type: "logs" })).toBe(true)
    expect(wantsWideInspect({ type: "timeseries" })).toBe(false)
    const dockWidth = () =>
      screen.getByRole("complementary").style.getPropertyValue("--dock-w")
    const view = mount("data")
    const narrow = dockWidth()
    view.unmount()
    renderWithProviders(
      <InspectPane
        title="Requests"
        tab="data"
        target={target()}
        variables={variables}
        zone="UTC"
        onClose={vi.fn()}
        wide
      />
    )
    expect(parseInt(dockWidth(), 10)).toBeGreaterThan(parseInt(narrow, 10))
  })
})
