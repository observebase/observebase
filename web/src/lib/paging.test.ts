import { describe, expect, it } from "vitest"

import {
  lastReachablePage,
  numberedPages,
  offsetPageState,
  pageOffset,
  pageCountOf,
  pageItems,
  pagesByOffset,
  pageStateOf,
  pagingOf,
  pagingSearch,
  rangeText,
  spanText,
  totalText,
  validatePagingSearch,
  validPage,
  validPageSize,
  windowNote,
  type PageState,
} from "./paging"

const state: PageState = {
  page: 1,
  pageSize: 50,
  rows: 50,
  totalRelation: "eq",
  total: 120,
  hasNext: true,
  hasPrev: false,
  byOffset: true,
}

describe("pageItems", () => {
  it.each([
    [1, 3, [1, 2, 3]],
    [3, 7, [1, 2, 3, 4, 5, 6, 7]],
    [2, 20, [1, 2, 3, 4, 5, "end-ellipsis", 20]],
    [10, 20, [1, "start-ellipsis", 9, 10, 11, "end-ellipsis", 20]],
    [18, 20, [1, "start-ellipsis", 16, 17, 18, 19, 20]],
  ])("lays out page %i of %i", (page, count, items) => {
    expect(pageItems(page, count)).toEqual(items)
  })
})

describe("validPage and validPageSize", () => {
  it.each([
    ["3", 3],
    [["2", "9"], 2],
    [7, 7],
    [1.5, undefined],
    ["0", undefined],
    ["100001", undefined],
    ["-1", undefined],
    [null, undefined],
  ])("reads the page %j as %j", (value, page) => {
    expect(validPage(value)).toBe(page)
  })

  it.each([
    ["100", 100],
    [250, 250],
    ["75", undefined],
  ])("reads the page size %j as %j", (value, size) => {
    expect(validPageSize(value)).toBe(size)
  })
})

describe("store paging", () => {
  it.each([
    ["clickhouse", true],
    ["jaeger", true],
    ["elasticsearch", true],
    ["opensearch", true],
    ["loki", false],
    ["tempo", false],
  ])("%s pages by offset: %s", (type, byOffset) => {
    expect(pagesByOffset(type)).toBe(byOffset)
  })

  it("stops search stores at their result window", () => {
    expect(lastReachablePage("elasticsearch", 100)).toBe(100)
    expect(lastReachablePage("opensearch", 500)).toBe(20)
    expect(lastReachablePage("clickhouse", 100)).toBe(Infinity)
  })
})

describe("pageStateOf", () => {
  it("falls back to the request when the server sent no page", () => {
    expect(
      pageStateOf(undefined, 10, false, {
        page: 2,
        pageSize: 100,
        truncated: true,
      })
    ).toEqual({
      page: 2,
      pageSize: 100,
      rows: 10,
      totalRelation: "unknown",
      hasNext: true,
      hasPrev: true,
      byOffset: false,
    })
  })

  it("reads the server's page", () => {
    const page = pageStateOf(
      {
        page: 3,
        page_size: 250,
        total: 900,
        total_relation: "gte",
        has_next: true,
        has_prev: true,
        window: 10_000,
        next: "n",
        prev: "p",
      },
      250,
      true,
      { page: 1, pageSize: 50 }
    )
    expect(page).toMatchObject({
      page: 3,
      pageSize: 250,
      total: 900,
      next: "n",
      window: 10_000,
    })
  })

  it("drops a total the server could not count and an unknown page size", () => {
    const page = pageStateOf(
      {
        page: 1,
        page_size: 7,
        total: 0,
        total_relation: "unknown",
        has_next: false,
        has_prev: false,
      },
      0,
      false,
      { page: 1, pageSize: 50 }
    )
    expect(page.total).toBeUndefined()
    expect(page.pageSize).toBe(50)
  })
})

describe("pageCountOf and windowNote", () => {
  it("counts the pages reachable by offset", () => {
    expect(pageCountOf(state)).toBe(3)
    expect(pageCountOf({ ...state, byOffset: false })).toBeNull()
    expect(pageCountOf({ ...state, total: 0 })).toBe(1)
    expect(pageCountOf({ ...state, total: 50_000, window: 10_000 })).toBe(200)
  })

  it("explains a result window that hides documents", () => {
    expect(
      windowNote({ ...state, total: 50_000, window: 10_000 }, "OpenSearch")
    ).toBe(
      "Pages stop at 200, the first 10,000 documents OpenSearch will page through. Narrow the time range to reach older ones."
    )
    expect(windowNote({ ...state, window: 10_000 }, "OpenSearch")).toBeNull()
    expect(windowNote(state, "OpenSearch")).toBeNull()
  })
})

