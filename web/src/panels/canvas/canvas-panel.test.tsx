import type { ReactNode } from "react"
import { fireEvent, screen, waitFor, within } from "@testing-library/react"
import { describe, expect, it, vi } from "vitest"

import type { DataPanel } from "@/spec"
import { completing } from "@/test/api-fixtures"
import { dataPanel, frame, num, str, time, times } from "@/test/panel-frames"
import {
  anchorsOf,
  hitAt,
  renderPanel,
  preparePanelEnvironment,
} from "@/test/panel-render"

import { ActionProvider } from "../actions/action-context"
import type { ActionContext } from "../actions/actions"
import { createFieldResolver } from "../field-config"
import { must } from "../must"
import { prepareFrames } from "../transforms"
import {
  canvasModel,
  emptyCanvasReason,
  iconOutlineWidth,
} from "./canvas-model"
import { arrowEnds, connectionPath, scaledWidth } from "./connections"
import { interactionOf, parseLinks } from "./element-links"
import { clampView, elementBox, parsePlacement, zoomedView } from "./placement"

preparePanelEnvironment()

const data = frame([
  time(times(3)),
  num("cpu", [10, 50, 95]),
  num("rpm", [100, 200, 300]),
  num("yaw", [0, 0, 45]),
  str("host", ["a", "b", "c"]),
  str("logo", [null, "https://cdn.io/logo.png", null]),
])

const box = { left: 0, top: 0, width: 20, height: 20 }

const hook = {
  title: "Restart",
  url: "https://hooks.example.com/restart/${__data.fields.host}",
  method: "POST",
  confirm: "Restart the host?",
  variables: [{ key: "reason", name: "Reason" }],
}

const elements = [
  {
    id: "cpu",
    kind: "metric",
    ...box,
    text: "CPU",
    field: "cpu",
    fill: "field",
    textColor: "field",
  },
  {
    id: "note",
    kind: "text",
    left: 25,
    top: 0,
    width: 20,
    height: 10,
    textTemplate: "Host ${__data.fields.host}",
    field: "cpu",
    align: "right",
    valign: "bottom",
  },
  {
    id: "box",
    kind: "rectangle",
    left: 50,
    top: 0,
    width: 20,
    height: 20,
    fill: "#336699",
    stroke: "info",
    strokeWidth: 2,
    radius: 4,
    backgroundImage: { url: "https://cdn.io/bg.png" },
    backgroundSize: "tile",
    rotation: 15,
  },
  {
    id: "oval",
    kind: "ellipse",
    left: 75,
    top: 0,
    width: 20,
    height: 20,
    fill: "warning",
  },
  {
    id: "known",
    kind: "icon",
    left: 0,
    top: 30,
    width: 10,
    height: 10,
    icon: "server",
    iconColor: "ok",
    strokeWidth: 2,
  },
  {
    id: "unknown",
    kind: "icon",
    left: 15,
    top: 30,
    width: 10,
    height: 10,
    icon: "nope",
  },
  {
    id: "logo",
    kind: "icon",
    left: 30,
    top: 30,
    width: 10,
    height: 10,
    image: { field: "logo" },
    text: "Logo",
  },
  {
    id: "rack",
    kind: "server",
    left: 45,
    top: 30,
    width: 10,
    height: 10,
    server: "database",
  },
  { id: "tri", kind: "triangle", left: 60, top: 30, width: 10, height: 10 },
  { id: "sky", kind: "cloud", left: 75, top: 30, width: 10, height: 10 },
  {
    id: "para",
    kind: "parallelogram",
    left: 0,
    top: 50,
    width: 10,
    height: 10,
  },
  {
    id: "fan",
    kind: "windTurbine",
    left: 15,
    top: 50,
    width: 10,
    height: 10,
    rateField: "rpm",
    field: "cpu",
  },
  {
    id: "top",
    kind: "droneTop",
    left: 30,
    top: 50,
    width: 10,
    height: 10,
    yawField: "yaw",
  },
  { id: "front", kind: "droneFront", left: 45, top: 50, width: 10, height: 10 },
  { id: "side", kind: "droneSide", left: 60, top: 50, width: 10, height: 10 },
  {
    id: "go",
    kind: "button",
    left: 0,
    top: 70,
    width: 20,
    height: 10,
    text: "Restart",
    buttonStyle: "success",
    actions: [hook],
  },
  {
    id: "idle",
    kind: "button",
    left: 25,
    top: 70,
    width: 20,
    height: 10,
    text: "Idle",
    buttonStyle: "destructive",
  },
  {
    id: "linked",
    kind: "text",
    left: 50,
    top: 70,
    width: 20,
    height: 10,
    text: "Docs",
    links: [
      { title: "Docs", url: "https://docs.io/${__value.raw}", newTab: true },
    ],
    field: "cpu",
  },
  {
    id: "menu",
    kind: "rectangle",
    left: 75,
    top: 70,
    width: 20,
    height: 10,
    text: "Menu",
    links: [{ title: "One", url: "https://one.io/${__value.raw}" }],
    actions: [hook],
    field: "cpu",
  },
  {
    id: "pinned",
    kind: "text",
    left: 0,
    top: 90,
    width: 10,
    height: 10,
    text: "Pinned",
    placement: {
      horizontal: "right",
      vertical: "bottom",
      right: 5,
      bottom: 5,
      width: 50,
      height: 20,
    },
  },
]

