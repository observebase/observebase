import { afterEach, describe, expect, it, vi } from "vitest"

import { ApiError } from "@/api/errors"

import {
  fetchGeojson,
  geojsonModel,
  parseGeojson,
  remoteGeojson,
  retryGeojson,
  type Feature,
} from "./geojson"

const paint = (color: unknown) => `paint(${String(color)})`

function feature(
  geometry: Feature["geometry"],
  properties: Record<string, unknown> = {}
): Feature {
  return { properties, geometry }
}

describe("parsing GeoJSON", () => {
  it("reads every geometry type from collections and features", () => {
    const features = parseGeojson({
      type: "FeatureCollection",
      features: [
        {
          type: "Feature",
          id: 7,
          properties: { name: "a" },
          geometry: { type: "Point", coordinates: [1, 2] },
        },
        {
          type: "Feature",
          id: { no: 1 },
          properties: null,
          geometry: { type: "MultiPoint", coordinates: [[1, 2], "x"] },
        },
        {
          type: "LineString",
          coordinates: [
            [1, 2],
            [3, 4],
          ],
        },
        { type: "MultiLineString", coordinates: [[[1, 2]], [[3, 4]]] },
        {
          type: "Polygon",
          coordinates: [
            [
              [0, 0],
              [1, 0],
              [1, 1],
            ],
          ],
        },
        {
          type: "MultiPolygon",
          coordinates: [
            [
              [
                [0, 0],
                [1, 0],
                [1, 1],
              ],
            ],
          ],
        },
        {
          type: "Feature",
          id: "g",
          properties: { kind: "pair" },
          geometry: {
            type: "GeometryCollection",
            geometries: [
              { type: "Point", coordinates: [5, 6] },
              { type: "Point", coordinates: [7, 8] },
            ],
          },
        },
      ],
    })
    expect(features.map((f) => f.geometry.type)).toEqual([
      "Point",
      "MultiPoint",
      "LineString",
      "MultiLineString",
      "Polygon",
      "MultiPolygon",
      "Point",
      "Point",
    ])
    expect(features[0]?.id).toBe(7)
    expect(features[1]).not.toHaveProperty("id")
    expect(features[1]?.properties).toEqual({})
    expect(features.at(-1)).toMatchObject({
      id: "g",
      properties: { kind: "pair" },
    })
  })

  it.each<[string, unknown]>([
    ["a value that is not an object", "x"],
    ["a collection without features", { type: "FeatureCollection" }],
    [
      "a geometry collection without geometries",
      { type: "GeometryCollection" },
    ],
    ["a point without a position", { type: "Point", coordinates: ["a", 1] }],
    ["a line that is not a list", { type: "LineString", coordinates: 3 }],
    [
      "a polygon whose ring is not a list",
      { type: "Polygon", coordinates: [3] },
    ],
    [
      "a multi polygon that is not a list",
      { type: "MultiPolygon", coordinates: 3 },
    ],
    ["an unknown geometry type", { type: "Circle", coordinates: [1, 2] }],
    ["a value without a type", { coordinates: [1, 2] }],
    [
      "geometry nested deeper than four collections",
      {
        type: "GeometryCollection",
        geometries: [
          {
            type: "GeometryCollection",
            geometries: [
              {
                type: "GeometryCollection",
                geometries: [
                  {
                    type: "GeometryCollection",
                    geometries: [
                      {
                        type: "GeometryCollection",
                        geometries: [{ type: "Point", coordinates: [1, 2] }],
                      },
                    ],
                  },
                ],
              },
            ],
          },
        ],
      },
    ],
  ])("reads nothing from %s", (_, raw) => {
    expect(parseGeojson(raw)).toEqual([])
  })
})

