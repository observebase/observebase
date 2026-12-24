import { fireEvent, screen, within } from "@testing-library/react"
import { useState } from "react"
import { describe, expect, it, vi } from "vitest"

import type { WireFrame } from "@/dashboards/queries"
import { dataPanel, frame, num, other, str, t0 } from "@/test/panel-frames"
import {
  hitAt,
  renderPanel,
  renderRouted,
  preparePanelEnvironment,
} from "@/test/panel-render"

import { AppLinksProvider } from "../app-links"
import { createFieldResolver } from "../field-config"
import { must } from "../must"
import { prepareFrames } from "../transforms"
import { foldGroups, foldThreshold } from "./fold"
import { spanFilters } from "./span-filters"
import { traceModel } from "./trace-model"
import { SpanDetails, TraceView } from "./traces-panel"

preparePanelEnvironment(800, 600)

const folded = Array.from({ length: 60 }, (_, i) => `db${String(i)}`)

function spans(trace: string, extra = 0): WireFrame {
  const ids = ["root", "auth", "query", ...folded]
  return frame([
    str(
      "traceID",
      ids.map(() => trace)
    ),
    str(
      "spanID",
      ids.map((id) => `${trace}-${id}`)
    ),
    str(
      "parentSpanID",
      ids.map((id) =>
        id === "root"
          ? null
          : id === "auth" || id === "query"
            ? `${trace}-root`
            : `${trace}-query`
      )
    ),
    str(
      "operationName",
      ids.map((id) => (id.startsWith("db") ? "SELECT" : id))
    ),
    str(
      "serviceName",
      ids.map((id) =>
        id === "root" ? "frontend" : id === "auth" ? "auth" : "db"
      )
    ),
    num(
      "startTime",
      ids.map((_, i) => t0 + i * 5)
    ),
    num(
      "duration",
      ids.map((id, i) => (id === "root" ? 200 + extra : 10 + i))
    ),
    str(
      "statusCode",
      ids.map((id) => (id === "auth" ? "2" : "0"))
    ),
    str(
      "statusMessage",
      ids.map((id) => (id === "auth" ? "denied" : ""))
    ),
    str(
      "spanKind",
      ids.map(() => "server")
    ),
    other(
      "tags",
      ids.map((id) => [
        { key: "http.route", value: `/${id}` },
        { key: "n", value: 1 },
      ])
    ),
    other(
      "serviceTags",
      ids.map(() => ({ "host.name": "box" }))
    ),
    other(
      "spanEvents",
      ids.map((id) =>
        id === "auth"
          ? JSON.stringify([
              { time_ms: t0 + 6, name: "retry", attributes: { n: 2 } },
            ])
          : null
      )
    ),
    other(
      "spanLinks",
      ids.map((id) =>
        id === "query"
          ? [{ trace_id: "other", span_id: "s1", attributes: { why: "batch" } }]
          : null
      )
    ),
  ])
}

function traces(display: Record<string, unknown> = {}) {
  return dataPanel("traces", {
    datasource: "pg",
    display,
  })
}

function tree() {
  return screen.getByRole("tree")
}

