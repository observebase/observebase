import { describe, expect, it } from "vitest"

import type { WireFrame } from "@/dashboards/queries"
import type { DataPanel } from "@/spec"
import { dataPanel, frame, num, str, t0, time } from "@/test/panel-frames"

import { createFieldResolver } from "../field-config"
import { must } from "../must"
import { prepareFrames } from "../transforms"
import {
  fitChoice,
  fitPoints,
  geoModel,
  initialView,
  labelPlacement,
  layerNeeds,
  skippedText,
  symbolOffset,
  symbolPath,
  truncatedText,
  viewOptions,
  viewTuning,
  type GeoContext,
  type GeoModel,
  type MarkersLayerModel,
} from "./geo-model"

function modelOf(
  wire: WireFrame[],
  display: Record<string, unknown>,
  context: GeoContext = {},
  extra: Partial<DataPanel> = {}
): GeoModel {
  const panel = dataPanel("geomap", { display, ...extra })
  return geoModel(
    prepareFrames(panel, wire),
    createFieldResolver(panel),
    display,
    "light",
    context
  )
}

function markersOf(model: GeoModel): MarkersLayerModel {
  const layer = model.layers.find((l) => l.kind === "markers")
  if (layer?.kind !== "markers") throw new Error("expected a markers layer")
  return layer
}

const places = frame([
  num("lat", [10, 20, 30]),
  num("lon", [10, 20, 30]),
  num("load", [1, 5, 9]),
])

describe("map texts", () => {
  it.each([
    [1, "1 row had no location."],
    [3, "3 rows had no location."],
  ])("counts %d skipped rows", (count, text) => {
    expect(skippedText(count)).toBe(text)
  })

  it("counts rows left off the map", () => {
    expect(truncatedText(4)).toBe("4 more rows were left off the map.")
  })
})

describe("locating rows", () => {
  it.each<[string, Record<string, unknown>, WireFrame, number, number]>([
    [
      "reads coordinates written as text",
      {},
      frame([str("lat", ["10", " ", "x"]), str("lon", ["20", "1", "1"])]),
      1,
      2,
    ],
    [
      "skips coordinates off the globe",
      {},
      frame([num("lat", [95, 10]), num("lon", [10, 190])]),
      0,
      2,
    ],
    [
      "prefers a named geohash over coordinates",
      { geohashField: "gh" },
      frame([
        str("gh", ["u4pruyd", null]),
        num("lat", [1, 1]),
        num("lon", [1, 1]),
      ]),
      1,
      1,
    ],
    [
      "falls back to coordinates when a named geohash is missing",
      { geohashField: "missing" },
      frame([num("lat", [1]), num("lon", [1])]),
      1,
      0,
    ],
    [
      "falls back to a geohash field without coordinates",
      {},
      frame([str("geohash", ["u4pruyd"])]),
      1,
      0,
    ],
    [
      "reads named coordinates",
      { location: "coords", latField: "y", lonField: "x" },
      frame([num("y", [1]), num("x", [2]), num("lat", [99])]),
      1,
      0,
    ],
    [
      "reads a geohash when asked",
      { location: "geohash" },
      frame([str("geohash", ["u4pruyd"]), num("lat", [1]), num("lon", [1])]),
      1,
      0,
    ],
    [
      "reads well-known text points",
      { location: "wkt" },
      frame([str("geometry", ["POINT (10 20)", "LINESTRING (1 2, 3 4)"])]),
      1,
      1,
    ],
  ])("%s", (_, display, wire, markers, skipped) => {
    const model = modelOf([wire], display)
    expect(model.markers).toHaveLength(markers)
    expect(model.skipped).toBe(skipped)
  })

  it("looks places up in a loaded gazetteer and labels markers by place", () => {
    const gazetteers = {
      countries: {
        find: (value: unknown) => (value === "FR" ? { lat: 46, lon: 2 } : null),
      },
    }
    const model = modelOf(
      [frame([str("country", ["FR", "XX"]), num("v", [1, 2])])],
      { location: "lookup" },
      { gazetteers }
    )
    expect(model.markers.map((m) => m.label)).toEqual(["FR"])
    expect(model.skipped).toBe(1)
  })

  it("waits for a gazetteer that is still loading", () => {
    const model = modelOf([frame([str("country", ["FR"])])], {
      location: "lookup",
    })
    expect(model).toMatchObject({ markers: [], reason: null })
  })

  it("notes that airports cannot be looked up", () => {
    const model = modelOf([frame([str("code", ["SFO"])])], {
      layers: [{ type: "markers", location: "lookup", gazetteer: "airports" }],
    })
    expect(model.notes).toEqual(["Airport lookup is not available."])
  })

  it("needs a well-known text field", () => {
    expect(
      modelOf([frame([num("v", [1])])], {
        layers: [{ type: "markers", location: "wkt" }],
      }).reason
    ).toMatch(/needs latitude/)
  })

  it("needs a text field to look up", () => {
    expect(
      modelOf([frame([num("v", [1])])], { location: "lookup" }).reason
    ).toMatch(/needs latitude and longitude/)
  })
})

