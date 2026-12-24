// @vitest-environment node
import { describe, expect, it } from "vitest"

import { loadSpecValidator } from "./index"
import { validateSpecSchema } from "./validate"

const examples = import.meta.glob<unknown>("../../../spec/examples/*.json", {
  eager: true,
  import: "default",
})
const invalid = import.meta.glob<unknown>(
  "../../../spec/examples/invalid/**/*.json",
  { eager: true, import: "default" }
)
const invalidDir = "../../../spec/examples/invalid/"

function fixtureAt(file: string): unknown {
  return invalid[invalidDir + file]
}

type Case = { file: string; layer: "schema" | "semantic"; path: string }

const manifest = fixtureAt("expected.json") as { cases: Case[] }

function minimal(panel: Record<string, unknown>) {
  return {
    specVersion: "0",
    title: "T",
    time: { from: "now-1h", to: "now" },
    panels: [
      {
        id: "p1",
        type: "stat",
        title: "Rows",
        gridPos: { x: 0, y: 0, w: 6, h: 4 },
        datasource: "ch",
        queries: [{ query: "SELECT 1" }],
        ...panel,
      },
    ],
  }
}

describe("validateSpecSchema", () => {
  it.each(Object.keys(examples))("accepts the example %s", (name) => {
    const result = validateSpecSchema(examples[name])
    expect(result.valid ? [] : result.issues).toEqual([])
  })

  it("lists every invalid fixture on disk in the manifest", () => {
    const listed = new Set(manifest.cases.map((c) => c.file))
    const onDisk = Object.keys(invalid)
      .map((path) => path.slice(invalidDir.length))
      .filter((file) => file !== "expected.json")
    expect(onDisk.filter((file) => !listed.has(file))).toEqual([])
  })

  it.each(manifest.cases.filter((c) => c.layer === "schema"))(
    "reports $file only at $path",
    ({ file, path }) => {
      const result = validateSpecSchema(fixtureAt(file))
      expect(result.valid).toBe(false)
      const issues = result.valid ? [] : result.issues
      expect(issues.map((issue) => issue.path)).toContain(path)
      expect(
        issues.filter(
          (issue) => issue.path !== path && !issue.path.startsWith(path + "/")
        )
      ).toEqual([])
    }
  )

  it.each(manifest.cases.filter((c) => c.layer === "semantic"))(
    "passes the schema for the semantic case $file",
    ({ file }) => {
      expect(validateSpecSchema(fixtureAt(file)).valid).toBe(true)
    }
  )

  it("returns the spec it accepted", () => {
    const spec = minimal({})
    expect(validateSpecSchema(spec)).toEqual({ valid: true, spec })
  })

  it.each([
    [
      "a missing property",
      { queries: undefined },
      [{ path: "/panels/0", message: 'missing property "queries"' }],
    ],
    [
      "an unknown query property",
      { queries: [{ query: "x", colour: 1 }] },
      [{ path: "/panels/0/queries/0", message: 'unknown property "colour"' }],
    ],
    [
      "a bad query value at the query",
      { queries: [{ query: "x", hide: "yes" }] },
      [{ path: "/panels/0/queries/0/hide", message: "must be boolean" }],
    ],
    [
      "a mapping with two kinds",
      { mappings: [{ value: "1", regex: "x", text: "up" }] },
      [
        {
          path: "/panels/0/mappings/0",
          message:
            "mapping must have exactly one of value, range, regex, special",
        },
      ],
    ],
    [
      "a bad value inside the one kind a mapping has",
      { mappings: [{ value: "", text: "up" }] },
      [
        {
          path: "/panels/0/mappings/0/value",
          message: "must NOT have fewer than 1 characters",
        },
      ],
    ],
  ])("reports %s in words", (_, panel, issues) => {
    expect(validateSpecSchema(minimal(panel))).toEqual({
      valid: false,
      issues,
    })
  })

  it("collapses an override matching nothing into one sentence", () => {
    const result = validateSpecSchema(
      minimal({ overrides: [{ match: {}, props: {} }] })
    )
    expect(result.valid ? [] : result.issues).toContainEqual({
      path: "/panels/0/overrides/0/match",
      message:
        "match must have exactly one of query, series, seriesRegex, field, fieldType, value, fields",
    })
  })

  it("reports a bad panel inside a row at that panel", () => {
    const spec = {
      ...minimal({}),
      panels: [
        {
          id: "r",
          type: "row",
          title: "Row",
          gridPos: { x: 0, y: 0, w: 24, h: 1 },
          panels: [{ id: "t", type: "text", content: 3 }],
        },
      ],
    }
    const result = validateSpecSchema(spec)
    const paths = result.valid ? [] : result.issues.map((issue) => issue.path)
    expect(paths.length).toBeGreaterThan(0)
    expect(paths.every((path) => path.startsWith("/panels/0/panels/0"))).toBe(
      true
    )
  })

  it("is what loadSpecValidator loads", async () => {
    expect(await loadSpecValidator()).toBe(validateSpecSchema)
  })
})
