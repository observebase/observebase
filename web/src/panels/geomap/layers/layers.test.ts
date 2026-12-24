import { describe, expect, it } from "vitest"

import { dayNightModel } from "./day-night"
import { heatmapModel } from "./heatmap"
import { idText, networkModel, truncatedEdgesText } from "./network"
import { photosModel, truncatedPhotosText } from "./photos"
import { routeModel, type RouteRow } from "./route"

const tip = { label: "", details: [], state: null, color: "" }

describe("network layer", () => {
  it.each<[unknown, string | null]>([
    ["a", "a"],
    ["", null],
    [7, "7"],
    [null, null],
  ])("reads the id %j as %j", (value, id) => {
    expect(idText(value)).toBe(id)
  })

  it("connects located nodes, counts the rest and stops at a thousand edges", () => {
    const nodes = [
      { id: "a", lat: 0, lon: 0 },
      { id: "a", lat: 9, lon: 9 },
      { id: "b", lat: 1, lon: 1 },
    ]
    const rows = [
      { frameIndex: 0, row: 0, source: "a", target: "z" },
      { frameIndex: 0, row: 1, source: "", target: "b" },
      ...Array.from({ length: 1001 }, (_, row) => ({
        frameIndex: 1,
        row,
        source: "a",
        target: "b",
      })),
    ]
    const model = networkModel(nodes, rows, { lineWidth: 3 }, "red", "blue")
    expect(model).toMatchObject({
      unlocated: 2,
      truncated: 1,
      color: "red",
      edgeColor: "blue",
      lineWidth: 3,
      arrow: "none",
    })
    expect(model.edges).toHaveLength(1000)
    expect(networkModel([], [], {}, undefined)).toMatchObject({
      color: null,
      edgeColor: null,
      lineWidth: 1,
    })
    expect(truncatedEdgesText(2)).toBe(
      "2 more connections were left off the map."
    )
  })
})

describe("photos layer", () => {
  const row = (row: number, url: unknown) => ({
    frameIndex: 0,
    row,
    lat: 1,
    lon: 1,
    url,
    tip,
  })

  it("keeps https photos up to two hundred", () => {
    const rows = [
      row(0, 3),
      row(1, "http://x/a.png"),
      ...Array.from({ length: 201 }, (_, i) => row(i + 2, " https://x/a.png")),
    ]
    const model = photosModel(rows, {}, "https://app.example")
    expect(model.photos).toHaveLength(200)
    expect(model).toMatchObject({
      truncated: 1,
      shape: "square",
      border: 2,
      borderColor: null,
      radius: 18,
      crop: false,
      shadow: false,
    })
    expect(truncatedPhotosText(1)).toBe("1 more photos were left off the map.")
  })

  it("reads the shape, border, radius, crop and shadow", () => {
    expect(
      photosModel(
        [],
        { shape: "circle", border: 0, radius: 4, crop: true, shadow: true },
        undefined,
        "red"
      )
    ).toMatchObject({
      shape: "circle",
      border: 0,
      borderColor: "red",
      radius: 4,
      crop: true,
      shadow: true,
    })
    expect(photosModel([], { border: -1, radius: 0 })).toMatchObject({
      border: 2,
      radius: 18,
    })
  })
})

describe("heatmap layer", () => {
  const rows = [
    { frameIndex: 0, row: 0, lat: 0, lon: 0, weight: 4 },
    { frameIndex: 0, row: 1, lat: 0, lon: 0, weight: -1 },
    { frameIndex: 0, row: 2, lat: 0, lon: 0, weight: 2 },
  ]

  it("scales weights between the layer's bounds", () => {
    const model = heatmapModel(
      rows,
      { weightMin: 0.2, weightMax: 0.6, radius: 4, blur: 2 },
      true
    )
    expect(model.points.map((p) => p.weight)).toEqual([0.6, 0.2, 0.4])
    expect([model.radius, model.blur]).toEqual([4, 2])
  })

  it("weighs every point the same when unweighted or when no weight is positive", () => {
    expect(
      heatmapModel(rows, { weight: 0.5 }, false).points.map((p) => p.weight)
    ).toEqual([0.5, 0.5, 0.5])
    expect(
      heatmapModel(
        [{ ...rows[1], frameIndex: 0, row: 0, lat: 0, lon: 0, weight: 0 }],
        {},
        true
      ).points[0]?.weight
    ).toBe(0)
  })
})

describe("route layer", () => {
  const row = (
    frameIndex: number,
    index: number,
    time: number | null
  ): RouteRow => ({
    frameIndex,
    row: index,
    lat: index,
    lon: index,
    time,
    tip,
  })

  it("orders each frame's points by time, keeping ties in row order", () => {
    const model = routeModel(
      [
        row(0, 0, 30),
        row(0, 1, 10),
        row(0, 2, 10),
        row(1, 0, null),
        row(1, 1, 5),
      ],
      { lineWidth: 4, arrow: "both" },
      "red"
    )
    expect(model.lines.map((line) => line.points.map((p) => p.row))).toEqual([
      [1, 2, 0],
      [0, 1],
    ])
    expect(model).toMatchObject({ lineWidth: 4, arrow: "both" })
    expect(model.lines[0]?.color).toBe("red")
  })

  it("colors each line by its frame without a fixed color", () => {
    const model = routeModel([row(0, 0, 1)], { arrow: "sideways" }, undefined)
    expect(model.lines[0]?.color).toBe("var(--series-1)")
    expect(model).toMatchObject({ lineWidth: 2, arrow: "none" })
  })
})

describe("day and night layer", () => {
  it.each([
    ["a northern summer", Date.UTC(2026, 5, 21, 12)],
    ["a southern summer", Date.UTC(2026, 11, 21, 12)],
  ])("closes the night shape in %s", (_, at) => {
    const model = dayNightModel(new Date(at), {}, undefined)
    expect(model.path).toMatch(/^M.*Z$/)
    expect(model).toMatchObject({ sun: null, color: null })
  })

  it("places the sun when asked", () => {
    const model = dayNightModel(
      new Date(Date.UTC(2026, 2, 20, 12)),
      { showSun: true },
      "navy"
    )
    expect(model.sun?.x).toBeCloseTo(0.5, 1)
    expect(model.color).toBe("navy")
  })
})
