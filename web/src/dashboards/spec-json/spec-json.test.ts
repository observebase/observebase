import { describe, expect, it } from "vitest"

import type { Dashboard } from "@/spec"
import { validateSpecSchema } from "@/spec/validate"

import { evaluateSpecJson, formatSpec } from "./spec-json"

const spec: Dashboard = {
  specVersion: "0",
  title: "Shop",
  time: { from: "now-1h", to: "now" },
  panels: [
    {
      id: "a",
      type: "stat",
      title: "a",
      gridPos: { x: 0, y: 0, w: 12, h: 4 },
      datasource: "ch",
      queries: [{ query: "q" }],
    },
  ],
}

describe("editing the Spec as JSON", () => {
  it.each([
    ["{", "invalid", ["Line 1, column 2: The JSON ends too soon."]],
    [
      `x${formatSpec(spec)}`,
      "invalid",
      ["Line 1, column 1: Unexpected character 'x'."],
    ],
    ["[]", "invalid", ["The Spec must be a JSON object."]],
    [formatSpec(spec), "unchanged", undefined],
    [
      JSON.stringify({
        ...spec,
        panels: [{ ...spec.panels[0], type: "pie" }, { gridPos: {} }],
      }),
      "invalid",
      [
        '/panels/0/type: "pie" is not a panel type.',
        "/panels/1/type: The panel needs a type.",
      ],
    ],
    [
      JSON.stringify({ ...spec, title: 4 }),
      "invalid",
      ["/title: must be string"],
    ],
  ])("evaluates %s", (text, kind, lines) => {
    const result = evaluateSpecJson(text, spec, validateSpecSchema)
    expect(result.kind).toBe(kind)
    if (result.kind !== "invalid") return
    if (lines instanceof RegExp) expect(result.lines.join("\n")).toMatch(lines)
    else expect(result.lines).toEqual(lines)
  })

  it("returns the parsed Spec when it is valid", () => {
    const result = evaluateSpecJson(
      JSON.stringify({ ...spec, title: "New" }),
      spec,
      validateSpecSchema
    )
    expect(result).toEqual({ kind: "valid", spec: { ...spec, title: "New" } })
  })
})
