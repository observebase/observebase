import { describe, expect, it } from "vitest"

import schemaText from "../../../spec/schema/observespec.v0.json?raw"
import {
  isRenderable,
  isStaticPanel,
  preloadRenderer,
  rendererManifests,
} from "./index"

type Schema = { $defs: Record<string, { properties: { type: unknown } }> }

const schema = JSON.parse(schemaText) as Schema

function typesOf(def: string): string[] {
  const type = schema.$defs[def]?.properties.type as {
    enum?: string[]
    const?: string
  }
  return type.enum ?? (type.const === undefined ? [] : [type.const])
}

const schemaTypes = [
  ...typesOf("dataPanel"),
  ...["textPanel", "placeholderPanel", "dashlistPanel", "newsPanel"].flatMap(
    typesOf
  ),
]

describe("renderer manifests", () => {
  it("cover every panel type in the schema and nothing else", () => {
    expect([...rendererManifests.keys()].sort()).toEqual(
      [...schemaTypes].sort()
    )
  })

  it.each(schemaTypes)("make %s renderable", (type) => {
    expect(isRenderable(type)).toBe(true)
  })

  it("make an unknown type unrenderable and ignore its preload", () => {
    expect(isRenderable("worldmap")).toBe(false)
    expect(() => preloadRenderer("worldmap")).not.toThrow()
  })

  it("keep every minimum size positive", () => {
    for (const manifest of rendererManifests.values()) {
      expect(manifest.minWidth ?? 1).toBeGreaterThan(0)
      expect(manifest.minHeight ?? 1).toBeGreaterThan(0)
    }
  })

  it.each([
    ["text", true],
    ["placeholder", true],
    ["dashlist", true],
    ["news", true],
    ["timeseries", false],
  ])("treat %s as static: %s", (type, expected) => {
    expect(isStaticPanel({ type })).toBe(expected)
  })
})
