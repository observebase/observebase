import { describe, expect, it } from "vitest"

import type { WireFrame } from "@/dashboards/queries"
import type { DataPanel } from "@/spec"
import { dataPanel, frame, num, str, t0 } from "@/test/panel-frames"

import { createFieldResolver } from "../field-config"
import { must } from "../must"
import { prepareFrames } from "../transforms"
import { segmentAt, timelineModel, withoutStates } from "./timeline-model"

const second = 1000
const range = { from: t0, to: t0 + 10 * second }
const intervals = { step_ms: second, queries: [] }

function model(
  values: (string | null)[],
  props: Partial<DataPanel> = {},
  times: unknown[] = values.map((_, i) => t0 + i * second),
  extra: WireFrame["fields"] = []
) {
  const panel = dataPanel("state-timeline", props)
  return timelineModel(
    prepareFrames(panel, [
      frame([
        { name: "Time", type: "time", values: times },
        str("state", values),
        ...extra,
      ]),
    ]),
    createFieldResolver(panel),
    panel.display ?? {},
    range,
    intervals
  )
}

function texts(built: ReturnType<typeof model>) {
  return must(built.rows[0]).segments.map(({ text, from, to }) => [
    text,
    (from - t0) / second,
    (to - t0) / second,
  ])
}

describe("timeline model", () => {
  it("merges equal neighbours and skips rows without a numeric time", () => {
    expect(
      texts(
        model(["up", "up", "down", null], {}, [
          t0,
          t0 + second,
          "x",
          t0 + 3 * second,
        ])
      )
    ).toEqual([["up", 0, 3]])
  })

  it("leaves empty runs open unless nulls are spanned", () => {
    expect(texts(model(["up", null, "up"]))).toEqual([
      ["up", 0, 1],
      ["up", 2, 10],
    ])
    expect(texts(model(["up", null, "up"], { spanNulls: true }))).toEqual([
      ["up", 0, 10],
    ])
  })

  it("spans only gaps shorter than a time limit", () => {
    const values = ["up", null, "up", null, null, null, "down", null]
    expect(texts(model(values, { spanNulls: 2 * second }))).toEqual([
      ["up", 0, 3],
      ["down", 6, 7],
    ])
  })

  it.each<[string, Partial<DataPanel>]>([
    ["a fixed limit", { insertNulls: 1500 }],
    ["the query interval", { insertNulls: true }],
  ])("breaks long gaps at %s", (_name, props) => {
    expect(
      texts(
        model(["up", "up", "down"], props, [
          t0,
          t0 + 5 * second,
          t0 + 6 * second,
        ])
      )
    ).toEqual(
      props.insertNulls === true
        ? [
            ["up", 0, 1],
            ["up", 5, 6],
            ["down", 6, 10],
          ]
        : [
            ["up", 0, 1.5],
            ["up", 5, 6],
            ["down", 6, 10],
          ]
    )
  })

  it("keeps an explicit fill and line width", () => {
    const built = model(["up"], { fill: 40, lineWidth: 3 })
    expect(must(built.rows[0])).toMatchObject({ opacity: 0.4, border: 3 })
  })

  it("hides chosen states but keeps them in the legend", () => {
    const built = model(["up", "down", "up"])
    expect(withoutStates(built, new Set())).toBe(built)
    const hidden = withoutStates(built, new Set(["down"]))
    expect(texts(hidden).map(([text]) => text)).toEqual(["up", "up"])
    expect(hidden.states.map(({ text }) => text)).toEqual(["up", "down"])
  })

  it("finds the segment under a time", () => {
    const segments = must(model(["up", "down"]).rows[0]).segments
    expect(segmentAt(segments, t0 + 500)?.text).toBe("up")
    expect(segmentAt(segments, t0 + 1500)?.text).toBe("down")
    expect(segmentAt(segments, t0 - 1)).toBeNull()
    expect(segmentAt(segments, t0 + 20 * second)).toBeNull()
  })

  it("draws numbers by their mapped text", () => {
    const built = model(["a"], {}, [t0], [num("n", [5])])
    expect(built.rows.map(({ name }) => name)).toEqual(["state", "n"])
  })

  it("draws no row for a frame without a time", () => {
    const panel = dataPanel("state-timeline")
    expect(
      timelineModel(
        prepareFrames(panel, [frame([str("state", ["up"])])]),
        createFieldResolver(panel),
        {},
        range,
        intervals
      ).rows
    ).toEqual([])
  })
})
