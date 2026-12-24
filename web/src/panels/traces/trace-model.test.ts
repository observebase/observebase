import { describe, expect, it } from "vitest"

import type { WireFrame } from "@/dashboards/queries"
import { dataPanel, num, other, str } from "@/test/panel-frames"

import { createFieldResolver } from "../field-config"
import { prepareFrames } from "../transforms"
import {
  eventTicks,
  traceModel,
  visibleSpans,
  windowRows,
  type TraceModel,
} from "./trace-model"

type Found = Extract<TraceModel, { reason: null }>

function modelOf(
  fields: WireFrame["fields"],
  options: Parameters<typeof traceModel>[2] = {}
): TraceModel {
  const panel = dataPanel("traces")
  return traceModel(
    prepareFrames(panel, [{ ref: "A", fields }]),
    createFieldResolver(panel),
    options
  )
}

function found(model: TraceModel): Found {
  if (model.reason !== null) throw new Error(model.reason)
  return model
}

describe("trace model", () => {
  it("gives each service in a trace its own colour slot", () => {
    function slotsOf(services: string[]) {
      const model = found(
        modelOf([
          str(
            "traceID",
            services.map(() => "t")
          ),
          str(
            "spanID",
            services.map((_, index) => `s${String(index)}`)
          ),
          num(
            "startTime",
            services.map((_, index) => index)
          ),
          str("serviceName", services),
        ])
      )
      return new Map(model.spans.map((span) => [span.service, span.slot]))
    }
    const slots = slotsOf(["load-generator", "checkout"])
    expect(slots.get("checkout")).not.toBe(slots.get("load-generator"))
    expect(slots).toEqual(slotsOf(["checkout", "load-generator"]))
  })

  it("explains a frame without span ids and start times", () => {
    expect(modelOf([str("spanID", ["a"])]).reason).toMatch(
      /needs one row per span/
    )
    expect(
      modelOf([str("spanID", [""]), num("startTime", [1])]).reason
    ).toMatch(/needs one row per span/)
  })

  it("reads attributes, events and links in their written forms", () => {
    const model = found(
      modelOf([
        str("traceID", ["t"]),
        str("spanID", ["a"]),
        num("startTime", [10]),
        other("tags", [
          JSON.stringify([
            { key: "b", value: { n: 1 } },
            { key: "a", value: 2 },
            "x",
          ]),
        ]),
        other("serviceTags", [{ host: "h1", up: true }]),
        other("spanAttributes", ["not json"]),
        other("resourceAttributes", ["{broken"]),
        other("spanEvents", [
          JSON.stringify([
            { time_ms: 12, name: "retry", attributes: { n: 1 } },
            { time_ms: "x" },
            { time_ms: 13 },
            4,
          ]),
        ]),
        other("spanLinks", [
          [
            { trace_id: "t2", span_id: "s2", attributes: [1] },
            { trace_id: "t3" },
            "link",
          ],
        ]),
        other("statusCode", [null]),
        str("spanKind", [""]),
      ])
    )
    const [span] = model.spans
    expect(span?.attributes).toEqual([
      { key: "a", text: "2", source: "span" },
      { key: "b", text: '{"n":1}', source: "span" },
      { key: "host", text: "h1", source: "resource" },
      { key: "up", text: "true", source: "resource" },
    ])
    expect(span?.events).toEqual([
      { time: 12, name: "retry", attributes: { n: "1" } },
      { time: 13, name: "", attributes: {} },
    ])
    expect(span?.links).toEqual([
      { traceId: "t2", spanId: "s2", attributes: {} },
    ])
    expect(span).toMatchObject({
      error: false,
      kind: null,
      service: "",
      operation: "",
    })
  })

  it("reads nanosecond durations from a Duration column of whole numbers", () => {
    const model = found(
      modelOf([
        str("spanID", ["a", "b"]),
        str("parentSpanID", [null, "a"]),
        num("startTime", [0, 1]),
        num("Duration", [4_000_000, null]),
        str("statusCode", ["ERROR", "ok"]),
      ])
    )
    expect(model.spans.map((s) => [s.duration, s.error])).toEqual([
      [4, true],
      [0, false],
    ])
    expect(model.traceId).toBe("")
  })

  it("keeps a fractional Duration column in milliseconds", () => {
    const model = found(
      modelOf([
        str("spanID", ["a"]),
        num("startTime", [0]),
        num("Duration", [1.5]),
      ])
    )
    expect(model.spans[0]?.duration).toBe(1.5)
  })

  it("orders spans as a tree, keeps the first of a repeated id and breaks cycles", () => {
    const model = found(
      modelOf([
        str("spanID", ["root", "child", "child", "x", "y", "self"]),
        str("parentSpanID", [null, "root", "root", "y", "x", "self"]),
        num("startTime", [0, 1, 2, 3, 4, 5]),
        num("duration", [10, 1, 1, 1, 1, 1]),
      ])
    )
    expect(model.spans.map((s) => [s.id, s.depth])).toEqual([
      ["root", 0],
      ["child", 1],
      ["self", 0],
      ["x", 0],
      ["y", 1],
    ])
    expect(model.spans[0]?.hasChildren).toBe(true)
  })

  it("picks a trace by index, clamped to the traces found", () => {
    const fields = [
      str("traceID", ["t1", "t2"]),
      str("spanID", ["a", "b"]),
      num("startTime", [0, 0]),
    ]
    expect(found(modelOf(fields, { traceIndex: 9 }))).toMatchObject({
      traceId: "t2",
      traceIndex: 1,
      traceCount: 2,
    })
  })

  it("caps the spans and notes how many it showed", () => {
    const model = found(
      modelOf([str("spanID", ["a", "b", "c"]), num("startTime", [2, 0, 1])], {
        maxSpans: 2,
      })
    )
    expect(model.spans.map((s) => s.id)).toEqual(["b", "c"])
    expect(model.notes).toEqual(["Showing the first 2 of 3 spans."])
  })

  it("lays out an instant trace without dividing by zero", () => {
    const model = found(modelOf([str("spanID", ["a"]), num("startTime", [5])]))
    expect(model.spans[0]).toMatchObject({ offset: 0, width: 0 })
    expect(model.duration).toBe(0)
    expect(model.formatDuration(1500)).toMatch(/1\.5\s?s/)
  })
})

