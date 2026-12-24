import { describe, expect, it } from "vitest"

import type { Dashboard, DataPanel } from "@/spec"
import { validateSpecSchema } from "@/spec/validate"

import { lineDiff } from "./line-diff"
import {
  formatPanel,
  missingPanelMessage,
  parsePanelJson,
  withPanel,
} from "./panel-json"

const stat: DataPanel = {
  id: "s1",
  type: "stat",
  title: "Errors",
  gridPos: { x: 0, y: 0, w: 12, h: 4 },
  datasource: "ch",
  queries: [{ query: "SELECT 1" }],
}

const spec: Dashboard = {
  specVersion: "0",
  title: "Shop",
  time: { from: "now-1h", to: "now" },
  panels: [
    stat,
    {
      id: "r1",
      type: "row",
      title: "Row",
      gridPos: { x: 0, y: 4, w: 24, h: 1 },
      panels: [{ ...stat, id: "s2", gridPos: { x: 0, y: 5, w: 12, h: 4 } }],
    },
    {
      id: "t1",
      type: "text",
      title: "Notes",
      gridPos: { x: 12, y: 0, w: 12, h: 4 },
      content: "x",
    },
  ],
}

function parse(value: unknown, id = "s1") {
  const text = typeof value === "string" ? value : JSON.stringify(value)
  return parsePanelJson(text, spec, id, validateSpecSchema)
}

describe("editing a panel as JSON", () => {
  it("accepts a valid panel, at the top or inside a row", () => {
    expect(parse({ ...stat, title: "New" })).toEqual({
      ok: true,
      panel: { ...stat, title: "New" },
    })
    const child = {
      ...stat,
      id: "s2",
      title: "Child",
      gridPos: { x: 0, y: 5, w: 12, h: 4 },
    }
    expect(parse(child, "s2")).toEqual({ ok: true, panel: child })
  })

  it.each([
    ['{\n  "id": ', [{ path: "", scope: "panel" }]],
    [
      "[]",
      [
        {
          path: "",
          message: "The panel must be a JSON object.",
          scope: "panel",
        },
      ],
    ],
    [
      { ...stat, id: "s9" },
      [
        {
          path: "/id",
          message: 'The panel id must stay "s1".',
          scope: "panel",
        },
      ],
    ],
    [
      { ...stat, type: "row" },
      [
        {
          path: "/type",
          message: "Choose a data panel type or text.",
          scope: "panel",
        },
      ],
    ],
    [
      { ...stat, type: "pie" },
      [
        {
          path: "/type",
          message: '"pie" is not a panel type.',
          scope: "panel",
        },
      ],
    ],
    [
      { ...stat, type: undefined },
      [{ path: "/type", message: "The panel needs a type.", scope: "panel" }],
    ],
    [
      { ...stat, type: "text", content: "x" },
      [
        {
          path: "/type",
          message:
            "Use the panel type picker in the editor to change a data panel's type.",
          scope: "panel",
        },
      ],
    ],
    [
      { ...stat, title: 4 },
      [{ path: "/title", message: "must be string", scope: "panel" }],
    ],
    [{ ...stat, unknown: 1 }, [{ path: "", scope: "panel" }]],
  ])("reports %j", (value, issues) => {
    const result = parse(value)
    expect(result.ok).toBe(false)
    expect(result.ok ? [] : result.issues).toMatchObject(issues)
  })

  it("says when the panel is not in the version", () => {
    expect(parse({ ...stat, id: "gone" }, "gone")).toEqual({
      ok: false,
      issues: [{ path: "", message: missingPanelMessage, scope: "dashboard" }],
    })
  })

  it("puts a panel back where it was", () => {
    const top = withPanel(spec, "s1", { ...stat, title: "A" })
    expect(top?.panels[0]).toMatchObject({ title: "A" })
    const nested = withPanel(spec, "s2", { ...stat, id: "s2", title: "B" })
    expect(nested?.panels[1]).toMatchObject({ panels: [{ title: "B" }] })
    expect(withPanel(spec, "gone", stat)).toBeNull()
    expect(JSON.parse(formatPanel(stat))).toEqual(stat)
  })

  it("names the line and column of a syntax error in its own words", () => {
    expect(parse("{\n  b: 1\n}", "s1")).toEqual({
      ok: false,
      issues: [
        {
          path: "",
          message:
            "Unexpected character 'b'. Expected a double-quoted property name. (column 3)",
          scope: "panel",
          line: 2,
        },
      ],
    })
  })
})

describe("lineDiff", () => {
  it("marks kept, removed and added lines", () => {
    expect(lineDiff("a\nb\nc", "a\nx\nc\nd")).toEqual([
      { kind: "same", text: "a" },
      { kind: "del", text: "b" },
      { kind: "add", text: "x" },
      { kind: "same", text: "c" },
      { kind: "add", text: "d" },
    ])
    expect(lineDiff("", "a")).toEqual([{ kind: "add", text: "a" }])
    expect(lineDiff("a\nb", "")).toEqual([
      { kind: "del", text: "a" },
      { kind: "del", text: "b" },
    ])
  })

  it("replaces whole texts too long to compare", () => {
    const long = Array.from({ length: 401 }, (_, i) => `${i}`).join("\n")
    const lines = lineDiff(long, "x")
    expect(lines).toHaveLength(402)
    expect(lines.at(-1)).toEqual({ kind: "add", text: "x" })
  })
})
