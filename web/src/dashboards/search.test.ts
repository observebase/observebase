import { describe, expect, it } from "vitest"

import {
  withoutLeftThread,
  backFromSearch,
  dashboardSearchFromBack,
  panelEditorShowsNewerVersion,
  parseAnnotationTags,
  searchFromState,
  validateBack,
  validateDashboardSearch,
  withVariables,
} from "./search"

describe("withoutLeftThread", () => {
  const before = validateDashboardSearch({
    tab: "chat",
    chat: "c1",
    open: "m1",
  })

  it.each([
    [{ tab: "discussion" }, undefined],
    [{ chat: "c2" }, undefined],
    [{ panel: "p1" }, "m1"],
    [{ tab: "discussion", open: "m2" }, "m2"],
  ] as const)("after %j keeps %s open", (change, open) => {
    expect(withoutLeftThread(before, { ...before, ...change }).open).toBe(open)
  })

  it("lets go of the thread a link opened", () => {
    const linked = validateDashboardSearch({ tab: "discussion", thread: "m1" })
    const left = withoutLeftThread(linked, { ...linked, tab: "activity" })
    expect(left.thread).toBeUndefined()
  })
})

describe("the dashboard address", () => {
  it("keeps every valid key and writes it back the same way", () => {
    const raw = {
      from: "now-6h",
      to: "now",
      refresh: "30s",
      tz: "utc",
      cursor: "crosshair",
      version: "4",
      ann: "deploy, Bad!,deploy,release",
      kiosk: "1",
      cycle: "rows",
      interval: "5",
      viewPanel: "s1",
      inspect: "s1",
      inspectTab: "query",
      tab: "chat",
      chat: "r_1",
      thread: "t-2",
      open: "m-1",
      "var-env": ["prod", "staging"],
      "var-empty": "",
      "var-1bad": "x",
    }
    const state = validateDashboardSearch(raw)
    expect(state).toEqual({
      from: "now-6h",
      to: "now",
      refresh: "30s",
      tz: "utc",
      cursor: "crosshair",
      version: 4,
      ann: ["deploy", "release"],
      kiosk: true,
      cycle: "rows",
      interval: 10,
      viewPanel: "s1",
      inspect: "s1",
      inspectTab: "query",
      tab: "chat",
      chat: "r_1",
      thread: "t-2",
      open: "m-1",
      vars: { env: ["prod", "staging"], empty: [""] },
    })
    expect(searchFromState(state)).toEqual({
      from: "now-6h",
      to: "now",
      refresh: "30s",
      tz: "utc",
      cursor: "crosshair",
      version: 4,
      ann: "deploy,release",
      kiosk: "1",
      cycle: "rows",
      interval: 10,
      viewPanel: "s1",
      inspect: "s1",
      inspectTab: "query",
      tab: "chat",
      chat: "r_1",
      thread: "t-2",
      open: "m-1",
      "var-env": ["prod", "staging"],
      "var-empty": [""],
    })
  })

  it.each([
    [
      { from: "yesterday", version: "0", panel: "1x", kiosk: "no" },
      { vars: {} },
    ],
    [
      { panel: "s1", tab: "query", viewPanel: "s1" },
      { panel: "s1", edit: "query", vars: {} },
    ],
    [
      { panel: "s1", edit: "json", share: "1" },
      { panel: "s1", edit: "json", vars: {} },
    ],
    [
      { share: "1", inspect: "s1", inspectTab: "data" },
      { share: true, inspect: "s1", vars: {} },
    ],
    [
      { kiosk: "", interval: "20" },
      { kiosk: true, vars: {} },
    ],
  ])("drops what does not apply: %j", (raw, state) => {
    expect(validateDashboardSearch(raw)).toEqual(state)
  })

  it("tells when the panel editor follows the latest version", () => {
    expect(
      panelEditorShowsNewerVersion({ panel: "s1", edit: "query", vars: {} })
    ).toBe(true)
    expect(
      panelEditorShowsNewerVersion({
        panel: "s1",
        edit: "query",
        version: 2,
        vars: {},
      })
    ).toBe(false)
  })

  it("keeps a back link to the dashboard's own keys only", () => {
    expect(validateBack("from=now-1h&evil=1&var-env=prod")).toBe(
      "from=now-1h&var-env=prod"
    )
    expect(validateBack(3)).toBeUndefined()
    expect(backFromSearch({ vars: {} })).toBeUndefined()
    expect(dashboardSearchFromBack(undefined)).toEqual({})
    expect(
      dashboardSearchFromBack("version=2&panel=s1&edit=query&from=now-1h", {
        dropVersion: true,
      })
    ).toEqual({ from: "now-1h" })
  })

  it.each([
    [undefined, undefined],
    ["", undefined],
    [
      Array.from({ length: 12 }, (_, i) => `t${i}`).join(","),
      Array.from({ length: 10 }, (_, i) => `t${i}`),
    ],
  ])("parses annotation tags %j", (raw, tags) => {
    expect(parseAnnotationTags(raw)).toEqual(tags)
  })

  it.each(["chat", "discussion", "activity"])("keeps the %s tab", (tab) => {
    expect(validateDashboardSearch({ tab }).tab).toBe(tab)
  })

  it("names variables with their prefix", () => {
    expect(withVariables({ a: 1 }, { env: ["prod"] })).toEqual({
      a: 1,
      "var-env": ["prod"],
    })
  })
})