describe("visible spans", () => {
  it("hides the spans below a collapsed span", () => {
    const model = found(
      modelOf([
        str("spanID", ["root", "a", "a1", "b"]),
        str("parentSpanID", [null, "root", "a", "root"]),
        num("startTime", [0, 1, 2, 3]),
      ])
    )
    expect(visibleSpans(model.spans, new Set(["a"])).map((s) => s.id)).toEqual([
      "root",
      "a",
      "b",
    ])
  })

  it("reads links written as JSON and keeps attributes with the same key", () => {
    const model = found(
      modelOf([
        str("spanID", ["a"]),
        num("startTime", [0]),
        other("tags", [
          [
            { key: "k", value: 1 },
            { key: "k", value: 2 },
          ],
        ]),
        other("spanLinks", [JSON.stringify([{ trace_id: "t", span_id: "s" }])]),
      ])
    )
    expect(model.spans[0]?.links).toHaveLength(1)
    expect(model.spans[0]?.attributes.map((a) => a.text)).toEqual(["1", "2"])
  })
})

describe("event ticks", () => {
  const trace = { start: 0, duration: 100 }

  it("places events inside the zoomed window", () => {
    const events = [10, 50, 90].map((time) => ({
      time,
      name: "",
      attributes: {},
    }))
    expect(eventTicks(events, trace, { start: 0.4, end: 0.6 })).toEqual([0.5])
  })

  it("has no ticks for an instant trace or an empty window", () => {
    expect(
      eventTicks([], { start: 0, duration: 0 }, { start: 0, end: 1 })
    ).toEqual([])
    expect(eventTicks([], trace, { start: 0.5, end: 0.5 })).toEqual([])
  })

  it("stops at twenty ticks", () => {
    const events = Array.from({ length: 30 }, (_, time) => ({
      time,
      name: "",
      attributes: {},
    }))
    expect(eventTicks(events, trace, { start: 0, end: 1 })).toHaveLength(20)
  })
})

describe("row windows", () => {
  const base = {
    count: 100,
    rowHeight: 10,
    viewport: 50,
    detailHeight: 200,
    overscan: 1,
  }

  it.each<
    [
      string,
      number,
      number,
      { start: number; end: number; before: number; after: number },
    ]
  >([
    [
      "shows rows around the scroll without an open row",
      100,
      -1,
      { start: 9, end: 17, before: 90, after: 830 },
    ],
    [
      "counts an open row above the window in the space before it",
      400,
      5,
      { start: 19, end: 27, before: 390, after: 730 },
    ],
    [
      "counts an open row below the window in the space after it",
      0,
      50,
      { start: 0, end: 7, before: 0, after: 1130 },
    ],
    [
      "keeps the open row while its detail fills the view",
      100,
      9,
      { start: 8, end: 11, before: 80, after: 890 },
    ],
  ])("%s", (_, scrollTop, openIndex, window) => {
    expect(windowRows({ ...base, scrollTop, openIndex })).toEqual(window)
  })
})
