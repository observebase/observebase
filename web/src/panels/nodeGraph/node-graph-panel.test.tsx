import { fireEvent, screen, within } from "@testing-library/react"
import { describe, expect, it } from "vitest"

import type { WireFrame } from "@/dashboards/queries"
import { bool, dataPanel, frame, num, str } from "@/test/panel-frames"
import { renderPanel, preparePanelEnvironment } from "@/test/panel-render"

import { createFieldResolver } from "../field-config"
import { must } from "../must"
import { prepareFrames } from "../transforms"
import { forceLayout } from "./force-layout"
import { graphModel, maxNodes, missingFramesReason } from "./graph-model"
import { gridLayout, layeredLayout } from "./layout"
import { initialView, maxZoom, minZoom, wheelFactor, zoomView } from "./zoom"

preparePanelEnvironment(800, 500)

const nodes = frame(
  [
    str("id", ["web", "api", "db", ""]),
    str("title", ["Web", "API", "", "x"]),
    str("subtitle", ["frontend", "", "", ""]),
    num("mainStat", [12, 30, null, 0]),
    num("secondaryStat", [0.5, null, null, 0]),
    num("arc__ok", [3, 1, 0, 0]),
    num("arc__errors", [1, 0, 0, 0]),
    str("detail__owner", ["team-a", "", null, ""]),
    str("color", ["", "info", "not a color!", ""]),
  ],
  { name: "nodes" }
)

const edges = frame([
  str("id", ["e1", "e1", "", ""]),
  str("source", ["web", "api", "api", "db"]),
  str("target", ["api", "db", "web", "db"]),
  num("mainStat", [5, 7, null, null]),
  num("thickness", [20, 0, Number.NaN, 2]),
  bool("highlighted", [false, true, false, false]),
  str("detail__protocol", ["http", "sql", "", ""]),
])

function graph(display: Record<string, unknown> = {}) {
  return dataPanel("nodeGraph", {
    datasource: "pg",
    display,
  })
}

function svg() {
  return screen.getByRole("group", { name: /^Node graph/ })
}

function transform() {
  return (
    must(svg().querySelector("g") ?? undefined).getAttribute("transform") ?? ""
  )
}

function modelOf(frames: WireFrame[]) {
  const panel = graph()
  return graphModel(prepareFrames(panel, frames), createFieldResolver(panel))
}

describe("node graph panel", () => {
  it.each(["layered", "grid", "force"])(
    "draws services and connections in a %s layout",
    async (layout) => {
      await renderPanel(graph({ layout }), [nodes, edges])
      expect(svg()).toHaveAccessibleName(
        "Node graph, 3 services, 3 connections"
      )
      expect(
        screen.getByRole("button", { name: "Service Web" })
      ).toBeInTheDocument()
      expect(
        screen.getByRole("button", { name: "Connection web to api" })
      ).toBeInTheDocument()
    }
  )

  it("details a service with its stats, arcs, details and self calls", async () => {
    const { user } = await renderPanel(graph(), [nodes, edges])
    await user.click(screen.getByRole("button", { name: "Service Web" }))
    const details = screen.getByRole("region", { name: "Details" })
    expect(details).toHaveTextContent("Webfrontend")
    expect(details).toHaveTextContent("Main stat12")
    expect(details).toHaveTextContent("ok75.0%")
    expect(details).toHaveTextContent("errors25.0%")
    expect(details).toHaveTextContent("ownerteam-a")
    await user.keyboard("{Escape}")
    expect(screen.queryByRole("region", { name: "Details" })).toBeNull()
    await user.click(screen.getByRole("button", { name: "Service db" }))
    expect(screen.getByRole("region", { name: "Details" })).toHaveTextContent(
      "Self calls1"
    )
  })

  it("details a connection from the keyboard and closes on a click elsewhere", async () => {
    const { user } = await renderPanel(graph(), [nodes, edges])
    screen.getByRole("button", { name: "Connection api to db" }).focus()
    await user.keyboard("{Enter}")
    const details = screen.getByRole("region", { name: "Details" })
    expect(details).toHaveTextContent("API to db")
    expect(details).toHaveTextContent("protocolsql")
    fireEvent.pointerDown(document.body)
    expect(screen.queryByRole("region", { name: "Details" })).toBeNull()
  })

  it("zooms with the toolbar and the wheel and pans by dragging", async () => {
    const { user } = await renderPanel(graph({ wheelZoom: true }), [
      nodes,
      edges,
    ])
    const start = transform()
    const toolbar = screen.getByRole("toolbar", { name: "Zoom" })
    await user.click(within(toolbar).getByRole("button", { name: "Zoom in" }))
    const zoomed = transform()
    expect(zoomed).not.toBe(start)
    await user.click(within(toolbar).getByRole("button", { name: "Zoom out" }))
    fireEvent.wheel(svg(), { deltaY: -100, clientX: 400, clientY: 250 })
    expect(transform()).not.toBe(start)
    await user.click(
      within(toolbar).getByRole("button", { name: "Reset zoom" })
    )
    expect(transform()).toBe(start)
    svg().setPointerCapture = () => undefined
    fireEvent.pointerDown(svg(), { button: 0, clientX: 10, clientY: 10 })
    fireEvent.pointerMove(svg(), { clientX: 11, clientY: 10 })
    expect(transform()).toBe(start)
    fireEvent.pointerMove(svg(), { clientX: 60, clientY: 40 })
    fireEvent.pointerUp(svg())
    expect(transform()).toMatch(/^translate\(350 180\)/)
  })

  it("lights a service's connections on hover", async () => {
    await renderPanel(graph(), [nodes, edges])
    const service = screen.getByRole("button", { name: "Service Web" })
    fireEvent.pointerEnter(service)
    expect(
      svg().querySelectorAll('[style*="var(--foreground)"]').length
    ).toBeGreaterThan(0)
    fireEvent.pointerLeave(service)
  })

  it.each([
    ["no edges or nodes", [frame([str("name", ["x"])])], missingFramesReason],
    ["no services", [frame([str("id", [""])])], "No services to show."],
  ])("explains %s", async (_name, frames, text) => {
    await renderPanel(graph(), frames)
    expect(screen.getByText(text)).toBeInTheDocument()
  })
})