describe("drawing GeoJSON", () => {
  it("draws points, lines and rings and fits their corners", () => {
    const model = geojsonModel(
      [
        feature({ type: "Point", coordinates: [10, 10] }),
        feature({ type: "MultiPoint", coordinates: [[20, 20]] }),
        feature({
          type: "LineString",
          coordinates: [
            [0, 0],
            [5, 5],
          ],
        }),
        feature({
          type: "MultiLineString",
          coordinates: [
            [
              [0, 0],
              [1, 1],
            ],
          ],
        }),
        feature({
          type: "Polygon",
          coordinates: [
            [
              [0, 0],
              [1, 0],
              [1, 1],
            ],
          ],
        }),
        feature({
          type: "MultiPolygon",
          coordinates: [
            [
              [
                [0, 0],
                [1, 0],
                [1, 1],
              ],
            ],
          ],
        }),
        feature({ type: "LineString", coordinates: [] }),
      ],
      {},
      paint
    )
    expect(model.features).toHaveLength(6)
    expect(model.features[0]?.dots).toHaveLength(1)
    expect(model.features[2]?.path).toMatch(/^M[\d.-]+ [\d.-]+L/)
    expect(model.features[4]?.path).toMatch(/Z$/)
    expect(model.corners).toEqual([
      { lon: 0, lat: 0 },
      { lon: 20, lat: 20 },
    ])
  })

  it("has no corners when nothing is drawn", () => {
    expect(geojsonModel([], {}, paint)).toEqual({
      features: [],
      corners: [],
      tooLarge: false,
    })
  })

  it("breaks a line that crosses the antimeridian", () => {
    const model = geojsonModel(
      [
        feature({
          type: "LineString",
          coordinates: [
            [170, 0],
            [-170, 0],
          ],
        }),
      ],
      {},
      paint
    )
    expect(model.features[0]?.path.match(/M/g)).toHaveLength(2)
  })

  it("draws a ring that crosses the antimeridian twice", () => {
    const model = geojsonModel(
      [
        feature({
          type: "Polygon",
          coordinates: [
            [
              [170, 0],
              [-170, 0],
              [-170, 10],
              [170, 10],
            ],
          ],
        }),
        feature({
          type: "Polygon",
          coordinates: [
            [
              [-170, 0],
              [170, 0],
              [170, 10],
              [-170, 10],
            ],
          ],
        }),
      ],
      {},
      paint
    )
    for (const drawn of model.features) {
      expect(drawn.path.match(/Z/g)).toHaveLength(2)
    }
    expect(model.corners[0]?.lon).toBe(-180)
  })

  it("refuses more than five thousand features", () => {
    const many = Array.from({ length: 5_001 }, () =>
      feature({ type: "Point", coordinates: [0, 0] })
    )
    expect(geojsonModel(many, {}, paint).tooLarge).toBe(true)
  })

  it("refuses more than two hundred thousand coordinates", () => {
    const line = Array.from({ length: 200_001 }, (): [number, number] => [0, 0])
    expect(
      geojsonModel(
        [feature({ type: "LineString", coordinates: line })],
        {},
        paint
      ).tooLarge
    ).toBe(true)
  })

  it.each<[string, Record<string, unknown>, Record<string, unknown>, boolean]>([
    [
      "matches equal text",
      { property: "kind", operation: "eq", value: "a" },
      { kind: "a" },
      true,
    ],
    [
      "matches equal numbers written as text",
      { property: "n", operation: "eq", value: 2 },
      { n: "2" },
      true,
    ],
    [
      "refuses text that is not a number",
      { property: "n", operation: "eq", value: 2 },
      { n: "x" },
      false,
    ],
    [
      "refuses an empty string as a number",
      { property: "n", operation: "eq", value: 0 },
      { n: " " },
      false,
    ],
    [
      "refuses a value that is not a scalar",
      { property: "kind", operation: "eq", value: "a" },
      { kind: ["a"] },
      false,
    ],
    [
      "matches unequal values",
      { property: "kind", operation: "neq", value: "a" },
      { kind: "b" },
      true,
    ],
    [
      "matches less than",
      { property: "n", operation: "lt", value: 3 },
      { n: 2 },
      true,
    ],
    [
      "matches at most",
      { property: "n", operation: "lte", value: 2 },
      { n: 2 },
      true,
    ],
    [
      "matches more than",
      { property: "n", operation: "gt", value: 1 },
      { n: 2 },
      true,
    ],
    [
      "matches at least",
      { property: "n", operation: "gte", value: 2 },
      { n: 2 },
      true,
    ],
    [
      "refuses an unknown operation",
      { property: "n", operation: "near", value: 2 },
      { n: 2 },
      false,
    ],
    [
      "refuses a compared value that is not a number",
      { property: "n", operation: "lt", value: 3 },
      { n: Infinity },
      false,
    ],
  ])("a rule %s", (_, rule, properties, matched) => {
    const model = geojsonModel(
      [feature({ type: "Point", coordinates: [0, 0] }, properties)],
      { rules: [{ ...rule, color: "red" }, { property: "x" }, "rule"] },
      paint
    )
    expect(model.features[0]?.style.fill).toBe(matched ? "paint(red)" : null)
  })

  it("styles a matched feature with its rule color and opacity", () => {
    const model = geojsonModel(
      [feature({ type: "Point", coordinates: [0, 0] }, { kind: "a" })],
      {
        rules: [
          {
            property: "kind",
            operation: "eq",
            value: "a",
            color: "red",
            opacity: 0.2,
          },
        ],
      },
      paint
    )
    expect(model.features[0]?.style).toEqual({
      fill: "paint(red)",
      fillOpacity: 0.2,
      stroke: "paint(red)",
      strokeOpacity: 1,
    })
  })

  it("fills a colored feature at the default opacity and skips an empty ring", () => {
    const model = geojsonModel(
      [
        feature({ type: "Point", coordinates: [0, 0] }, { kind: "a" }),
        feature({ type: "Polygon", coordinates: [[]] }),
      ],
      {
        rules: [
          { property: "kind", operation: "eq", value: "a", color: "red" },
        ],
      },
      paint
    )
    expect(model.features).toHaveLength(1)
    expect(model.features[0]?.style.fillOpacity).toBeGreaterThan(0)
  })

  it("outlines a feature no rule colors, with the rule opacity", () => {
    const model = geojsonModel(
      [feature({ type: "Point", coordinates: [0, 0] }, { kind: "a" })],
      {
        rules: [
          { property: "kind", operation: "eq", value: "a", opacity: 0.4 },
        ],
      },
      paint
    )
    expect(model.features[0]?.style).toMatchObject({
      fill: null,
      strokeOpacity: 0.4,
    })
  })

  it("names a feature by its name property and lists its details", () => {
    const long = "x".repeat(130)
    const model = geojsonModel(
      [
        feature(
          { type: "Point", coordinates: [0, 0] },
          { Name: "Paris", long, list: [1] }
        ),
        feature(
          { type: "Point", coordinates: [0, 0] },
          { name: "", n: undefined }
        ),
      ],
      {},
      paint
    )
    expect(model.features[0]?.tip.label).toBe("Paris")
    expect(model.features[0]?.tip.details).toEqual([
      { name: "Name", text: "Paris" },
      { name: "long", text: `${"x".repeat(120)}...` },
      { name: "list", text: "[1]" },
    ])
    expect(model.features[1]?.tip.label).toBe("Feature 2")
    expect(model.features[1]?.tip.details[1]).toEqual({
      name: "n",
      text: "undefined",
    })
  })
})

