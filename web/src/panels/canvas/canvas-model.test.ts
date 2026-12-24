import { describe, expect, it } from "vitest"

import type { WireFrame } from "@/dashboards/queries"
import { dataPanel, frame, num, str } from "@/test/panel-frames"

import { createFieldResolver } from "../field-config"
import { must } from "../must"
import { prepareFrames } from "../transforms"
import { canvasModel } from "./canvas-model"

const body = { width: 200, height: 100 }
const noRgb = () => null

function modelOf(
  display: Record<string, unknown>,
  frames: WireFrame[] = [frame([num("cpu", [10, 40])])],
  props: Record<string, unknown> = {}
) {
  const panel = dataPanel("canvas", { ...props, display })
  return canvasModel(
    prepareFrames(panel, frames),
    createFieldResolver(panel),
    display,
    body,
    noRgb
  )
}

const at = (id: string, extra: Record<string, unknown> = {}) => ({
  id,
  kind: "rectangle",
  left: 0,
  top: 0,
  width: 20,
  height: 20,
  ...extra,
})

describe("canvas model", () => {
  it("reads no elements or connections when the display has none", () => {
    expect(modelOf({ elements: "x", connections: 3 })).toMatchObject({
      elements: [],
      lines: [],
    })
  })

  it("binds nothing to a hidden or missing field", () => {
    const model = modelOf(
      {
        elements: [
          at("hidden", { kind: "metric", field: "cpu", fill: "field" }),
          at("missing", { field: "nope", fill: "field" }),
        ],
      },
      undefined,
      { overrides: [{ match: { field: "cpu" }, hidden: true }] }
    )
    expect(model.elements.map((e) => [e.valueText, e.fill])).toEqual([
      ["No data", null],
      [null, null],
    ])
  })

  it("loads no image from an empty reference or a field without text", () => {
    const model = modelOf(
      {
        backgroundImage: {},
        elements: [
          at("pic", { kind: "icon", image: { field: "url" } }),
          at("none", { kind: "icon", image: { field: "" } }),
        ],
      },
      [frame([num("cpu", [1]), str("url", ["", ""])])]
    )
    expect(model.root.background).toBeNull()
    expect(model.elements.map((e) => e.image)).toEqual([null, null])
  })

  it("shows a metric's threshold state only when its color is drawn from the field", () => {
    const thresholds = [{ color: "ok" }, { value: 20, color: "critical" }]
    const model = modelOf(
      {
        elements: [
          at("plain", { kind: "metric", field: "cpu" }),
          at("text", { kind: "metric", field: "cpu", textColor: "field" }),
          at("filled", { kind: "metric", field: "cpu", fill: "field" }),
        ],
      },
      undefined,
      { thresholds }
    )
    expect(model.elements.map((e) => e.state)).toEqual([
      null,
      {
        level: "critical",
        label: "Critical",
        color: "var(--threshold-critical)",
        labelColor: "var(--foreground)",
      },
      {
        level: "critical",
        label: "Critical",
        color: "var(--threshold-critical)",
        labelColor: null,
      },
    ])
  })

  it("draws a scheme-colored metric with its slot color and no state", () => {
    const model = modelOf(
      { elements: [at("m", { kind: "metric", field: "cpu", fill: "field" })] },
      undefined,
      { colorMode: "scheme", colorScheme: "blues", min: 0, max: 100 }
    )
    const [element] = model.elements
    expect(element?.fill).toBe("var(--series-1)")
    expect(element?.state).toBeNull()
  })

  it("passes a missing or unbounded value to actions", () => {
    const action = { title: "Go", url: "https://a.io" }
    const model = modelOf(
      {
        elements: [
          at("empty", { kind: "button", field: "gone", actions: [action] }),
          at("inf", { kind: "button", field: "inf", actions: [action] }),
        ],
      },
      [frame([num("gone", [null]), num("inf", [Infinity])])]
    )
    expect(model.elements.map((e) => e.value)).toEqual([
      { raw: "", text: "-", numeric: null },
      { raw: "Infinity", text: "+Inf", numeric: null },
    ])
  })

  it("fills an action's data fields from the last value of any field", () => {
    const model = modelOf(
      {
        elements: [
          at("b", {
            kind: "button",
            actions: [
              {
                title: "Go",
                url: "https://a.io/${__data.fields.host}",
              },
            ],
          }),
        ],
      },
      [frame([num("cpu", [1]), str("host", ["a", null])])]
    )
    expect(model.elements[0]?.actions[0]?.fields).toEqual({ host: "a" })
  })

  it("fills a text template with or without data", () => {
    const template = "cpu ${__value.text}"
    const bound = modelOf({ elements: [at("t", { textTemplate: template })] })
    expect(bound.elements[0]?.text).toBe("cpu ")
    const unbound = modelOf(
      {
        elements: [
          at("t", { textTemplate: template }),
          at("e", { textTemplate: "${__value.text}" }),
        ],
      },
      []
    )
    expect(unbound.elements.map((e) => e.text)).toEqual(["cpu ", null])
  })

  it("skips connections that are not objects or name no placed elements", () => {
    const model = modelOf({
      elements: ["x", at("a"), at("b", { left: 50 })],
      connections: [
        "x",
        { from: 1, to: "b" },
        { from: "a", to: 2 },
        { from: "a", to: "nope" },
        { from: "a", to: "b" },
      ],
    })
    expect(model.lines.map((line) => line.key)).toEqual(["4:a:b"])
    expect(model.lines[0]).toMatchObject({
      path: "straight",
      lineStyle: "solid",
      arrow: "none",
    })
  })

  it("drops a bare connection between elements in the same place", () => {
    const model = modelOf({
      elements: [at("a"), at("b")],
      connections: [{ from: "a", to: "b" }],
    })
    expect(model.lines).toEqual([])
  })

  it("starts a connection at the center when its first vertex is there and skips bad vertices", () => {
    const model = modelOf({
      elements: [at("a"), at("b", { left: 50 })],
      connections: [
        {
          from: "a",
          to: "b",
          vertices: ["x", { x: "1", y: 2 }, { x: 10, y: 10 }],
        },
      ],
    })
    const [line] = model.lines
    expect(must(line).points[0]).toEqual({ x: 20, y: 10 })
    expect(must(line).points).toHaveLength(3)
  })

  it("scales a connection's width by its field without set limits", () => {
    const model = modelOf(
      {
        elements: [at("a"), at("b", { left: 50 })],
        connections: [{ from: "a", to: "b", widthField: "cpu" }],
      },
      [frame([num("cpu", [0, 10])])]
    )
    expect(model.lines[0]?.width).toBeGreaterThan(1)
  })
})
