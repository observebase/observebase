import { describe, expect, it } from "vitest"

import { basemapOf, tileAccess, tileSource, tileUrl } from "./basemaps"

describe("basemaps", () => {
  it.each<[Record<string, unknown>, ReturnType<typeof basemapOf>["kind"]]>([
    [{ basemap: "none" }, "none"],
    [{}, "outline"],
    [{ basemap: "mapbox" }, "outline"],
    [{ basemap: "osm" }, "tiles"],
    [{ basemap: "xyz" }, "unusable"],
  ])("reads %j as a %s basemap", (display, kind) => {
    expect(basemapOf(display, "light").kind).toBe(kind)
  })

  it.each<[Record<string, unknown>, string]>([
    [
      { type: "carto" },
      "https://{s}.basemaps.cartocdn.com/dark_all/{z}/{x}/{y}.png",
    ],
    [
      { type: "carto", theme: "light", labels: false },
      "https://{s}.basemaps.cartocdn.com/light_nolabels/{z}/{x}/{y}.png",
    ],
    [{ type: "esri" }, expect.stringContaining("/World_Street_Map/") as string],
    [
      { type: "esri", server: "topo" },
      expect.stringContaining("/World_Topo_Map/") as string,
    ],
    [
      { type: "esri", server: "moon" },
      expect.stringContaining("/World_Street_Map/") as string,
    ],
  ])("builds the tile template of %j", (config, template) => {
    expect(tileSource(config, "dark")?.template).toEqual(template)
  })

  it.each<[unknown, boolean]>([
    [undefined, false],
    ["http://tiles.example/{z}/{x}/{y}.png", false],
    ["https://tiles.example/{z}/{x}.png", false],
    ["https://{s}.tiles.example/{z}/{x}/{y}.png", true],
  ])("accepts a custom URL %j: %s", (url, usable) => {
    expect(tileSource({ type: "xyz", url }, "light") !== null).toBe(usable)
  })

  it("has no tiles for a type it does not know", () => {
    expect(tileSource({ type: "mapbox" }, "light")).toBeNull()
  })

  it("names a custom source by its host and keeps whole zoom limits", () => {
    expect(
      tileSource(
        {
          type: "xyz",
          url: "https://tiles.example/{z}/{x}/{y}.png",
          minZoom: 2,
          maxZoom: 3.5,
        },
        "light"
      )
    ).toEqual({
      template: "https://tiles.example/{z}/{x}/{y}.png",
      subdomains: "a",
      attribution: "tiles.example",
      minZoom: 2,
    })
    expect(
      tileSource(
        {
          type: "xyz",
          url: "https://tiles.example/{z}/{x}/{y}.png",
          attribution: "Mine",
          maxZoom: 9,
        },
        "light"
      )
    ).toMatchObject({ attribution: "Mine", maxZoom: 9 })
  })

  it("fills a tile URL with a rotating subdomain", () => {
    const source = {
      template: "https://{s}.t/{z}/{x}/{y}",
      subdomains: "ab",
      attribution: "",
    }
    expect(tileUrl(source, { z: 1, x: 1, y: 0 })).toBe("https://b.t/1/1/0")
  })

  it.each<[readonly string[] | undefined, ReturnType<typeof tileAccess>]>([
    [undefined, { state: "loading" }],
    [["*.t.example"], { state: "allowed" }],
    [["a.t.example"], { state: "blocked", host: "b.t.example" }],
  ])("checks tile hosts against %j", (patterns, access) => {
    const source = {
      template: "https://{s}.t.example/{z}/{x}/{y}",
      subdomains: "ab",
      attribution: "",
    }
    expect(tileAccess(source, patterns, "https://app.example")).toEqual(access)
  })

  it("skips tile hosts on the page's own origin", () => {
    const source = {
      template: "/tiles/{z}/{x}/{y}",
      subdomains: "a",
      attribution: "",
    }
    expect(tileAccess(source, [], "https://app.example")).toEqual({
      state: "allowed",
    })
  })
})