describe("markers", () => {
  it("names time and value details of each marker", () => {
    const model = modelOf(
      [
        frame([
          num("lat", [1]),
          num("lon", [2]),
          time([t0], "at"),
          num("v", [3]),
        ]),
      ],
      {},
      { zone: "UTC" }
    )
    expect(model.markers[0]?.details).toEqual([
      { name: "at", text: "2026-11-21 10:00:00" },
      { name: "v", text: "3" },
    ])
    expect(model.markers[0]?.label).toBe("1.000, 2.000")
  })

  it("leaves hidden fields out of the details", () => {
    const model = modelOf(
      [frame([num("lat", [1]), num("lon", [2]), num("v", [3]), num("w", [4])])],
      {},
      {},
      { overrides: [{ match: { field: "w" }, hidden: true }] }
    )
    expect(model.markers[0]?.details.map((d) => d.name)).toEqual(["v"])
  })

  it.each<[string, Record<string, unknown>, unknown[], (string | number)[]]>([
    [
      "reads symbols from icon paths and names",
      { symbolField: "icon" },
      ["img/icons/marker/star.svg", "square", 3],
      ["star", "square", "circle"],
    ],
    [
      "clamps rotations",
      { rotationField: "icon", rotationMode: "clamp" },
      [400, -400, "x"],
      [360, -360, 0],
    ],
    [
      "keeps rotations unclamped",
      { rotationField: "icon" },
      [400, -400, 10],
      [400, -400, 10],
    ],
  ])("%s", (_, layer, values, expected) => {
    const model = modelOf(
      [
        {
          ref: "A",
          fields: [
            { name: "lat", type: "number", values: [1, 2, 3] },
            { name: "lon", type: "number", values: [1, 2, 3] },
            { name: "icon", type: "other", values },
          ],
        },
      ],
      { layers: [{ type: "markers", ...layer }] }
    )
    const key = "symbolField" in layer ? "symbol" : "rotation"
    expect(
      [...model.markers].sort((a, b) => a.row - b.row).map((m) => m[key])
    ).toEqual(expected)
  })

  it("draws a fixed color with a legend of the layer name", () => {
    const model = modelOf([places], {
      layers: [
        {
          type: "markers",
          name: "Sites",
          color: "#ff0000",
          showLegend: true,
          opacity: 2,
        },
      ],
    })
    const layer = markersOf(model)
    expect(layer.opacity).toBe(1)
    expect(layer.legend).toEqual({
      name: "Sites",
      entries: [{ color: "#ff0000", text: "Sites" }],
    })
  })

  it("lists threshold steps in the legend of a threshold-colored layer", () => {
    const model = modelOf(
      [places],
      { layers: [{ type: "markers", showLegend: true, colorField: "load" }] },
      {},
      { thresholds: [{ color: "green" }, { value: 5, color: "red" }] }
    )
    expect(markersOf(model).legend?.entries.map((e) => e.text)).toEqual([
      "Base",
      "5",
    ])
    expect(model.markers.find((m) => m.row === 2)?.state).toEqual({
      level: expect.any(String) as string,
      word: expect.any(String) as string,
    })
  })

  it.each<[string, WireFrame, string[]]>([
    ["lists the lowest and highest color", places, ["1", "9"]],
    [
      "lists one color when every value is equal",
      frame([num("lat", [1, 2]), num("lon", [1, 2]), num("load", [4, 4])]),
      ["4"],
    ],
    [
      "lists the layer name when no value is a number",
      frame([num("lat", [1]), num("lon", [1]), num("load", [null])]),
      ["markers"],
    ],
  ])("%s on a scheme-colored layer", (_, wire, texts) => {
    const model = modelOf(
      [wire],
      { layers: [{ type: "markers", name: "markers", showLegend: true }] },
      {},
      { colorMode: "scheme", colorScheme: "blues" }
    )
    expect(markersOf(model).legend?.entries.map((e) => e.text)).toEqual(texts)
  })

  it("keeps only the frames of the layer's query", () => {
    const model = modelOf(
      [
        frame([num("lat", [1]), num("lon", [1])], { ref: "A" }),
        frame([num("lat", [2]), num("lon", [2])], { ref: "B" }),
      ],
      { layers: [{ type: "markers", query: "B" }] }
    )
    expect(model.markers.map((m) => m.lat)).toEqual([2])
  })

  it("stops at ten thousand markers across layers", () => {
    const many = Array.from({ length: 10_001 }, (_, i) => (i % 90) - 45)
    const model = modelOf([frame([num("lat", many), num("lon", many)])], {})
    expect(model.markers).toHaveLength(10_000)
    expect(model.truncated).toBe(1)
  })
})