const connections = [
  {
    from: "cpu",
    to: "note",
    arrow: "both",
    path: "curved",
    vertices: [{ x: 22, y: 30 }],
    lineStyle: "dotted",
    color: "field",
    field: "cpu",
  },
  {
    from: "box",
    to: "oval",
    arrow: "forward",
    lineStyle: "dashed",
    widthField: "cpu",
    minWidth: 2,
    maxWidth: 6,
  },
  { from: "oval", to: "missing" },
]

function canvas(
  display: Record<string, unknown> = {},
  props: Partial<DataPanel> = {}
) {
  return dataPanel("canvas", {
    datasource: "pg",
    display: { elements, connections, ...display },
    thresholds: [{ color: "ok" }, { color: "critical", value: 80 }],
    ...props,
  })
}

const context: ActionContext = {
  dashboardId: "dash",
  version: 3,
  latestVersion: 3,
  canRun: true,
}

function withActions(value: ActionContext | null) {
  return (ui: ReactNode) => <ActionProvider value={value}>{ui}</ActionProvider>
}

function element(id: string) {
  return must(
    document.querySelector<HTMLElement>(
      `[data-canvas-element][data-element-id="${id}"]`
    ) ?? undefined
  )
}

describe("canvas panel", () => {
  it("draws every element kind with its bound value and threshold state", async () => {
    await renderPanel(canvas(), [data])
    const group = screen.getByRole("group", { name: "Panel" })
    expect(group).toHaveAttribute("data-elements", String(elements.length))
    expect(element("cpu")).toHaveTextContent("CPU95Critical")
    expect(element("cpu").querySelector("[data-canvas-state]")).toHaveAttribute(
      "data-canvas-state",
      "critical"
    )
    expect(element("note")).toHaveTextContent("Host c")
    expect(screen.getByRole("img", { name: "server" })).toBeInTheDocument()
    expect(screen.getByRole("img", { name: "nope" })).toBeInTheDocument()
    expect(screen.getByAltText("Logo")).toHaveAttribute(
      "src",
      expect.stringContaining("/api/v1/assets/image?url=") as string
    )
    expect(
      document.querySelectorAll("path[marker-start], path[marker-end]").length
    ).toBe(2)
  })

  it("shows an element's values in a tooltip on hover and focus", async () => {
    await renderPanel(canvas({ tooltip: "details" }), [data])
    const metric = element("cpu")
    fireEvent.pointerEnter(metric, { clientX: 20, clientY: 20 })
    expect(screen.getByRole("tooltip")).toHaveTextContent("cpu95")
    fireEvent.pointerLeave(metric)
    expect(screen.queryByRole("tooltip")).toBeNull()
    fireEvent.focus(element("fan"))
    expect(screen.getByRole("tooltip")).toHaveTextContent("rpm300")
  })

  it("names a wind turbine's values in its title without a tooltip", async () => {
    await renderPanel(canvas(), [data])
    expect(element("fan")).toHaveAttribute(
      "title",
      expect.stringContaining("rpm") as string
    )
  })

  it("opens links on an element and offers a menu when there are several targets", async () => {
    const { user } = await renderPanel(canvas(), [data], {
      wrap: withActions(context),
    })
    expect(
      screen.getByRole("link", { name: "Docs (opens in new tab)" })
    ).toHaveAttribute("href", "https://docs.io/95")
    await user.click(screen.getByRole("button", { name: "Menu options" }))
    expect(
      await screen.findByRole("menuitem", { name: "One" })
    ).toHaveAttribute("href", "https://one.io/95")
    await user.click(screen.getByRole("menuitem", { name: "Restart" }))
    expect(await screen.findByRole("alertdialog")).toHaveTextContent(
      "Restart the host?"
    )
  })

  it("asks before running an action and shows only its method and host", async () => {
    const fetch = completing(() => Response.json({ status: 200, ok: true }))
    vi.stubGlobal("fetch", fetch)
    const { user } = await renderPanel(canvas(), [data], {
      wrap: withActions(context),
    })
    await user.click(screen.getByRole("button", { name: "Restart" }))
    const dialog = await screen.findByRole("alertdialog")
    expect(dialog).toHaveTextContent(
      "Restart the host?POST to hooks.example.comObservebase sends this from its server."
    )
    expect(dialog).not.toHaveTextContent("/restart/")
    await user.type(within(dialog).getByLabelText("Reason"), "stuck{Enter}")
    await waitFor(() => expect(screen.queryByRole("alertdialog")).toBeNull())
    const request = must(fetch.mock.calls[0]?.[0]) as Request
    expect(request.url).toMatch(/\/api\/v1\/dashboards\/dash\/actions$/)
    expect(await request.json()).toEqual(
      expect.objectContaining({
        element: "go",
        action: 0,
        version: 3,
        inputs: { reason: "stuck" },
        fields: { host: "c" },
      })
    )
  })

  it.each([
    [
      "outbound_domain_not_allowed",
      403,
      "hooks.example.com is not allowed on this server.",
      true,
    ],
    ["action_failed", 502, "hooks.example.com did not answer.", false],
  ])("explains a %s failure", async (code, status, text, allowlist) => {
    vi.stubGlobal(
      "fetch",
      completing(() => Response.json({ error: "no", code }, { status }))
    )
    const { user } = await renderPanel(canvas(), [data], {
      wrap: withActions(context),
    })
    await user.click(screen.getByRole("button", { name: "Restart" }))
    await user.click(await screen.findByRole("button", { name: "Run" }))
    const dialog = await screen.findByRole("alertdialog")
    expect(
      await within(dialog).findByText(text, { exact: false })
    ).toBeInTheDocument()
    expect(
      within(dialog).queryByRole("link", { name: "Outbound access" }) !== null
    ).toBe(allowlist)
    await user.click(within(dialog).getByRole("button", { name: "Cancel" }))
    expect(screen.queryByRole("alertdialog")).toBeNull()
  })

  it.each([
    ["outside a dashboard", null, "Actions run from the dashboard."],
    [
      "without edit rights",
      { ...context, canRun: false },
      "Running actions needs Edit on this dashboard's folder.",
    ],
    [
      "on an old version",
      { ...context, version: 2 },
      "Actions run only on the latest version.",
    ],
  ])("disables actions %s", async (_name, value, reason) => {
    await renderPanel(canvas(), [data], { wrap: withActions(value) })
    expect(screen.getByRole("button", { name: "Restart" })).toHaveAttribute(
      "aria-disabled",
      "true"
    )
    expect(screen.getAllByText(reason).length).toBeGreaterThan(0)
    expect(screen.getByRole("button", { name: "Idle" })).toHaveAttribute(
      "aria-disabled",
      "true"
    )
  })

  it("zooms and pans within the panel", async () => {
    const { user } = await renderPanel(canvas({ panZoom: true }), [data])
    const stage = must(
      document.querySelector<HTMLElement>("[data-canvas-stage]") ?? undefined
    )
    const before = stage.style.transform
    await user.click(screen.getByRole("button", { name: "Zoom in" }))
    expect(stage.style.transform).not.toBe(before)
    const surface = must(stage.parentElement ?? undefined)
    HTMLElement.prototype.setPointerCapture = vi.fn()
    fireEvent.pointerDown(stage, { button: 0, clientX: 100, clientY: 100 })
    fireEvent.pointerMove(surface, { clientX: 1000, clientY: 1000 })
    fireEvent.pointerUp(surface)
    expect(stage.style.transform).toBe("translate(75px, 37.5px) scale(1.25)")
    await user.click(screen.getByRole("button", { name: "Zoom out" }))
    await user.click(screen.getByRole("button", { name: "Reset zoom" }))
    expect(stage.style.transform).toBe(before)
  })

  it("paints the panel background and border", async () => {
    await renderPanel(
      canvas({
        backgroundColor: "#112233",
        borderColor: "critical",
        borderWidth: 2,
        borderRadius: 6,
        backgroundImage: { url: "https://cdn.io/bg.png" },
        backgroundSize: "cover",
      }),
      [data]
    )
    const group = screen.getByRole("group", { name: "Panel" })
    expect(group).toHaveStyle({
      backgroundColor: "#112233",
      borderRadius: "6px",
    })
    expect(
      group.querySelector('[aria-hidden="true"].border-solid')
    ).toHaveStyle({ borderWidth: "2px" })
  })

  it("explains an empty canvas", async () => {
    await renderPanel(canvas({ elements: [], connections: [] }), [data])
    expect(screen.getByText(emptyCanvasReason)).toBeInTheDocument()
  })

  it("anchors the topmost element under a point", async () => {
    const { store } = await renderPanel(canvas(), [data])
    expect(await hitAt("canvas", store, { x: 1, y: 1 })).toEqual(
      expect.objectContaining({ kind: "element", id: "pinned" })
    )
    const anchors = await anchorsOf("canvas")
    const layout = {
      body: { width: 10, height: 10 },
      elements: [{ id: "a", rect: { x: 0, y: 0, width: 5, height: 5 } }],
    }
    expect(
      anchors.locate(layout, { kind: "element", pos: { x: 0, y: 0 }, id: "a" })
    ).toEqual(layout.elements[0]?.rect)
    expect(
      anchors.locate(layout, { kind: "row", pos: { x: 0, y: 0 } })
    ).toBeNull()
    expect(anchors.hitTest(layout, { x: 9, y: 9 })).toBeNull()
  })
})

