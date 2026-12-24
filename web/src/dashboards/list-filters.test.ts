import { describe, expect, it } from "vitest"

import {
  clampQuery,
  datasourcesToBrowse,
  folderText,
  foldersToBrowse,
  hasFilters,
  inFolder,
  leavesOutAudit,
  madeByText,
  pageSearch,
  tagsText,
  toFilters,
  validateListSearch,
  withoutPage,
} from "./list-filters"

const folder = "0F2A3B4C-0000-4000-8000-000000000001"
const user = "11111111-2222-4333-8444-555555555555"

describe("the dashboard list address", () => {
  it("keeps valid filters and normalizes them", () => {
    expect(
      validateListSearch({
        q: "  shop ",
        made_by: `user:${user.toUpperCase()}`,
        datasource: "prom",
        tag: ["web", "Bad", "api", "web"],
        folder,
        kind: "query_failed",
        sort: "name",
        page: "3",
        page_size: "100",
      })
    ).toEqual({
      q: "shop",
      made_by: `user:${user}`,
      datasource: "prom",
      tag: ["api", "web"],
      folder: folder.toLowerCase(),
      kind: "query_failed",
      sort: "name",
      page: 3,
      page_size: 100,
    })
  })

  it.each([
    ["q", "a\0b"],
    ["q", "x".repeat(201)],
    ["made_by", "mcp: padded"],
    ["made_by", `mcp:${"c".repeat(65)}`],
    ["made_by", "someone"],
    ["datasource", "-x"],
    ["folder", "f1"],
    ["kind", "broken"],
    ["sort", "random"],
    ["page", "1"],
    ["page_size", "20"],
    ["page_size", "50"],
    ["page_size", "500"],
    ["page", "0"],
  ])("drops %s=%j", (key, value) => {
    expect(validateListSearch({ [key]: value })).toEqual(validateListSearch({}))
  })

  it("pages and turns the address into list filters", () => {
    const search = validateListSearch({
      q: "a",
      made_by: "mcp:Claude",
      tag: "web",
      kind: "imported",
      sort: "views",
    })
    expect(pageSearch(search, 1).page).toBeUndefined()
    expect(pageSearch(search, 2).page).toBe(2)
    expect(withoutPage({ ...search, page: 3 }).page).toBeUndefined()
    expect(toFilters(search)).toEqual({
      q: "a",
      madeBy: "mcp:Claude",
      tags: ["web"],
      order: "views",
    })
    expect(
      toFilters({ datasource: "prom", folder: "f", kind: "no_data" })
    ).toEqual({
      datasource: "prom",
      folder: "f",
      problem: "no_data",
    })
    expect(hasFilters(search)).toBe(true)
    expect(hasFilters({ sort: "name" })).toBe(false)
  })

  it("clamps a long query by code points", () => {
    expect(clampQuery("😀".repeat(201))).toBe("😀".repeat(200))
    expect(clampQuery("short")).toBe("short")
  })

  it("hides the audit folder and datasource unless chosen", () => {
    const folders = [
      { id: "a", audit: true },
      { id: "b", audit: false },
    ]
    expect(foldersToBrowse(folders, undefined)).toEqual([
      { id: "b", audit: false },
    ])
    expect(foldersToBrowse(folders, "a")).toEqual(folders)
    const sources = [{ uid: "observebase-audit" }, { uid: "prom" }]
    expect(datasourcesToBrowse(sources, undefined)).toEqual([{ uid: "prom" }])
    expect(datasourcesToBrowse(sources, "observebase-audit")).toEqual(sources)
    expect(leavesOutAudit({}, false)).toBe(true)
    expect(leavesOutAudit({ folder: "a" }, false)).toBe(false)
    expect(leavesOutAudit({}, true)).toBe(false)
  })

  it.each([
    [undefined, "anyone"],
    ["me", "me"],
    ["agent", "Agent"],
    ["mcp", "MCP clients"],
    ["mcp:Claude", "Claude"],
    [`user:${user}`, "Ada"],
    ["user:other", "a user"],
    ["service_account:x", "a service account"],
  ])("names the maker %s", (value, text) => {
    expect(madeByText(value, [{ id: user, name: "Ada" }])).toBe(text)
  })

  it.each([
    [undefined, "any"],
    [[], "any"],
    [["web"], "web"],
    [["web", "api", "db"], "web +2"],
  ])("names the tags %j", (tags, text) => {
    expect(tagsText(tags)).toBe(text)
  })

  it.each([
    [undefined, "any"],
    ["f1", "Payments"],
    ["f9", "a folder"],
  ])("names the folder %s", (value, text) => {
    expect(folderText(value, [{ id: "f1", title: "Payments" }])).toBe(text)
  })
})

describe("a folder's own list", () => {
  it("sorts by last updated unless the address picks a sort", () => {
    expect(inFolder({})).toEqual({ sort: "updated" })
    expect(inFolder({ sort: "name" })).toEqual({ sort: "name" })
  })
})

describe("the dashboard list page limit", () => {
  it("keeps only pages whose offset the API accepts for the page size", () => {
    expect(validateListSearch({ page: "2001" }).page).toBe(2001)
    expect(validateListSearch({ page: "2002" }).page).toBeUndefined()
    expect(validateListSearch({ page: "401", page_size: "250" }).page).toBe(401)
    expect(
      validateListSearch({ page: "402", page_size: "250" }).page
    ).toBeUndefined()
  })
})
