import type { ReactNode } from "react"
import { QueryClientProvider } from "@tanstack/react-query"
import {
  createMemoryHistory,
  createRootRoute,
  createRouter,
  RouterProvider,
} from "@tanstack/react-router"
import { fireEvent, render, waitFor } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { afterEach, beforeEach, vi } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import type { Annotation } from "@/annotations/queries"
import type { PanelDataResponse, WireFrame } from "@/dashboards/queries"
import { DatasourceListProvider } from "@/datasources/queries"
import {
  AnchorLayoutProvider,
  createAnchorLayoutStore,
} from "@/panels/anchor-layout"
import type { Anchor, Point, Rect } from "@/panels/anchors"
import { rendererManifests } from "@/panels/index"
import { must } from "@/panels/must"
import { PanelBody, StaticPanelBody } from "@/panels/panel-body"
import { createSharedCursor } from "@/panels/shared-cursor"
import type { StaticPanelProps } from "@/panels/types"
import type { DataPanel } from "@/spec"
import { parseSearch, stringifySearch } from "@/lib/search"
import { fixture } from "@/test/api-fixtures"
import { testQueryClient } from "@/test/render"

export type DrawCall = { name: string; args: unknown[] }

const defaults: Record<string, unknown> = {
  fillStyle: "#000000",
  strokeStyle: "#000000",
  font: "10px sans-serif",
  lineWidth: 1,
  globalAlpha: 1,
  textAlign: "start",
  textBaseline: "alphabetic",
  lineDash: [],
}

export const drawn: DrawCall[] = []

function fakeContext(canvas: HTMLCanvasElement): CanvasRenderingContext2D {
  const state: Record<string, unknown> = { ...defaults }
  const record =
    (name: string) =>
    (...args: unknown[]) => {
      drawn.push({ name, args })
      if (name === "measureText") {
        const text = String(args[0])
        return {
          width: text.length * 6,
          actualBoundingBoxAscent: 8,
          actualBoundingBoxDescent: 2,
        }
      }
      if (name === "getLineDash") return state.lineDash
      if (name === "setLineDash") state.lineDash = args[0]
      if (name.startsWith("create")) return { addColorStop: () => undefined }
      if (name === "getImageData") {
        return { data: new Uint8ClampedArray(4), width: 1, height: 1 }
      }
      if (name === "isPointInPath" || name === "isPointInStroke") return false
      return undefined
    }
  return new Proxy({} as CanvasRenderingContext2D, {
    get: (_target, prop: string) =>
      prop === "canvas" ? canvas : prop in state ? state[prop] : record(prop),
    set: (_target, prop: string, value) => {
      state[prop] = value
      return true
    },
  })
}

class FakePath2D {
  moveTo() {}
  lineTo() {}
  rect() {}
  arc() {}
  closePath() {}
  bezierCurveTo() {}
  quadraticCurveTo() {}
  addPath() {}
  ellipse() {}
  roundRect() {}
  arcTo() {}
}

export function installCanvas() {
  vi.stubGlobal("Path2D", FakePath2D)
  vi.spyOn(HTMLCanvasElement.prototype, "getContext").mockImplementation(
    function (this: HTMLCanvasElement) {
      return fakeContext(this)
    } as never
  )
}

function routed(ui: ReactNode) {
  const router = createRouter({
    routeTree: createRootRoute({ component: () => ui }),
    history: createMemoryHistory({ initialEntries: ["/d/dash"] }),
    parseSearch,
    stringifySearch,
  })
  return <RouterProvider router={router} />
}

export function preparePanelEnvironment(width = 600, height = 300) {
  beforeEach(() => {
    drawn.length = 0
    installCanvas()
    stubLayout(width, height)
  })
  afterEach(() => {
    vi.restoreAllMocks()
    vi.unstubAllGlobals()
  })
}

export function textsDrawn(): string[] {
  return drawn
    .filter((call) => call.name === "fillText")
    .map((call) => String(call.args[0]))
}

export function stubLayout(width = 600, height = 300) {
  vi.spyOn(HTMLElement.prototype, "clientWidth", "get").mockReturnValue(width)
  vi.spyOn(HTMLElement.prototype, "clientHeight", "get").mockReturnValue(height)
  vi.spyOn(Element.prototype, "getBoundingClientRect").mockReturnValue(
    new DOMRect(0, 0, width, height)
  )
}

export function panelData(
  frames: WireFrame[],
  meta: Record<string, unknown> = {}
): PanelDataResponse {
  return fixture(componentSchemas.PanelData, {
    frames,
    meta: {
      kind: "range",
      from: "2026-11-21T10:00:00Z",
      to: "2026-11-21T11:00:00Z",
      step_ms: 60_000,
      executed_at: "2026-11-21T11:00:00Z",
      ...meta,
    },
  })
}

type Options = {
  width?: number
  height?: number
  vars?: Record<string, string[]>
  timezone?: string
  meta?: Record<string, unknown>
  ghost?: WireFrame[]
  exemplars?: WireFrame[]
  annotations?: readonly Annotation[]
  asTable?: boolean
  onTimeRangeSelect?: (from: number, to: number) => void
  wrap?: (ui: ReactNode) => ReactNode
}

