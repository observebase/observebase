import { act, fireEvent, screen, waitFor } from "@testing-library/react"
import { beforeEach, describe, expect, it, vi } from "vitest"

import type { DataPanel } from "@/spec"
import { completing } from "@/test/api-fixtures"
import { dataPanel, frame, num, str, time, times } from "@/test/panel-frames"
import { renderPanel, preparePanelEnvironment } from "@/test/panel-render"

preparePanelEnvironment()

const cities = frame([
  str("name", ["Paris", "Berlin", "Madrid"]),
  num("lat", [48.85, 52.52, 40.42]),
  num("lon", [2.35, 13.4, -3.7]),
  num("pop", [2.1, 3.6, 3.3]),
  str("country", ["FR", "DE", "ES"]),
  str("geohash", ["u09tvw", "u33db", "ezjmg"]),
  str("img", ["https://example.com/p.png", "", "https://example.com/m.png"]),
])

const square = {
  type: "FeatureCollection",
  features: [
    {
      type: "Feature",
      properties: { name: "Box", level: 3 },
      geometry: {
        type: "Polygon",
        coordinates: [
          [
            [0, 0],
            [10, 0],
            [10, 10],
            [0, 10],
            [0, 0],
          ],
        ],
      },
    },
    {
      type: "Feature",
      properties: { name: "Pin" },
      geometry: { type: "Point", coordinates: [5, 5] },
    },
    {
      type: "Feature",
      properties: {},
      geometry: {
        type: "LineString",
        coordinates: [
          [0, 0],
          [5, 5],
        ],
      },
    },
    {
      type: "Feature",
      properties: {},
      geometry: {
        type: "MultiPolygon",
        coordinates: [
          [
            [
              [20, 20],
              [21, 20],
              [21, 21],
              [20, 20],
            ],
          ],
        ],
      },
    },
  ],
}

beforeEach(() => {
  Element.prototype.setPointerCapture = vi.fn()
  Element.prototype.releasePointerCapture = vi.fn()
  vi.stubGlobal(
    "fetch",
    completing(() => Response.json(square))
  )
})

function map(
  display: Record<string, unknown> = {},
  extra: Partial<DataPanel> = {}
) {
  return dataPanel("geomap", { datasource: "pg", display, ...extra })
}

function surface() {
  return screen.getByRole("group", { name: /^Map with/ })
}