describe("loading GeoJSON", () => {
  afterEach(() => {
    vi.unstubAllGlobals()
  })

  it.each<[number, unknown, boolean]>([
    [0, new Error("network"), true],
    [2, new Error("network"), false],
    [0, new ApiError(404, "not_found", "gone"), false],
    [0, new ApiError(500, "internal", "broke"), true],
  ])("retries after %d failures of %s: %s", (count, error, retry) => {
    expect(retryGeojson(count, error)).toBe(retry)
  })

  it("refuses a URL that is not remote https", async () => {
    await expect(
      fetchGeojson("http://x/a.json", new AbortController().signal)
    ).rejects.toMatchObject({ code: "invalid_asset_url" })
  })

  it("parses the body of a GeoJSON answer through the asset route", async () => {
    const fetch = vi.fn(() =>
      Promise.resolve(
        new Response(JSON.stringify({ type: "Point", coordinates: [1, 2] }), {
          status: 200,
        })
      )
    )
    vi.stubGlobal("fetch", fetch)
    const features = await fetchGeojson(
      "https://maps.example/a.json",
      new AbortController().signal
    )
    expect(features).toHaveLength(1)
    expect(String(fetch.mock.calls[0]?.[0 as never])).toContain(
      "/api/v1/assets/"
    )
  })

  it("turns a failed answer into an API error", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(() => Promise.resolve(new Response("not json", { status: 502 })))
    )
    await expect(
      fetchGeojson("https://maps.example/a.json", new AbortController().signal)
    ).rejects.toBeInstanceOf(ApiError)
  })

  it.each<
    [
      string,
      Parameters<typeof remoteGeojson>[0],
      ReturnType<typeof remoteGeojson>,
    ]
  >([
    [
      "is ready with data",
      { status: "success", data: [], error: null },
      { state: "ready", features: [] },
    ],
    [
      "loads while pending",
      { status: "pending", data: undefined, error: null },
      { state: "loading" },
    ],
    [
      "is blocked by the outbound domain list",
      {
        status: "error",
        data: undefined,
        error: new ApiError(403, "outbound_domain_not_allowed", "no"),
      },
      { state: "blocked", host: "maps.example" },
    ],
    [
      "fails on another error",
      {
        status: "error",
        data: undefined,
        error: new ApiError(502, "bad_gateway", "no"),
      },
      { state: "failed" },
    ],
    [
      "fails on a plain error",
      { status: "error", data: undefined, error: new Error("x") },
      { state: "failed" },
    ],
  ])("a remote layer %s", (_, query, state) => {
    expect(remoteGeojson(query, "https://maps.example/a.json")).toEqual(state)
  })
})