describe("canvas model", () => {
  const panel = canvas()
  const prepared = prepareFrames(panel, [data])
  const fields = createFieldResolver(panel)
  const body = { width: 200, height: 100 }

  it("reads only valid elements and picks readable text on a fill", () => {
    const model = canvasModel(
      prepared,
      fields,
      {
        elements: [
          ...elements.slice(2, 4),
          { id: "bad", kind: "nope" },
          { id: "zero", kind: "text", left: 0, top: 0, width: 0, height: 5 },
        ],
      },
      body,
      () => [0, 0, 0]
    )
    expect(model.elements.map((item) => [item.id, item.textColor])).toEqual([
      ["box", expect.any(String)],
      ["oval", expect.any(String)],
    ])
  })

  it("scales a connection's width by its field", () => {
    const model = canvasModel(prepared, fields, { elements, connections }, body)
    expect(model.lines.map((line) => [line.key, line.width])).toEqual([
      ["0:cpu:note", 2],
      ["1:box:oval", 6],
    ])
    expect(scaledWidth(5, { min: 0, max: 10 }, { min: 6, max: 2 })).toBe(4)
    expect(scaledWidth(5, { min: 1, max: 1 }, {})).toBe(1)
  })

  it.each([
    [
      {
        horizontal: "left",
        vertical: "top",
        left: 5,
        top: 6,
        width: 7,
        height: 8,
      },
      { left: 5, top: 6, width: 7, height: 8 },
    ],
    [
      {
        horizontal: "leftright",
        vertical: "topbottom",
        left: 10,
        right: 20,
        top: 5,
        bottom: 15,
      },
      { left: 10, top: 5, width: 170, height: 80 },
    ],
    [
      { horizontal: "center", vertical: "center", width: 20, height: 10 },
      { left: 20, top: 20, width: 20, height: 10 },
    ],
    [
      { horizontal: "scale", vertical: "scale" },
      { left: 20, top: 20, width: 20, height: 10 },
    ],
  ])("places %o", (placement, expected) => {
    expect(
      elementBox(
        { left: 10, top: 20, width: 10, height: 10 },
        parsePlacement(placement),
        body
      )
    ).toEqual(expected)
  })

  it("ignores a placement it cannot read", () => {
    expect(
      parsePlacement({ horizontal: "toString", vertical: "top" })
    ).toBeNull()
    expect(parsePlacement("left")).toBeNull()
  })

  it("keeps a zoomed view inside the panel unless panning is infinite", () => {
    const view = zoomedView({ zoom: 1, panX: 0, panY: 0 }, 2, body, false)
    expect(clampView({ ...view, panX: 500, panY: -500 }, body, false)).toEqual({
      zoom: 2,
      panX: 100,
      panY: -50,
    })
    expect(clampView({ ...view, panX: 500 }, body, true).panX).toBe(500)
  })

  it("draws straight and curved connections", () => {
    const points = [
      { x: 0, y: 0 },
      { x: 10, y: 10 },
      { x: 20, y: 0 },
    ]
    expect(connectionPath(points, "straight")).toBe("M 0 0 L 10 10 L 20 0")
    expect(connectionPath(points, "curved")).toMatch(/^M 0 0 C .* C .* 20 0$/)
    expect(connectionPath([{ x: 0, y: 0 }], "straight")).toBe("")
    expect(arrowEnds("reverse")).toEqual({ start: true, end: false })
    expect(iconOutlineWidth(1, { width: 24, height: 48 })).toBe(4)
  })

  it("reads links and decides how an element is clicked", () => {
    expect(
      parseLinks([
        { title: "a", url: "https://a.io", newTab: true },
        { title: "", url: "x" },
        "x",
      ])
    ).toEqual([{ title: "a", url: "https://a.io", newTab: true }])
    const link = { title: "a", href: "https://a.io", newTab: false }
    expect(
      interactionOf({ kind: "text", oneClick: null, actions: [] }, [])
    ).toEqual({ mode: "none" })
    expect(
      interactionOf({ kind: "text", oneClick: "link", actions: [] }, [
        link,
        link,
      ])
    ).toEqual(expect.objectContaining({ mode: "direct" }))
  })
})