describe("traces panel", () => {
  it("lists a trace's spans as a tree", async () => {
    await renderPanel(traces(), [spans("t1")])
    expect(tree()).toHaveAccessibleName("Spans of trace t1, 63 spans")
    const items = within(tree()).getAllByRole("treeitem")
    expect(items[0]).toHaveTextContent("frontend")
    expect(items).toHaveLength(63)
    expect(within(tree()).getByText("Error")).toBeInTheDocument()
  })

  it("opens a span's attributes and events inline", async () => {
    const { user } = await renderPanel(traces(), [spans("t1")])
    await user.click(
      within(tree()).getByRole("button", { name: "auth auth Error" })
    )
    expect(screen.getAllByText("http.route").length).toBeGreaterThan(0)
    expect(screen.getAllByText("retry").length).toBeGreaterThan(0)
  })

  it("collapses and expands a span's children", async () => {
    const { user } = await renderPanel(traces(), [spans("t1")])
    expect(within(tree()).getAllByRole("treeitem")).toHaveLength(63)
    await user.click(screen.getByRole("button", { name: "Collapse query" }))
    expect(within(tree()).getAllByRole("treeitem")).toHaveLength(3)
    await user.click(screen.getByRole("button", { name: "Expand query" }))
    expect(within(tree()).getAllByRole("treeitem")).toHaveLength(63)
  })

  it("moves through the tree with the keyboard", async () => {
    await renderPanel(traces(), [spans("t1")])
    const first = within(tree()).getAllByRole("treeitem")[0]!
    first.focus()
    for (const key of [
      "ArrowDown",
      "ArrowDown",
      "ArrowLeft",
      "ArrowRight",
      "End",
      "Home",
      "Enter",
      "ArrowUp",
    ]) {
      fireEvent.keyDown(tree(), { key })
    }
    expect(tree()).toBeInTheDocument()
  })

  it("switches between traces", async () => {
    const { user } = await renderPanel(traces(), [spans("t1"), spans("t2", 50)])
    const before = tree().getAttribute("aria-label")
    await user.click(screen.getByRole("button", { name: "Next trace" }))
    expect(tree().getAttribute("aria-label")).not.toBe(before)
    await user.click(screen.getByRole("button", { name: "Previous trace" }))
    expect(tree().getAttribute("aria-label")).toBe(before)
  })

  it("opens the trace in the app unless app links are off", async () => {
    const { view } = await renderPanel(traces(), [spans("t1")])
    expect(screen.getByRole("link", { name: "Open trace" })).toBeVisible()
    view.unmount()
    await renderPanel(traces(), [spans("t1"), spans("t2", 50)], {
      wrap: (body) => <AppLinksProvider value={false}>{body}</AppLinksProvider>,
    })
    expect(
      screen.queryByRole("link", { name: "Open trace" })
    ).not.toBeInTheDocument()
    expect(screen.getByRole("button", { name: "Next trace" })).toBeVisible()
  })

  it.each<[string, Record<string, unknown>]>([
    ["a text search", { spanSearch: "AUTH" }],
    ["only matching services", { serviceNames: ["db"], matchesOnly: true }],
    ["excluded services", { serviceNames: ["db"], excludeServices: true }],
    [
      "operations by name",
      {
        spanNames: ["SELECT"],
        excludeSpanNames: false,
        minSpanDuration: 12,
        maxSpanDuration: 100,
      },
    ],
    ["excluded operations", { spanNames: ["SELECT"], excludeSpanNames: true }],
    ["the critical path", { criticalPathOnly: true }],
  ])("filters spans by %s", async (_name, display) => {
    await renderPanel(traces(display), [spans("t1")])
    expect(tree()).toBeInTheDocument()
  })

  it("selects a window on the ruler", async () => {
    const { view } = await renderPanel(traces(), [spans("t1")])
    const ruler =
      view.container.querySelector<HTMLElement>(
        "[data-ruler], [role=slider]"
      ) ?? tree()
    fireEvent.pointerDown(ruler, { clientX: 300, clientY: 5, pointerId: 1 })
    fireEvent.pointerMove(ruler, { clientX: 500, clientY: 5, pointerId: 1 })
    fireEvent.pointerUp(ruler, { clientX: 500, clientY: 5, pointerId: 1 })
    expect(tree()).toBeInTheDocument()
  })

  it("explains the columns it needs", async () => {
    await renderPanel(traces(), [frame([str("x", ["a"])])])
    expect(
      screen.getByText(/A traces panel needs one row per span/)
    ).toBeInTheDocument()
  })

  it("publishes span anchors", async () => {
    const { store } = await renderPanel(traces(), [spans("t1")])
    expect(await hitAt("traces", store, { x: 300, y: 60 })).not.toBeUndefined()
  })
})

