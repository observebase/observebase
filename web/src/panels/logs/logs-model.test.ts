import { describe, expect, it } from "vitest"

import type { WireFrame } from "@/dashboards/queries"
import { dataPanel, frame, num, str, t0 } from "@/test/panel-frames"

import { createFieldResolver } from "../field-config"
import { must } from "../must"
import { prepareFrames } from "../transforms"
import {
  breaksLines,
  levelName,
  logLevel,
  logsModel,
  messageTokens,
  withoutLevels,
} from "./logs-model"

const display: Parameters<typeof logsModel>[2] = {
  order: "newest",
  dedup: "none",
  prettify: false,
  lineFields: [],
}

function modelOf(frames: WireFrame[], extra: Partial<typeof display> = {}) {
  const panel = dataPanel("logs")
  return logsModel(
    prepareFrames(panel, frames),
    createFieldResolver(panel),
    { ...display, ...extra },
    "UTC"
  )
}

describe("logs model", () => {
  it("takes the first text field that is not the level as the message", () => {
    const model = modelOf([
      frame([
        str("level", ["error"]),
        str("text", ["disk full"]),
        str("other", ["x"]),
      ]),
    ])
    expect(model.entries[0]).toMatchObject({
      message: "disk full",
      level: { kind: "error" },
    })
  })

  it("falls back to a number field as the message, named by its series", () => {
    const model = modelOf([
      frame([num("count", [3])]),
      frame([num("count", [4])], { labels: { job: "api" } }),
    ])
    expect(model.entries.map(({ message }) => message).sort()).toEqual([
      "3",
      expect.stringMatching(/api.* 4$/) as string,
    ])
  })

  it("leaves the message empty when the frame has only a time and a level", () => {
    const model = modelOf([
      frame([
        { name: "Time", type: "time", values: [t0] },
        str("level", ["info"]),
      ]),
    ])
    expect(model.entries[0]?.message).toBe("")
  })

  it("shows an empty message where a text row is missing", () => {
    expect(modelOf([frame([str("msg", [null])])]).entries[0]?.message).toBe("")
  })

  it("reads a level from a severity number and nothing outside its bands", () => {
    const model = modelOf(
      [
        frame([
          { name: "Time", type: "time", values: [t0, t0 + 1, t0 + 2] },
          str("msg", ["a", "b", "c"]),
          num("SeverityNumber", [17, 99, 2.5]),
        ]),
      ],
      { order: "oldest" }
    )
    expect(model.entries.map(({ level }) => level?.word ?? null)).toEqual([
      "Error",
      null,
      null,
    ])
  })

  it("sorts lines without a time last either way", () => {
    const rows = frame([
      { name: "Time", type: "time", values: [null, t0, null, t0 + 5] },
      str("msg", ["a", "b", "c", "d"]),
    ])
    expect(
      modelOf([rows], { order: "oldest" }).entries.map((e) => e.message)
    ).toEqual(["b", "d", "a", "c"])
    expect(modelOf([rows]).entries.map((e) => e.message)).toEqual([
      "d",
      "b",
      "a",
      "c",
    ])
  })

  it("expands JSON labels into details and names the frame", () => {
    const model = modelOf([
      frame([str("msg", ["x"])], {
        name: "app",
        labels: { attrs: '{"user":"ann","n":2}', job: "api" },
      }),
    ])
    expect(
      must(model.entries[0]).details.flatMap((detail) =>
        "text" in detail ? [[detail.name, detail.text]] : []
      )
    ).toEqual([
      ["__name__", "app"],
      ["attrs.user", "ann"],
      ["attrs.n", "2"],
      ["job", "api"],
    ])
  })

  it("keeps a detail as it is when its JSON does not hold an object", () => {
    const model = modelOf([
      frame([str("msg", ["[1,2]"]), str("bad", ["{oops"])]),
    ])
    expect(must(model.entries[0]).details.map(({ name }) => name)).toEqual([
      "msg",
      "bad",
    ])
  })

  it("shares no labels when there are no lines", () => {
    expect(modelOf([])).toEqual({
      entries: [],
      commonLabels: {},
      truncated: false,
    })
  })

  it("builds a line from chosen fields, skipping empty ones", () => {
    const model = modelOf(
      [
        frame([str("msg", ["boot"]), str("pod", [null])], {
          labels: { job: "api" },
        }),
      ],
      { lineFields: ["pod", "job", "msg"] }
    )
    expect(model.entries[0]?.message).toBe("api boot")
  })

  it("hides lines without a level as other", () => {
    const model = modelOf([frame([str("msg", ["plain"])])])
    expect(withoutLevels(model.entries, new Set(["other"]))).toEqual([])
  })

  it("keeps lines without a time apart in their keys", () => {
    const model = modelOf([frame([str("msg", ["same", "same"])])])
    expect(new Set(model.entries.map(({ key }) => key)).size).toBe(2)
  })
})

describe("line breaks", () => {
  it("wraps only a message with a break inside it", () => {
    expect(breaksLines('GET /api/cart 200 "-" "python-requests"\n')).toBe(false)
    expect(breaksLines("panic: boom\n  at main.go:12\n")).toBe(true)
  })
})

describe("log levels and tokens", () => {
  it("keeps an unknown level's own word", () => {
    expect(logLevel("unknown")).toEqual({
      word: "Other",
      kind: "other",
      raw: "unknown",
    })
    expect(logLevel(" ")).toBeNull()
    expect(levelName(logLevel("unknown"))).toBe("unknown")
    expect(levelName(logLevel("warn"))).toBe("Warning")
    expect(levelName(null)).toBeUndefined()
  })

  it("marks a key with an empty value", () => {
    expect(messageTokens("a= b")).toEqual([
      { kind: "key", text: "a" },
      { kind: "text", text: "=" },
      { kind: "text", text: " b" },
    ])
  })
})