describe("other layers", () => {
  const route = frame([
    { name: "Time", type: "time", values: [t0, null] },
    num("lat", [1, 2]),
    num("lon", [1, 2]),
    str("weight", ["2", "x"]),
  ])

  it("weighs heatmap points by their weight field", () => {
    const model = modelOf([route], {
      layers: [{ type: "heatmap", weightField: "weight" }],
    })
    const layer = must(model.layers[0])
    expect(layer.kind).toBe("heatmap")
    if (layer.kind === "heatmap") {
      expect(layer.points.map((p) => p.weight)).toEqual([1, 0])
    }
  })

  it("draws a route through its points with their times", () => {
    const model = modelOf([route], {
      layers: [{ type: "route", color: "blue" }],
    })
    const layer = must(model.layers[0])
    expect(layer.kind).toBe("route")
  })

  it.each<[string, Record<string, unknown>, string[]]>([
    ["needs an image field", {}, ["Layer photos needs an image field."]],
    ["draws photos from an image field", { imageField: "img" }, []],
  ])("a photos layer %s", (_, layer, notes) => {
    const model = modelOf(
      [
        frame([
          num("lat", [1]),
          num("lon", [1]),
          str("img", ["https://x/a.png"]),
        ]),
      ],
      { layers: [{ type: "photos", ...layer }] }
    )
    expect(model.notes).toEqual(notes)
  })

  it("draws a network between located nodes", () => {
    const model = modelOf(
      [
        frame([
          str("id", ["a", "b", null]),
          num("lat", [1, 2, 3]),
          num("lon", [1, 2, 3]),
        ]),
        frame([str("source", ["a", "a"]), str("target", ["b", "z"])]),
      ],
      { layers: [{ type: "network", query: "A" }] }
    )
    expect(model.layers.map((l) => l.kind)).toEqual(["network", "markers"])
    expect(model.skipped).toBe(1)
  })

  it.each<[string, Record<string, unknown>, GeoContext, Partial<GeoModel>]>([
    [
      "needs an https URL",
      { url: "http://x/a.json" },
      {},
      { notes: ["Layer geojson needs an https URL."] },
    ],
    [
      "reports a blocked host",
      { url: "https://x/a.json" },
      { remote: { "https://x/a.json": { state: "blocked", host: "x" } } },
      { blocked: ["x"] },
    ],
    [
      "reports a failed load",
      { url: "https://x/a.json" },
      { remote: { "https://x/a.json": { state: "failed" } } },
      { notes: ["Could not load the GeoJSON of layer geojson."] },
    ],
    [
      "waits for a load",
      { url: "https://x/a.json" },
      {},
      { notes: [], blocked: [] },
    ],
    [
      "draws loaded features",
      { url: "https://x/a.json" },
      {
        remote: {
          "https://x/a.json": {
            state: "ready",
            features: [
              {
                properties: {},
                geometry: { type: "Point", coordinates: [1, 2] },
              },
            ],
          },
        },
      },
      { notes: [] },
    ],
    ["draws a bundled source", { source: "usa-states" }, {}, { notes: [] }],
    [
      "needs a URL or a bundled source",
      {},
      {},
      { notes: ["Layer geojson needs a URL or a bundled source."] },
    ],
  ])("a geojson layer %s", (_, layer, context, expected) => {
    const model = modelOf(
      [],
      { layers: [{ type: "geojson", ...layer }] },
      context
    )
    expect(model).toMatchObject({ reason: null, ...expected })
  })

  it("draws night at the start of the range or now", () => {
    const at = modelOf(
      [],
      { layers: [{ type: "dayNight", nightAt: "from" }] },
      { from: t0 }
    )
    const now = modelOf([], { layers: [{ type: "dayNight" }] })
    expect(at.layers[0]?.kind).toBe("dayNight")
    expect(now.layers[0]?.kind).toBe("dayNight")
  })

  it("notes a layer type it does not know and skips layers that are not objects", () => {
    expect(modelOf([], { layers: [{ name: "x" }, 3, null] }).notes).toEqual([
      "Layer x is not a layer this map knows.",
    ])
  })

  it("explains a map with no location when no layer stands alone", () => {
    expect(modelOf([frame([num("v", [1])])], {})).toMatchObject({
      layers: [],
      reason: expect.stringMatching(/needs latitude/) as string,
    })
  })

  it("draws an unlocated map that has a standalone layer", () => {
    const model = modelOf([frame([num("v", [1])])], {
      layers: [{ type: "markers" }, { type: "dayNight" }],
    })
    expect(model.reason).toBeNull()
  })
})