describe("graph model", () => {
  it("adds services only named by connections and keeps edge ids unique", () => {
    const model = modelOf([edges])
    if (model.reason !== null) throw new Error(model.reason)
    expect(model.nodes.map((node) => node.id)).toEqual(["web", "api", "db"])
    expect(
      model.edges.map((edge) => [edge.id, edge.thickness, edge.color])
    ).toEqual([
      ["e1", 8, null],
      ["e1#1", 1, "var(--threshold-critical)"],
      ["api->web", 1, null],
    ])
  })

  it("keeps the best connected services when there are too many", () => {
    const ids = Array.from({ length: maxNodes + 5 }, (_, i) => `n${String(i)}`)
    const model = modelOf([
      frame([str("id", ids)]),
      frame([str("source", ["n304"]), str("target", ["n0"])]),
    ])
    if (model.reason !== null) throw new Error(model.reason)
    expect(model.nodes).toHaveLength(maxNodes)
    expect(model.nodes.some((node) => node.id === "n304")).toBe(true)
    expect(model.note).toBe(
      `Showing ${String(maxNodes)} of ${String(maxNodes + 5)} services.`
    )
  })

  it("lays out services in layers, a grid or by force", () => {
    const services = ["a", "b", "c", "d"].map((id) => ({ id, title: id }))
    const links = [
      { source: "a", target: "b" },
      { source: "b", target: "c" },
      { source: "c", target: "a" },
    ]
    const layered = layeredLayout(services, links)
    expect(must(layered.get("b")).x).toBeGreaterThan(must(layered.get("a")).x)
    expect([...gridLayout(services).values()]).toEqual([
      { x: 0, y: 0 },
      { x: 1, y: 0 },
      { x: 0, y: 1 },
      { x: 1, y: 1 },
    ])
    const forced = forceLayout(services, links, {
      width: 400,
      height: 400,
      seed: 1,
    })
    expect(forced).toEqual(
      forceLayout(services, links, { width: 400, height: 400, seed: 1 })
    )
    expect(
      new Set(
        [...forced.values()].map(
          (point) => `${String(point.x)},${String(point.y)}`
        )
      ).size
    ).toBe(4)
  })

  it("zooms within limits around an anchor", () => {
    expect(zoomView(initialView, 100).zoom).toBe(maxZoom)
    expect(zoomView(initialView, 0.001).zoom).toBe(minZoom)
    expect(zoomView(initialView, 2, { x: 10, y: 20 })).toEqual({
      zoom: 2,
      panX: -10,
      panY: -20,
    })
    expect(wheelFactor(0, 0)).toBe(1)
    expect(wheelFactor(1, 1)).toBeCloseTo(Math.exp(-0.032))
    expect(wheelFactor(1, 2)).toBeCloseTo(Math.exp(-0.8))
  })
})
