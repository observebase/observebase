import { describe, expect, it } from "vitest"

import { isDataPanel, type DataPanel, type TextPanel } from "@/spec"

import {
  activeQueryIndex,
  draftReducer,
  isEditablePanel,
  isEditableShape,
  maxQueries,
  nextRef,
  runsAsRange,
  startDraft,
  type DraftAction,
  type EditablePanel,
} from "./draft"

const stat: DataPanel = {
  id: "s1",
  type: "timeseries",
  title: "Errors",
  gridPos: { x: 0, y: 0, w: 12, h: 4 },
  datasource: "prom",
  display: { legendShow: false, lineWidth: 2 },
  queries: [{ query: "up" }, { query: "down" }, { ref: "C", query: "x" }],
}

const text: TextPanel = {
  id: "t1",
  type: "text",
  title: "Notes",
  gridPos: { x: 0, y: 0, w: 12, h: 4 },
  content: "a",
}

function apply(panel: EditablePanel, ...actions: DraftAction[]) {
  return actions.reduce(draftReducer, startDraft(3, panel)).panel
}

describe("the panel draft", () => {
  it.each([
    [
      { type: "setQuery", index: 0, query: "rate(x[1m])" },
      { query: "rate(x[1m])" },
    ],
    [{ type: "setLegend", index: 0, legend: "{{job}}" }, { legend: "{{job}}" }],
    [
      { type: "setQueryDatasource", index: 0, uid: "loki" },
      { datasource: "loki" },
    ],
    [{ type: "setExemplar", index: 0, exemplar: true }, { exemplar: true }],
  ] satisfies [DraftAction, object][])(
    "applies %j to the query",
    (action, expected) => {
      const panel = apply(stat, action)
      expect(isDataPanel(panel) ? panel.queries[0] : null).toMatchObject(
        expected
      )
    }
  )

  it.each([
    [{ type: "setPanelDatasource", uid: "prom2" }, { datasource: "prom2" }],
    [{ type: "setUnit", unit: "percent" }, { unit: "percent" }],
    [
      { type: "setThresholds", thresholds: [{ color: "green" }] },
      { thresholds: [{ color: "green" }] },
    ],
    [{ type: "setTitle", title: "5xx" }, { title: "5xx" }],
    [
      { type: "setDisplay", key: "lineWidth", value: 3 },
      { display: { legendShow: false, lineWidth: 3 } },
    ],
    [
      { type: "setOption", key: "maxDataPoints", value: 100 },
      { maxDataPoints: 100 },
    ],
    [{ type: "setType", panelType: "stat" }, { type: "stat" }],
  ] satisfies [DraftAction, object][])("applies %j", (action, expected) => {
    expect(apply(stat, action)).toMatchObject(expected)
  })

  it("removes what is cleared", () => {
    const panel = apply(
      stat,
      { type: "setLegend", index: 0, legend: "x" },
      { type: "setLegend", index: 0, legend: "" },
      { type: "setQueryDatasource", index: 0, uid: "loki" },
      { type: "setQueryDatasource", index: 0, uid: null },
      { type: "setExemplar", index: 0, exemplar: true },
      { type: "setExemplar", index: 0, exemplar: false },
      { type: "setUnit", unit: "percent" },
      { type: "setUnit", unit: null },
      { type: "setThresholds", thresholds: [] },
      { type: "setDisplay", key: "lineWidth", value: undefined },
      { type: "setDisplay", key: "legendShow", value: undefined },
      { type: "setOption", key: "maxDataPoints", value: 100 },
      { type: "setOption", key: "maxDataPoints", value: undefined }
    )
    expect(panel).toEqual({ ...stat, display: undefined })
  })

  it("drops display options the new type does not have", () => {
    expect(
      apply(stat, { type: "setType", panelType: "stat" })
    ).not.toHaveProperty("display")
  })

  it("adds queries with the next free letter up to the limit and renames on removal", () => {
    expect(apply(stat, { type: "addQuery" })).toMatchObject({
      queries: [
        { query: "up" },
        { query: "down" },
        { ref: "C" },
        { query: "" },
      ],
    })
    expect(apply(stat, { type: "removeQuery", index: 0 })).toMatchObject({
      queries: [
        { ref: "B", query: "down" },
        { ref: "C", query: "x" },
      ],
    })
    const full = {
      ...stat,
      queries: Array.from({ length: maxQueries }, () => ({ query: "q" })),
    }
    expect(apply(full, { type: "addQuery" })).toEqual(full)
    const single = { ...stat, queries: [{ query: "q" }] }
    expect(apply(single, { type: "removeQuery", index: 0 })).toEqual(single)
  })

  it("leaves a text panel's data alone and edits its content", () => {
    const actions: DraftAction[] = [
      { type: "setQuery", index: 0, query: "x" },
      { type: "addQuery" },
      { type: "removeQuery", index: 0 },
      { type: "setDisplay", key: "x", value: 1 },
      { type: "setContent", content: "b" },
      { type: "setTitle", title: " " },
    ]
    expect(apply(text, ...actions)).toEqual({
      ...text,
      content: "b",
      title: " ",
    })
    expect(apply(stat, { type: "setContent", content: "b" })).toEqual(stat)
    const untitled: TextPanel = { ...text }
    delete untitled.title
    expect(
      apply(untitled, { type: "setTitle", title: " " })
    ).not.toHaveProperty("title")
  })

  it("resets, replaces and rebases", () => {
    const state = draftReducer(startDraft(3, stat), {
      type: "setTitle",
      title: "x",
    })
    expect(draftReducer(state, { type: "reset" }).panel).toEqual(stat)
    expect(draftReducer(state, { type: "replace", panel: text }).panel).toEqual(
      text
    )
    expect(
      draftReducer(state, { type: "rebase", version: 5, panel: text })
    ).toEqual({
      baseVersion: 5,
      base: text,
      panel: text,
    })
  })

  it.each([
    [[{ query: "a" }], "B"],
    [[{ query: "a" }, { ref: "C", query: "c" }], "B"],
    [Array.from({ length: 26 }, () => ({ query: "q" })), "Q27"],
  ])("picks the next ref after %#", (queries, ref) => {
    expect(nextRef(queries)).toBe(ref)
  })

  it("finds the active query, defaulting to the first", () => {
    expect(activeQueryIndex(stat.queries, "C")).toBe(2)
    expect(activeQueryIndex(stat.queries, "Z")).toBe(0)
  })

  it("runs a query as a range unless it or its panel is instant", () => {
    expect(runsAsRange({ query: "a" }, "timeseries")).toBe(true)
    expect(runsAsRange({ query: "a", instant: true }, "timeseries")).toBe(false)
    expect(runsAsRange({ query: "a" }, "table")).toBe(false)
  })

  it.each([
    [stat, true],
    [text, true],
    [{ id: "d", type: "dashlist", gridPos: {} }, true],
    [{ id: "t", type: "text", gridPos: {} }, false],
    [{ id: "s", type: "stat", gridPos: {} }, false],
    [{ id: "s", type: "stat", gridPos: null }, false],
    [{ type: "stat", gridPos: {} }, false],
    [null, false],
  ])("recognizes an editable shape %#", (raw, editable) => {
    expect(isEditableShape(raw)).toBe(editable)
  })

  it("edits data, text, list and news panels but not rows", () => {
    expect(isEditablePanel(stat)).toBe(true)
    expect(
      isEditablePanel({
        id: "r",
        type: "row",
        title: "R",
        gridPos: { x: 0, y: 0, w: 24, h: 1 },
      })
    ).toBe(false)
  })
})
