import { describe, expect, it } from "vitest"

import {
  assetGeojsonUrl,
  assetImageUrl,
  hostAllowed,
  remoteHost,
} from "./remote-assets"

const origin = "https://observebase.example.com"

describe("assetImageUrl", () => {
  it.each([
    [
      "https://cdn.example.org/a.png?x=1",
      "/api/v1/assets/image?url=https%3A%2F%2Fcdn.example.org%2Fa.png%3Fx%3D1",
    ],
    ["/static/logo.svg#a", "/static/logo.svg#a"],
    ["https://observebase.example.com/img.png", "/img.png"],
    ["http://cdn.example.org/a.png", null],
    ["data:image/png;base64,AAAA", null],
    ["javascript:alert(1)", null],
    ["   ", null],
    ["http://[", null],
  ])("routes %j to %j", (raw, url) => {
    expect(assetImageUrl(raw, origin)).toBe(url)
  })
})

describe("assetGeojsonUrl", () => {
  it.each([
    [
      "https://maps.example.org/world.json",
      "/api/v1/assets/geojson?url=https%3A%2F%2Fmaps.example.org%2Fworld.json",
    ],
    ["/world.json", null],
    ["", null],
  ])("routes %j to %j", (raw, url) => {
    expect(assetGeojsonUrl(raw, origin)).toBe(url)
  })
})

describe("remoteHost", () => {
  it("names the host of a remote https address only", () => {
    expect(remoteHost("https://CDN.Example.org/a.png", origin)).toBe(
      "cdn.example.org"
    )
    expect(remoteHost("/a.png", origin)).toBeNull()
  })
})

describe("hostAllowed", () => {
  it.each([
    [["cdn.example.org"], "CDN.example.org", true],
    [["*.example.org"], "img.cdn.example.org", true],
    [["*.example.org"], "example.org", false],
    [["other.org"], "cdn.example.org", false],
    [[], "cdn.example.org", false],
  ])("hostAllowed(%j, %j) is %s", (patterns, host, allowed) => {
    expect(hostAllowed(patterns, host)).toBe(allowed)
  })
})