let scopes = 0

export async function renderPanel(
  panel: DataPanel,
  frames: WireFrame[],
  options: Options = {}
) {
  const store = createAnchorLayoutStore()
  const cursor = createSharedCursor()
  const onTimeRangeSelect = options.onTimeRangeSelect ?? vi.fn()
  const data = panelData(frames, options.meta)
  if (options.exemplars) data.exemplars = options.exemplars
  const body = (
    <PanelBody
      panel={panel}
      data={data}
      {...(options.ghost ? { ghost: panelData(options.ghost) } : {})}
      width={options.width ?? 600}
      height={options.height ?? 300}
      stateScope={`test-${String(scopes++)}`}
      cursor={cursor}
      onTimeRangeSelect={onTimeRangeSelect}
      vars={options.vars ?? {}}
      timezone={options.timezone ?? "UTC"}
      from="now-1h"
      to="now"
      {...(options.asTable ? { asTable: true } : {})}
      {...(options.annotations ? { annotations: options.annotations } : {})}
    />
  )
  const user = userEvent.setup()
  const view = render(
    <QueryClientProvider client={testQueryClient()}>
      <DatasourceListProvider
        value={[
          { uid: "ds", type: "prometheus" },
          { uid: "pg", type: "postgres" },
        ]}
      >
        <AnchorLayoutProvider value={store}>
          {routed(options.wrap ? options.wrap(body) : body)}
        </AnchorLayoutProvider>
      </DatasourceListProvider>
    </QueryClientProvider>
  )
  await waitFor(() => expectNoSkeleton(view.container), { timeout: 10_000 })
  return { view, store, cursor, user, onTimeRangeSelect }
}

function expectNoSkeleton(container: HTMLElement) {
  if (container.querySelector('[data-slot="skeleton"]')) {
    throw new Error("still loading")
  }
  if (container.childElementCount === 0) throw new Error("nothing rendered")
}

export async function renderStatic(
  panel: StaticPanelProps["panel"],
  options: Partial<Omit<StaticPanelProps, "panel">> & {
    wrap?: (ui: ReactNode) => ReactNode
  } = {}
) {
  const body = (
    <StaticPanelBody
      panel={panel}
      width={options.width ?? 600}
      height={options.height ?? 300}
      vars={options.vars ?? {}}
      from={options.from ?? "now-1h"}
      to={options.to ?? "now"}
    />
  )
  const user = userEvent.setup()
  const view = render(
    <QueryClientProvider client={testQueryClient()}>
      {routed(options.wrap ? options.wrap(body) : body)}
    </QueryClientProvider>
  )
  await waitFor(() => expectNoSkeleton(view.container), { timeout: 10_000 })
  return { view, user }
}

export async function renderRouted(ui: ReactNode) {
  const user = userEvent.setup()
  const view = render(
    <QueryClientProvider client={testQueryClient()}>
      {routed(ui)}
    </QueryClientProvider>
  )
  await waitFor(() => expectNoSkeleton(view.container), { timeout: 10_000 })
  return { view, user }
}

type LooseAnchors = {
  hitTest: (layout: unknown, point: Point) => Anchor | null
  locate: (layout: unknown, anchor: Anchor) => Rect | null
  rangeTest: (layout: unknown, start: Point, end: Point) => Anchor | null
  reveal: (layout: unknown, anchor: Anchor) => boolean
  hides: (layout: unknown, anchor: Anchor) => boolean
}

export async function anchorsOf(type: string): Promise<LooseAnchors> {
  const load = rendererManifests.get(type)?.anchors
  if (!load) throw new Error(`${type} has no anchors`)
  const anchors = await load()
  return {
    hitTest: (layout, point) => anchors.hitTest(layout as never, point),
    locate: (layout, anchor) => must(anchors.locate)(layout as never, anchor),
    rangeTest: (layout, start, end) =>
      must(anchors.rangeTest)(layout as never, start, end),
    reveal: (layout, anchor) => must(anchors.reveal)(layout as never, anchor),
    hides: (layout, anchor) => must(anchors.hides)(layout as never, anchor),
  }
}

export async function hitAt(
  type: string,
  store: ReturnType<typeof createAnchorLayoutStore>,
  point: Point
) {
  const anchors = await anchorsOf(type)
  const layout = store.current()?.layout
  return layout === undefined ? null : anchors.hitTest(layout, point)
}

export function hoverPlot(container: HTMLElement, x: number, y = 100) {
  const over = must(
    container.querySelector<HTMLElement>(".u-over") ?? undefined
  )
  Object.defineProperty(over, "matches", {
    value: (selector: string) =>
      selector === ":hover" || Element.prototype.matches.call(over, selector),
  })
  fireEvent.mouseEnter(over, { clientX: x, clientY: y })
  fireEvent.mouseMove(over, { clientX: x, clientY: y })
  return over
}