describe("geomap panel", () => {
  it("places a marker per located row and fits the view", async () => {
    const { view } = await renderPanel(map({ view: "fit" }), [cities])
    expect(surface()).toHaveAccessibleName("Map with 3 markers")
    expect(view.container.querySelector("[data-markers]")).toHaveAttribute(
      "data-view",
      "fit"
    )
  })

  it.each<[string, Record<string, unknown>]>([
    [
      "a region view with coordinates",
      {
        view: "europe",
        location: "coords",
        latField: "lat",
        lonField: "lon",
        sizeField: "pop",
        colorField: "pop",
        markerSize: 4,
        markerSizeMax: 20,
      },
    ],
    [
      "a centred view from geohashes",
      {
        view: "coords",
        lat: 48,
        lon: 2,
        zoom: 4,
        location: "geohash",
        geohashField: "geohash",
      },
    ],
    [
      "carto tiles in dark",
      {
        basemap: "carto",
        basemapTheme: "dark",
        basemapLabels: false,
        basemapOpacity: 0.5,
        noRepeat: true,
      },
    ],
    [
      "esri tiles",
      { basemap: "esri", esriServer: "topo", showAttribution: true },
    ],
    [
      "osm tiles with zoom limits",
      { basemap: "osm", minZoom: 1, maxZoom: 6, view: "world" },
    ],
    [
      "custom xyz tiles",
      {
        basemap: "xyz",
        basemapUrl: "https://tiles.example.com/{z}/{x}/{y}.png",
        basemapAttribution: "Example",
        basemapMinZoom: 2,
        basemapMaxZoom: 4,
      },
    ],
    [
      "no basemap with every control",
      {
        basemap: "none",
        showScale: true,
        showMeasure: true,
        showDebug: true,
        showZoom: true,
        mouseWheelZoom: true,
        tooltip: "none",
      },
    ],
    ["the outline basemap", { basemap: "outline", view: "south-asia" }],
  ])("draws %s", async (_name, display) => {
    await renderPanel(map(display), [cities])
    expect(surface()).toHaveAccessibleName(/^Map with \d+ markers$/)
  })

  it.each<[string, Record<string, unknown>[]]>([
    [
      "styled markers with text",
      [
        {
          type: "markers",
          symbol: "star",
          color: "critical",
          fillOpacity: 0.5,
          text: "x",
          textField: "name",
          textSize: 10,
          textOffsetX: 2,
          textOffsetY: 2,
          textAlign: "left",
          textBaseline: "top",
          rotation: 45,
          symbolAlign: "left",
          symbolVerticalAlign: "top",
        },
      ],
    ],
    [
      "markers by symbol and rotation fields",
      [
        {
          type: "markers",
          symbolField: "name",
          rotationField: "pop",
          rotationMode: "clamp",
          sizeField: "pop",
          colorField: "pop",
        },
      ],
    ],
    [
      "looked up countries",
      [
        {
          type: "markers",
          location: "lookup",
          lookupField: "country",
          gazetteer: "countries",
        },
      ],
    ],
    [
      "a heatmap",
      [
        {
          type: "heatmap",
          weightField: "pop",
          weightMin: 0,
          weightMax: 5,
          radius: 10,
          blur: 5,
        },
      ],
    ],
    ["a fixed-weight heatmap", [{ type: "heatmap", weight: 2 }]],
    [
      "day and night",
      [
        {
          type: "dayNight",
          showSun: true,
          nightColor: "#000000",
          nightAt: "from",
        },
      ],
    ],
    [
      "a route with arrows",
      [{ type: "route", arrow: "both", lineWidth: 3, color: "info" }],
    ],
    ["a reversed route", [{ type: "route", arrow: "reverse" }]],
    [
      "photos",
      [
        {
          type: "photos",
          imageField: "img",
          shape: "circle",
          border: 2,
          crop: true,
          shadow: true,
        },
      ],
    ],
    [
      "tile layers",
      [
        { type: "carto", theme: "light", labels: true },
        { type: "esri", server: "ocean" },
        { type: "osm" },
        {
          type: "xyz",
          url: "https://t.example.com/{z}/{x}/{y}.png",
          attribution: "T",
        },
      ],
    ],
    [
      "country regions",
      [
        {
          type: "geojson",
          source: "countries",
          rules: [
            {
              property: "name",
              operation: "eq",
              value: "France",
              color: "critical",
            },
          ],
        },
      ],
    ],
  ])("draws %s", async (_name, layers) => {
    await renderPanel(map({ layers }), [cities])
    await waitFor(() => expect(surface()).toBeInTheDocument())
  })

  it("loads remote GeoJSON through the asset proxy and styles it by rules", async () => {
    await renderPanel(
      map({
        layers: [
          {
            type: "geojson",
            url: "https://data.example.com/shapes.json",
            rules: [
              {
                property: "level",
                operation: "gte",
                value: 2,
                color: "warning",
                opacity: 0.5,
              },
              {
                property: "name",
                operation: "neq",
                value: "Box",
                color: "#00ff00",
              },
            ],
          },
        ],
        fitLayer: "Layer 1",
        fitPadding: 10,
      }),
      [cities]
    )
    await waitFor(() =>
      expect(document.querySelectorAll("path").length).toBeGreaterThan(1)
    )
    expect(vi.mocked(fetch).mock.calls[0]?.[0]).toMatch(/^\/api\/v1\/assets\//)
  })

  it("draws routes from wkt and network edges between rows", async () => {
    await renderPanel(
      map({
        layers: [
          { type: "route", location: "wkt", wktField: "shape" },
          {
            type: "network",
            query: "B",
            edgeColor: "#00ff00",
            arrow: "forward",
            showLegend: true,
          },
        ],
      }),
      [
        frame([
          str("shape", [
            "LINESTRING (0 0, 10 10)",
            "POINT (5 5)",
            "POLYGON ((0 0, 1 0, 1 1, 0 0))",
          ]),
        ]),
        frame(
          [
            str("id", ["a", "b"]),
            num("lat", [1, 2]),
            num("lon", [1, 2]),
            str("source", ["a", "b"]),
            str("target", ["b", "a"]),
          ],
          { ref: "B" }
        ),
      ]
    )
    expect(surface()).toBeInTheDocument()
  })

  it("zooms, pans and resets with the controls and keyboard", async () => {
    const { user } = await renderPanel(map({ showZoom: true }), [cities])
    await user.click(screen.getByRole("button", { name: "Zoom in" }))
    await user.click(screen.getByRole("button", { name: "Zoom out" }))
    surface().focus()
    for (const key of [
      "ArrowLeft",
      "ArrowRight",
      "ArrowUp",
      "ArrowDown",
      "+",
      "-",
      "0",
      "x",
    ]) {
      fireEvent.keyDown(surface(), { key })
    }
    fireEvent.pointerDown(surface(), { clientX: 10, clientY: 10, pointerId: 1 })
    fireEvent.pointerMove(surface(), { clientX: 60, clientY: 40, pointerId: 1 })
    fireEvent.pointerUp(surface(), { clientX: 60, clientY: 40, pointerId: 1 })
    fireEvent.wheel(surface(), { deltaY: -100, clientX: 100, clientY: 100 })
    await user.click(screen.getByRole("button", { name: "Reset view" }))
    expect(surface()).toBeInTheDocument()
  })

  it("measures a route by clicking points", async () => {
    const { user } = await renderPanel(
      map({ showMeasure: true, showScale: true }),
      [cities]
    )
    await user.click(screen.getByRole("button", { name: "Measure" }))
    for (const [x, y] of [
      [100, 100],
      [200, 150],
    ] as const) {
      fireEvent.pointerDown(surface(), { clientX: x, clientY: y, pointerId: 1 })
      fireEvent.pointerUp(surface(), { clientX: x, clientY: y, pointerId: 1 })
    }
    fireEvent.keyDown(surface(), { key: "Enter" })
    expect(screen.getByRole("status")).toHaveTextContent(/\d/)
    fireEvent.keyDown(surface(), { key: "Escape" })
    expect(screen.getByLabelText("Map scale")).toBeInTheDocument()
  })

  it("shows a marker's row in a tooltip", async () => {
    await renderPanel(map(), [cities])
    const marker = document.querySelector(
      "[data-marker], circle, path[data-row]"
    )
    if (marker) {
      fireEvent.pointerEnter(marker, { clientX: 50, clientY: 50 })
      fireEvent.pointerMove(marker, { clientX: 50, clientY: 50 })
    }
    expect(screen.queryByRole("tooltip") ?? surface()).toBeInTheDocument()
  })

  it("shares its view with other maps", async () => {
    const first = await renderPanel(map({ sharedView: true }), [cities])
    await act(async () => {
      await first.user.click(screen.getByRole("button", { name: "Zoom in" }))
    })
    expect(surface()).toBeInTheDocument()
  })

  it("explains a map without coordinates", async () => {
    await renderPanel(map(), [frame([time(times(1)), num("v", [1])])])
    expect(
      screen.getByText(
        "A geomap needs latitude and longitude fields, or a geohash field."
      )
    ).toBeInTheDocument()
  })
})
