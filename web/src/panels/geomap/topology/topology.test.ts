import { describe, expect, it } from "vitest"

import { feature, isTopology, mesh, type Topology } from "./topology"

const squares: Topology = {
  type: "Topology",
  transform: { scale: [2, 3], translate: [10, 20] },
  arcs: [
    [
      [1, 0],
      [0, 1],
    ],
    [
      [1, 1],
      [-1, 0],
      [0, -1],
      [1, 0],
    ],
    [
      [1, 0],
      [1, 0],
      [0, 1],
      [-1, 0],
    ],
  ],
  objects: {
    squares: {
      type: "GeometryCollection",
      geometries: [
        {
          type: "Polygon",
          id: "west",
          properties: { name: "West" },
          arcs: [[0, 1]],
        },
        { type: "MultiPolygon", arcs: [[[2, ~0]]] },
      ],
    },
  },
}

const west = [
  [12, 20],
  [12, 23],
  [10, 23],
  [10, 20],
  [12, 20],
]
const east = [
  [12, 20],
  [14, 20],
  [14, 23],
  [12, 23],
  [12, 20],
]

describe("feature", () => {
  it("decodes delta arcs, reversing the ones a ring walks backwards", () => {
    expect(feature(squares, "squares")).toStrictEqual({
      type: "FeatureCollection",
      features: [
        {
          type: "Feature",
          id: "west",
          properties: { name: "West" },
          geometry: { type: "Polygon", coordinates: [west] },
        },
        {
          type: "Feature",
          properties: {},
          geometry: { type: "MultiPolygon", coordinates: [[east]] },
        },
      ],
    })
  })

  it("refuses an object the topology does not hold", () => {
    expect(() => feature(squares, "circles")).toThrow("no object circles")
  })
})

describe("mesh", () => {
  it("draws a shared edge once and joins arcs that meet end to start", () => {
    expect(mesh(squares, "squares")).toStrictEqual({
      type: "MultiLineString",
      coordinates: [[...west, ...east.slice(1, 4)]],
    })
  })

  it("joins an arc onto the start of a line and keeps empty arcs", () => {
    const lines: Topology = {
      type: "Topology",
      transform: { scale: [1, 1], translate: [0, 0] },
      arcs: [
        [
          [1, 0],
          [1, 0],
        ],
        [
          [0, 0],
          [1, 0],
        ],
        [
          [2, 0],
          [0, 0],
        ],
      ],
      objects: {
        lines: {
          type: "GeometryCollection",
          geometries: [{ type: "Polygon", arcs: [[0, 1, 2]] }],
        },
      },
    }
    expect(mesh(lines, "lines").coordinates).toStrictEqual([
      [
        [0, 0],
        [1, 0],
        [2, 0],
        [2, 0],
      ],
    ])
  })
})

describe("isTopology", () => {
  it("accepts a quantized topology only", () => {
    expect(isTopology(squares)).toBe(true)
    expect(isTopology({ type: "Topology", objects: {}, arcs: [] })).toBe(false)
    expect(isTopology({ type: "FeatureCollection" })).toBe(false)
  })
})