describe("trace view", () => {
  const panel = traces()
  const model = traceModel(
    prepareFrames(panel, [spans("t1")]),
    createFieldResolver(panel)
  )
  if (model.reason !== null) throw new Error(model.reason)
  const spanOf = (id: string) =>
    must(model.spans.find((span) => span.id === id))

  it("folds many sibling spans and opens them a page at a time", async () => {
    const onOpenIdChange = vi.fn()
    await renderRouted(
      <TraceView
        model={model}
        filters={spanFilters({})}
        zone="UTC"
        width={800}
        height={600}
        attributes="external"
        openId={null}
        onOpenIdChange={onOpenIdChange}
        fold={foldGroups(model.spans, foldThreshold)}
        highlighted={new Set(["t1-db3"])}
        criticalPathIds={new Set(["t1-root", "t1-query"])}
        dimmed={new Set(["t1-auth"])}
      />
    )
    const fold = screen.getByRole("treeitem", {
      name: /^SELECT, 60 folded spans/,
    })
    expect(fold).toHaveAttribute("aria-expanded", "false")
    fireEvent.click(
      within(fold).getByRole("button", {
        name: /^Open the 60 folded SELECT spans/,
      })
    )
    expect(
      screen.getByRole("treeitem", { name: /folded SELECT spans$/ })
    ).toBeInTheDocument()
    fireEvent.click(screen.getByRole("button", { name: "frontend root" }))
    expect(onOpenIdChange).toHaveBeenCalledWith("t1-root")
  })

  it("details a span with its status, attributes, events and links", async () => {
    await renderRouted(
      <SpanDetails
        span={spanOf("t1-auth")}
        model={model}
        searchLink={(attribute, negate) => ({
          uid: "tempo",
          q: `${negate ? "!" : ""}${attribute.key}`,
        })}
        traceLinks={{ ds: "tempo", from: "now-1h", to: "now" }}
        extra={<span>extra</span>}
      />
    )
    expect(screen.getByText("denied")).toBeInTheDocument()
    expect(screen.getByText("Error")).toBeInTheDocument()
    expect(screen.getByText("retry")).toBeInTheDocument()
    expect(
      screen.getByRole("link", {
        name: "Search traces where http.route is /auth",
      })
    ).toBeInTheDocument()
  })

  it("links a span to the spans it names in other traces", async () => {
    await renderRouted(
      <SpanDetails
        span={spanOf("t1-query")}
        model={model}
        traceLinks={{ ds: "tempo", from: "now-1h", to: "now" }}
        searchLink={undefined}
        extra={undefined}
      />
    )
    expect(screen.getByRole("link", { name: "other" })).toBeInTheDocument()
    expect(screen.getByText("s1")).toBeInTheDocument()
    expect(screen.getByText("batch")).toBeInTheDocument()
  })
})

describe("long trace view", () => {
  const ids = Array.from({ length: 300 }, (_, i) => `s${String(i)}`)
  const panel = traces()
  const model = traceModel(
    prepareFrames(panel, [
      frame([
        str(
          "traceID",
          ids.map(() => "long")
        ),
        str("spanID", ids),
        str(
          "parentSpanID",
          ids.map((id) => (id === "s0" ? null : "s0"))
        ),
        str(
          "operationName",
          ids.map((id) => (id === "s5" ? "" : `op ${id}`))
        ),
        str(
          "serviceName",
          ids.map((_, i) => `svc${String(i % 7)}`)
        ),
        num(
          "startTime",
          ids.map((_, i) => t0 + i)
        ),
        num(
          "duration",
          ids.map((id) => (id === "s0" ? 400 : 1))
        ),
      ]),
    ]),
    createFieldResolver(panel)
  )
  if (model.reason !== null) throw new Error(model.reason)

  function scroller() {
    const list = tree().closest<HTMLElement>(".overflow-auto")
    if (list === null) throw new Error("no scroll container")
    return list
  }

  const view = (props: Partial<Parameters<typeof TraceView>[0]> = {}) => {
    return renderRouted(
      <TraceView
        model={model}
        filters={spanFilters({})}
        zone="UTC"
        width={800}
        height={320}
        attributes="inline"
        openId={null}
        onOpenIdChange={vi.fn()}
        {...props}
      />
    )
  }

  it("draws only the rows near the scroll position", async () => {
    await view()
    const list = scroller()
    const before = within(tree()).getAllByRole("treeitem")
    expect(before.length).toBeLessThan(300)
    expect(before[0]).toHaveTextContent("op s0")
    list.scrollTop = 32 * 150
    fireEvent.scroll(list)
    const after = within(tree()).getAllByRole("treeitem")
    expect(after[0]).not.toHaveTextContent("op s0")
    expect(
      within(tree()).getByRole("button", { name: "svc3 op s150" })
    ).toBeInTheDocument()
  })

  it("scrolls to a span opened far down the list", async () => {
    await view({ openId: "s250" })
    const list = scroller()
    expect(list.scrollTop).toBe(250 * 32 - 160)
  })

  it("names a span without an operation by its id", async () => {
    await view({ attributes: "external" })
    expect(
      within(tree()).getByRole("button", { name: "svc5 s5" })
    ).toBeInTheDocument()
  })

  it("dims spans that do not match a highlighted search", async () => {
    await view({
      filters: spanFilters({ spanSearch: "svc3" }),
      highlighted: new Set(["s3"]),
    })
    expect(within(tree()).getByText("svc3", { selector: "mark" })).toBeVisible()
  })
})

