import { describe, expect, it } from "vitest"

import { dataPanel } from "@/test/panel-frames"

import { reusedFilterOf, reusePanel } from "./reuse-panel"

const adhoc = [{ type: "adhoc" as const, name: "f", datasource: "ds" }]

describe("reusing a panel", () => {
  it("takes the source's query settings and leaves out its transforms when asked", () => {
    const source = dataPanel("table", {
      id: "src",
      maxDataPoints: 500,
      timeFrom: "1h",
      timeShift: "1d",
      transform: [{ type: "limit", count: 2 }],
    })
    delete source.datasource
    const panel = dataPanel("table", {
      datasource: "own",
      queries: [{ source: { panel: "src" } }],
    })
    const reused = reusePanel(panel, source)
    expect(reused).toMatchObject({
      maxDataPoints: 500,
      timeFrom: "1h",
      timeShift: "1d",
    })
    expect(reused).not.toHaveProperty("datasource")
    expect(reused).not.toHaveProperty("interval")
    expect(reused).not.toHaveProperty("transform")
  })

  it("adds no transforms when the source has none", () => {
    const panel = dataPanel("table", {
      queries: [{ source: { panel: "src", withTransforms: true } }],
    })
    expect(reusePanel(panel, dataPanel("table"))).not.toHaveProperty(
      "transform"
    )
  })

  it("filters from the first row when transforms are not reused", () => {
    const panel = dataPanel("table", {
      queries: [{ source: { panel: "src", adHocFilters: true } }],
    })
    expect(
      reusedFilterOf(panel, dataPanel("table"), adhoc, { f: ["host|=|a"] })
        ?.after
    ).toBe(0)
    const withTransforms = dataPanel("table", {
      queries: [
        { source: { panel: "src", withTransforms: true, adHocFilters: true } },
      ],
    })
    expect(
      reusedFilterOf(withTransforms, dataPanel("table"), adhoc, {
        f: ["host|=|a"],
      })?.after
    ).toBe(0)
    expect(
      reusedFilterOf(panel, undefined, adhoc, { f: ["host|=|a"] })
    ).toBeUndefined()
  })
})