describe("layer needs", () => {
  it("lists the atlases and URLs the layers load", () => {
    expect(
      layerNeeds({
        layers: [
          { type: "geojson", url: "https://x/a.json" },
          { type: "geojson", url: "http://x/a.json" },
          { type: "geojson", source: "countries" },
          { type: "geojson", source: "other" },
          { type: "markers", location: "lookup", gazetteer: "usa-states" },
          { type: "markers", location: "lookup", gazetteer: "airports" },
        ],
      })
    ).toEqual({
      atlases: ["countries", "usa-states"],
      urls: ["https://x/a.json"],
    })
  })
})

describe("fit points", () => {
  const model = modelOf(
    [
      frame([num("lat", [1, 2]), num("lon", [1, 2])]),
      frame([num("lat", [3]), num("lon", [3])]),
    ],
    {
      layers: [
        { type: "markers", name: "a" },
        { type: "dayNight", name: "night" },
        { type: "heatmap", name: "b" },
      ],
    }
  )

  it("fits every layer that has points", () => {
    expect(fitPoints(model, { lastOnly: false })).toHaveLength(6)
  })

  it("fits only the named layer and its last rows", () => {
    expect(
      fitPoints(model, { layer: "b", lastOnly: true }).map((p) => p.lat)
    ).toEqual([2, 3])
  })
})

describe("symbol paths", () => {
  it.each(["square", "triangle", "star", "cross", "x", "circle"] as const)(
    "draws a closed %s",
    (symbol) => {
      expect(symbolPath(symbol, 4)).toMatch(/^M.*Z$/)
    }
  )
})

