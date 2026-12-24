import { describe, expect, it } from "vitest"

import type { Feature } from "../layers/geojson"
import { atlasOf, buildGazetteer, gazetteerName, resolveLookup } from "./lookup"

const square = (west: number, south: number, size: number) =>
  [
    [west, south],
    [west + size, south],
    [west + size, south + size],
    [west, south + size],
    [west, south],
  ] as const

describe("gazetteers", () => {
  it.each<[unknown, string, string | null]>([
    ["usa-states", "usa-states", "usa-states"],
    ["airports", "airports", null],
    ["moon", "countries", "countries"],
  ])("reads %j as %s", (value, name, atlas) => {
    const named = gazetteerName(value)
    expect(named).toBe(name)
    expect(atlasOf(named)).toBe(atlas)
  })

  it("resolves a loaded, pending or unavailable lookup", () => {
    const gazetteer = { find: () => null }
    expect(resolveLookup("countries", { countries: gazetteer })).toEqual({
      state: "ready",
      gazetteer,
    })
    expect(resolveLookup("usa-states", {})).toEqual({ state: "pending" })
    expect(resolveLookup("airports", {}).state).toBe("unavailable")
  })

  it("finds countries by name, codes and aliases at their largest ring", () => {
    const features: Feature[] = [
      {
        id: "250",
        properties: { name: "France" },
        geometry: {
          type: "MultiPolygon",
          coordinates: [[square(0, 40, 10)], [square(50, 0, 1)]],
        },
      },
      {
        id: "999",
        properties: {},
        geometry: { type: "Point", coordinates: [1, 1] },
      },
      {
        id: "250",
        properties: { name: 3 },
        geometry: { type: "Polygon", coordinates: [[]] },
      },
    ]
    const gazetteer = buildGazetteer("countries", features)
    const place = gazetteer.find(" fra ")
    expect(place?.lon).toBeCloseTo(5, 0)
    expect(gazetteer.find("France")).toEqual(place)
    expect(gazetteer.find("FR")).toEqual(place)
    expect(gazetteer.find(250)).toBeNull()
    expect(gazetteer.find(null)).toBeNull()
  })

  it("finds states by their postal code", () => {
    const gazetteer = buildGazetteer("usa-states", [
      {
        id: "06",
        properties: { name: "California" },
        geometry: { type: "Polygon", coordinates: [square(-120, 35, 4)] },
      },
    ])
    expect(gazetteer.find("ca")?.lat).toBeCloseTo(37, 0)
  })
})
