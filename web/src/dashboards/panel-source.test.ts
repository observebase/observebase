import { describe, expect, it } from "vitest"

import {
  keepsPreviousData,
  loadRangeScope,
  panelDataInput,
  panelDataKey,
  sourceScope,
  stateScope,
  variableValuesKey,
  type PanelSource,
  type VariableSource,
} from "./panel-source"

const sources: [PanelSource, string, string][] = [
  [{ kind: "version", dashboardId: "d1", version: 3 }, "d1:3", "d1"],
  [{ kind: "build", requestId: "r1", saves: 2 }, "build:r1", "build:r1"],
  [{ kind: "public", token: "t1", version: 3 }, "public:t1:3", "public:t1"],
  [
    { kind: "block", observationId: "o1", blockId: "b1", version: 3 },
    "block:b1:3",
    "block:b1",
  ],
  [
    { kind: "proposal", proposalId: "p1", revision: 2 },
    "proposal:p1:2",
    "proposal:p1",
  ],
]

const browserZone = () => Intl.DateTimeFormat().resolvedOptions().timeZone

const input = {
  from: "now-1h",
  to: "now",
  selections: { env: ["prod"] },
  maxDataPoints: 600,
}

describe("panel sources", () => {
  it.each(sources)("scopes %j", (source, scope, state) => {
    expect(sourceScope(source)).toBe(scope)
    expect(stateScope(source)).toBe(state)
  })

  it("scopes a build's load to its range and other sources to themselves", () => {
    expect(
      loadRangeScope(
        { kind: "build", requestId: "r1", saves: 1 },
        { from: "now-1h" }
      )
    ).toBe("build:r1:now-1h:")
    expect(
      loadRangeScope({ kind: "version", dashboardId: "d1", version: 1 }, {})
    ).toBe("d1:1")
  })

  it.each(sources)("keeps the previous data only for the same %j", (source) => {
    const key = panelDataKey(source, "s1", "f1", input)
    expect(key).toEqual(panelDataKey(source, "s1", "f1", { ...input }))
    expect(keepsPreviousData(source, "f1", key)).toBe(true)
    expect(keepsPreviousData(source, "f1", ["other", "x", "y", "z", "w"])).toBe(
      false
    )
  })

  it("keys a panel's data by every input it sends", () => {
    const source: PanelSource = {
      kind: "version",
      dashboardId: "d1",
      version: 3,
    }
    expect(panelDataKey(source, "s1", "f", { selections: {} })).not.toEqual(
      panelDataKey(source, "s1", "f", input)
    )
  })

  it.each(sources)("keys a panel's data from %j by its zone", (source) => {
    const tokyo = { ...input, tz: "Asia/Tokyo" }
    expect(panelDataKey(source, "s1", "f", tokyo)).not.toEqual(
      panelDataKey(source, "s1", "f", input)
    )
    expect(panelDataKey(source, "s1", "f", tokyo)).toEqual(
      panelDataKey(source, "s1", "f", { ...tokyo })
    )
  })

  it("asks in the browser's zone only for a browser zone", () => {
    const request = {
      from: "now/d",
      to: "now",
      vars: { env: ["prod"] },
      maxDataPoints: 600,
    }
    expect(panelDataInput({ ...request, timezone: "browser" }).tz).toBe(
      browserZone()
    )
    expect(panelDataInput({ ...request, timezone: "utc" }).tz).toBeUndefined()
    expect(panelDataInput(request).tz).toBeUndefined()
  })

  it("builds the inspected key equal to the fetched one in a browser zone", () => {
    const source: PanelSource = {
      kind: "version",
      dashboardId: "d1",
      version: 3,
    }
    const fetched = panelDataInput({
      from: "now/d",
      to: "now",
      timezone: "browser",
      vars: { zone: ["b"], env: ["prod"] },
      maxDataPoints: 600,
    })
    const inspected = panelDataInput({
      from: "now/d",
      to: "now",
      timezone: "browser",
      vars: { env: ["prod"], zone: ["b"] },
      maxDataPoints: 600,
    })
    expect(panelDataKey(source, "s1", "", inspected)).toEqual(
      panelDataKey(source, "s1", "", fetched)
    )
    expect(fetched.tz).toBe(browserZone())
  })

  it.each(
    sources.filter(
      (entry): entry is [VariableSource, string, string] =>
        entry[0].kind !== "block"
    )
  )("keys variable values from %j by name and range", (source) => {
    const key = variableValuesKey(source, "env", "f", {
      from: "now-1h",
      selections: {},
    })
    expect(key).toContain("env")
    expect(key).not.toEqual(
      variableValuesKey(source, "env", "f", { selections: {} })
    )
  })

  it.each(
    sources.filter(
      (entry): entry is [VariableSource, string, string] =>
        entry[0].kind !== "block"
    )
  )("keys variable values from %j by their zone", (source) => {
    const range = { from: "now/d", selections: {} }
    const tokyo = { ...range, tz: "Asia/Tokyo" }
    expect(variableValuesKey(source, "env", "f", tokyo)).not.toEqual(
      variableValuesKey(source, "env", "f", range)
    )
    expect(variableValuesKey(source, "env", "f", tokyo)).toEqual(
      variableValuesKey(source, "env", "f", { ...tokyo })
    )
  })
})