describe("labels and symbols", () => {
  it.each<
    [Parameters<typeof labelPlacement>[0], ReturnType<typeof labelPlacement>]
  >([
    [
      { align: "left", baseline: "below", offsetX: 2, offsetY: 1 },
      { dx: 2, dy: 18, anchor: "start", baseline: "auto" },
    ],
    [
      { align: "right", baseline: "top", offsetX: 0, offsetY: 0 },
      { dx: 0, dy: 0, anchor: "end", baseline: "hanging" },
    ],
  ])("places a label %j", (look, placement) => {
    expect(labelPlacement(look, 5, 12)).toEqual(placement)
  })

  it("offsets a symbol to its corner", () => {
    expect(symbolOffset({ horizontal: "left", vertical: "bottom" }, 4)).toEqual(
      {
        dx: -4,
        dy: 4,
      }
    )
  })

  it("reads the label and symbol look of a markers layer", () => {
    const model = modelOf([places], {
      layers: [
        {
          type: "markers",
          textAlign: "left",
          textBaseline: "top",
          textOffsetX: 3,
          fillOpacity: 4,
          symbolAlign: "right",
          symbolVerticalAlign: "top",
          textField: "load",
        },
      ],
    })
    const layer = markersOf(model)
    expect(layer.label).toEqual({
      align: "left",
      baseline: "top",
      offsetX: 3,
      offsetY: 0,
    })
    expect(layer.fillOpacity).toBe(1)
    expect(layer.symbolAlign).toEqual({ horizontal: "right", vertical: "top" })
    expect(model.markers.map((m) => m.text).sort()).toEqual(["1", "5", "9"])
  })
})

describe("views", () => {
  it.each<[Record<string, unknown>, ReturnType<typeof viewOptions>]>([
    [{}, { mode: "fit", lat: 0, lon: 0, zoom: 2 }],
    [{ view: "world" }, { mode: "world", lat: 0, lon: 0, zoom: 2 }],
    [
      { view: "coords", lat: 1, lon: 2, zoom: 5 },
      { mode: "coords", lat: 1, lon: 2, zoom: 5 },
    ],
    [{ view: "europe" }, { mode: "europe", lat: 0, lon: 0, zoom: 2 }],
    [{ view: "mars" }, { mode: "fit", lat: 0, lon: 0, zoom: 2 }],
  ])("reads the view of %j", (display, options) => {
    expect(viewOptions(display)).toEqual(options)
  })

  it("reads zoom limits, padding and the fit choice", () => {
    expect(viewTuning({ minZoom: 1, maxZoom: 9, fitPadding: 10 })).toEqual({
      limits: { min: 1, max: 9 },
      paddingPercent: 10,
    })
    expect(viewTuning({})).toEqual({ limits: {} })
    expect(fitChoice({ fitLayer: "a", fitLastOnly: true })).toEqual({
      layer: "a",
      lastOnly: true,
    })
  })

  it.each([
    ["world", {}],
    ["coords", { lat: 10, lon: 10, zoom: 3 }],
    ["europe", {}],
    ["fit", {}],
  ])("opens a %s view with a center and zoom", (view, extra) => {
    const options = viewOptions({ view, ...extra })
    const opened = initialView(
      options,
      [
        { lat: 1, lon: 1 },
        { lat: 5, lon: 5 },
      ],
      400,
      300
    )
    expect(Number.isFinite(opened.zoom)).toBe(true)
    expect(Number.isFinite(opened.center.x)).toBe(true)
  })

  it("pads a fitted view by a share of its size", () => {
    const options = viewOptions({})
    const points = [
      { lat: 1, lon: 1 },
      { lat: 5, lon: 5 },
    ]
    const padded = initialView(options, points, 400, 300, {
      paddingPercent: 40,
    })
    const tight = initialView(options, points, 400, 300, { paddingPercent: 0 })
    expect(padded.zoom).toBeLessThan(tight.zoom)
  })
})

describe("tile layers", () => {
  it.each<[Record<string, unknown>, string[]]>([
    [{ type: "osm" }, []],
    [
      { type: "xyz", url: "http://x" },
      ["Layer xyz needs an https URL with {z}, {x} and {y}."],
    ],
  ])("draws a %j tile layer", (layer, notes) => {
    const model = modelOf([], { layers: [layer] })
    expect(model.notes).toEqual(notes)
  })

  it("fits route, photo and geojson points", () => {
    const model = modelOf(
      [
        frame([
          num("lat", [1, 2]),
          num("lon", [1, 2]),
          str("img", ["https://x/a.png", "https://x/b.png"]),
        ]),
      ],
      {
        layers: [
          { type: "route" },
          { type: "photos", imageField: "img" },
          { type: "geojson", source: "countries" },
        ],
      },
      { atlases: { countries: [] } }
    )
    expect(fitPoints(model, { lastOnly: true })).toHaveLength(2)
  })
})
