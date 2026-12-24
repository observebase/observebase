import { describe, expect, it } from "vitest"

import { decodeGeohash } from "./geohash"
import { fitBounds, worldView, zoomAround } from "./projection"
import { visibleTiles } from "./tiles"
import { parseWktPoint } from "./wkt"

describe("locations", () => {
  it.each<[string, boolean]>([
    ["", false],
    ["u4pruydqqvjxx", false],
    ["u4a!", false],
    ["U4PRUYD", true],
  ])("decodes the geohash %j: %s", (hash, decoded) => {
    expect(decodeGeohash(hash) !== null).toBe(decoded)
  })

  it.each<[unknown, { lon: number; lat: number } | null]>([
    [3, null],
    ["LINESTRING (1 2, 3 4)", null],
    ["SRID=4326;point(1.5 -2)", { lon: 1.5, lat: -2 }],
  ])("parses the WKT %j", (text, point) => {
    expect(parseWktPoint(text)).toEqual(point)
  })
})

describe("views", () => {
  it("caps the zoom of a single fitted point", () => {
    const view = fitBounds([{ lat: 1, lon: 1 }], 400, 300, {
      limits: { max: 10 },
    })
    expect(view.zoom).toBe(6)
  })

  it("zooms around the pointer and keeps the point under it", () => {
    const view = worldView(512, 512)
    const zoomed = zoomAround(view, view.zoom + 1, 256, 256, 512, 512)
    expect(zoomed.zoom).toBe(view.zoom + 1)
    expect(zoomed.center).toEqual(view.center)
  })
})

describe("tiles", () => {
  it("drops to a lower level when a level would need too many tiles", () => {
    const tiles = visibleTiles(
      { center: { x: 0.5, y: 0.5 }, zoom: 10 },
      20_000,
      20_000
    )
    expect(tiles.length).toBeGreaterThan(0)
    expect(tiles[0]?.z).toBeLessThan(10)
  })

  it("draws no tiles when even the lowest level needs too many", () => {
    expect(
      visibleTiles({ center: { x: 0.5, y: 0.5 }, zoom: 10 }, 20_000, 20_000, {
        minLevel: 10,
      })
    ).toEqual([])
  })
})