describe("rangeText", () => {
  it.each<[Partial<PageState>, string]>([
    [{ rows: 0 }, "No logs in range"],
    [{}, "1-50 of 120 logs in range"],
    [{ page: 3, rows: 20 }, "101-120 of 120 logs in range"],
    [{ page: 3, rows: 1, total: 101 }, "101 of 101 logs in range"],
    [
      { totalRelation: "gte", total: 10_000 },
      "1-50 of at least 10,000 logs in range",
    ],
    [{ totalRelation: "unknown" }, "1-50 of about 120 logs in range"],
    [{ totalRelation: "unknown", total: undefined }, "1-50 logs in range"],
    [{ total: undefined }, "1-50 logs in range"],
  ])("describes %j as %j", (patch, text) => {
    expect(rangeText({ ...state, ...patch }, "logs")).toBe(text)
  })

  it.each([
    [{ rows: 1, total: 1 }, "webhooks", "1 of 1 webhook"],
    [{ rows: 1, total: undefined }, "saved searches", "1 saved search"],
    [{ rows: 1, total: 1 }, "delivery attempts", "1 of 1 delivery attempt"],
    [{ rows: 1, total: 2 }, "MCP sources", "1 of 2 MCP sources"],
  ])("counts %j %s as %j", (patch, noun, text) => {
    expect(rangeText({ ...state, ...patch }, noun, "")).toBe(text)
  })

  it.each([
    ["entries", "entry"],
    ["boxes", "box"],
    ["service accounts", "service account"],
    ["data", "data"],
  ])("names one of %s as %s", (plural, one) => {
    expect(rangeText({ ...state, rows: 1, total: 1 }, plural, "")).toBe(
      `1 of 1 ${one}`
    )
  })

  it("takes the caller's qualifier", () => {
    expect(rangeText({ ...state, rows: 0 }, "spans", "")).toBe("No spans")
  })
})

describe("totalText and spanText", () => {
  it.each<[Partial<PageState>, string]>([
    [{}, "120 logs"],
    [{ totalRelation: "gte", total: 10_000 }, "At least 10,000 logs"],
    [{ totalRelation: "unknown" }, "About 120 logs"],
    [{ total: undefined, hasNext: true }, "More than 50 logs"],
    [{ total: undefined, hasNext: true, page: 2 }, "More than 100 logs"],
    [{ total: undefined, hasNext: false, rows: 7 }, "7 logs"],
  ])("counts %j as %j", (patch, text) => {
    expect(totalText({ ...state, ...patch }, "logs")).toBe(text)
  })

  it("names only the page's span", () => {
    expect(spanText({ ...state, page: 2 }, "lines")).toBe("Lines 51-100")
    expect(spanText({ ...state, rows: 0 }, "lines")).toBe("No lines")
  })
})

describe("offsetPageState", () => {
  it("knows its ends from the total", () => {
    const first = offsetPageState({ page: 1, pageSize: 50, total: 120 })
    expect(first).toMatchObject({
      rows: 50,
      hasPrev: false,
      hasNext: true,
      byOffset: true,
    })
    const last = offsetPageState({ page: 3, pageSize: 50, total: 120 })
    expect(last).toMatchObject({ rows: 20, hasPrev: true, hasNext: false })
    expect(offsetPageState({ page: 2, pageSize: 50, total: 100 }).hasNext).toBe(
      false
    )
  })
})

describe("numberedPages", () => {
  it("numbers an offset result from its total", () => {
    expect(numberedPages({ ...state, page: 2, total: 120 })).toEqual([1, 2, 3])
  })

  it("shows only the current page while the total is unknown", () => {
    expect(
      numberedPages({
        ...state,
        page: 4,
        total: undefined,
        totalRelation: "unknown",
      })
    ).toEqual([4])
  })

  it("shows no numbers for a cursor result", () => {
    expect(numberedPages({ ...state, byOffset: false })).toEqual([])
  })
})

describe("paging in the address", () => {
  it.each([
    [{}, {}],
    [
      { page: "3", page_size: "100" },
      { page: 3, page_size: 100 },
    ],
    [{ page: "1", page_size: "50" }, {}],
    [{ page: "0", page_size: "75" }, {}],
    [
      { page: ["4", "9"], page_size: ["250"] },
      { page: 4, page_size: 250 },
    ],
  ])("reads %j", (raw, want) => {
    expect({ ...validatePagingSearch(raw) }).toEqual({
      page: undefined,
      page_size: undefined,
      ...want,
    })
  })

  it("keeps the first page and the default size out of the address", () => {
    expect(pagingSearch(1, 50)).toEqual({
      page: undefined,
      page_size: undefined,
    })
    expect(pagingSearch(4, 250)).toEqual({ page: 4, page_size: 250 })
    expect(pagingOf({})).toEqual({ page: 1, pageSize: 50 })
    expect(pagingOf({ page: 4, page_size: 250 })).toEqual({
      page: 4,
      pageSize: 250,
    })
  })
})

describe("pageOffset", () => {
  it("skips the rows of the pages before", () => {
    expect(pageOffset(1, 50)).toBe(0)
    expect(pageOffset(3, 100)).toBe(200)
  })
})
