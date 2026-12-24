import { describe, expect, it } from "vitest"

import { formatImperial, formatMetric, pathMeters, scaleBars } from "./scale"

describe("map scale", () => {
  it.each<[number, number, string, string]>([
    [0, 2, "2000 km", "2000 mi"],
    [0, 15, "200 m", "1000 ft"],
    [0, 12, "2 km", "2 mi"],
  ])("draws bars at zoom %d", (latitude, zoom, metric, imperial) => {
    const bars = scaleBars(latitude, zoom, 100)
    expect(bars.metric.label).toBe(metric)
    expect(bars.imperial.label).toBe(imperial)
    expect(bars.metric.pixels).toBeLessThanOrEqual(100)
  })

  it("draws empty bars when there is no room", () => {
    expect(scaleBars(0, 2, 0).metric).toEqual({ label: "0 m", pixels: 0 })
  })

  it("measures a path along the globe", () => {
    expect(pathMeters([])).toBe(0)
    expect(
      pathMeters([
        { lat: 0, lon: 0 },
        { lat: 0, lon: 1 },
      ])
    ).toBeCloseTo(111_195, 0)
  })

  it.each<[number, string, string]>([
    [12, "12 m", "39 ft"],
    [5_000, "5 km", "3.11 mi"],
    [250_000, "250 km", "155 mi"],
    [50_000, "50 km", "31.07 mi"],
  ])("writes %d meters", (meters, metric, imperial) => {
    expect(formatMetric(meters)).toBe(metric)
    expect(formatImperial(meters)).toBe(imperial)
  })
})
