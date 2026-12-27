import { describe, expect, it } from "vitest"

import { ApiError } from "@/api/errors"
import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture } from "@/test/api-fixtures"

import { makeDashboardProblem } from "./make-dashboard-problem"

function panel(title: string, state: "live" | "requested") {
  return fixture(componentSchemas.ObservationBlock, {
    id: title,
    kind: "panel",
    state,
    body: { panel: { title } },
  })
}

const blocks = [
  fixture(componentSchemas.ObservationBlock, { id: "t", kind: "text" }),
  panel("Suggested", "requested"),
  panel("Errors", "live"),
  panel("Latency", "live"),
]

function invalid(path: string) {
  return new ApiError(422, "invalid_spec", "spec is invalid", [
    { path, code: "schema", message: "unit is not known" },
  ])
}

describe("makeDashboardProblem", () => {
  it.each([
    [
      invalid("/panels/1/unit"),
      'The panel "Latency" cannot go on a dashboard: unit is not known',
    ],
    [
      invalid("/panels/0"),
      'The panel "Errors" cannot go on a dashboard: unit is not known',
    ],
    [invalid("/panels/9"), "unit is not known"],
    [invalid("/title"), "unit is not known"],
  ])("explains the first issue", (error, text) => {
    expect(makeDashboardProblem(error, blocks)).toBe(text)
  })
})