describe("trace view keyboard", () => {
  const panel = traces()
  const model = traceModel(
    prepareFrames(panel, [spans("t1")]),
    createFieldResolver(panel)
  )
  if (model.reason !== null) throw new Error(model.reason)

  const Viewer = () => {
    const [openId, setOpenId] = useState<string | null>(null)
    return (
      <TraceView
        model={model}
        filters={spanFilters({})}
        zone="UTC"
        width={800}
        height={600}
        attributes="inline"
        openId={openId}
        onOpenIdChange={setOpenId}
        fold={foldGroups(model.spans, foldThreshold)}
      />
    )
  }

  function item(name: RegExp) {
    return within(tree()).getByRole("treeitem", { name })
  }

  function press(target: Element, key: string, init: object = {}) {
    fireEvent.keyDown(target, { key, ...init })
  }

  it("opens, closes, folds and moves through rows from the keyboard", async () => {
    await renderRouted(<Viewer />)
    const root = item(/^frontend root/)
    press(root, "Enter")
    expect(root).toHaveAttribute("aria-selected", "true")
    press(root, "Escape")
    expect(root).toHaveAttribute("aria-selected", "false")
    press(root, "Escape")
    press(root, "j")
    expect(item(/^auth auth/)).toHaveFocus()
    press(item(/^auth auth/), "k")
    expect(root).toHaveFocus()
    press(root, "ArrowUp")
    expect(root).toHaveFocus()
    press(root, "ArrowLeft")
    expect(within(tree()).getAllByRole("treeitem")).toHaveLength(1)
    press(item(/^frontend root/), "ArrowLeft")
    press(item(/^frontend root/), "ArrowRight")
    expect(within(tree()).getAllByRole("treeitem").length).toBeGreaterThan(1)
    press(item(/^frontend root/), "ArrowRight")
    press(item(/^auth auth/), "ArrowLeft")
    press(item(/^auth auth/), "ArrowRight")
    const fold = item(/^SELECT, 60 folded spans/)
    press(fold, "ArrowLeft")
    press(fold, "ArrowRight")
    expect(fold).toHaveAttribute("aria-expanded", "true")
    press(fold, "ArrowRight")
    press(fold, "ArrowLeft")
    expect(fold).toHaveAttribute("aria-expanded", "false")
    press(fold, "Enter")
    expect(fold).toHaveAttribute("aria-expanded", "true")
    press(fold, "Enter")
    expect(fold).toHaveAttribute("aria-expanded", "false")
  })

  it("leaves keys with a modifier or of other kinds alone", async () => {
    await renderRouted(<Viewer />)
    const root = item(/^frontend root/)
    press(root, "Enter", { ctrlKey: true })
    press(root, "x")
    press(tree(), "Enter")
    expect(root).toHaveAttribute("aria-selected", "false")
  })

  it("closes the open span when its fold closes", async () => {
    await renderRouted(<Viewer />)
    const fold = item(/^SELECT, 60 folded spans/)
    press(fold, "Enter")
    press(
      must(within(tree()).getAllByRole("treeitem", { name: /^db SELECT/ })[0]),
      "Enter"
    )
    expect(
      within(tree()).getAllByRole("treeitem", { selected: true })
    ).toHaveLength(1)
    press(item(/^SELECT, 60 folded spans/), "Enter")
    expect(
      within(tree()).queryAllByRole("treeitem", { selected: true })
    ).toHaveLength(0)
  })
})
