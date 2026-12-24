import { describe, expect, it } from "vitest"

import { isFiltered, parseAgentListSearch } from "./agent-list-search"

describe("parseAgentListSearch", () => {
  it("keeps the filters it knows and trims the search", () => {
    expect(
      parseAgentListSearch({
        q: "  watcher ",
        kind: "a2a",
        owner: "me",
        state: "paused_budget",
        connect: "a2a",
        page: "2",
      })
    ).toMatchObject({
      q: "watcher",
      kind: "a2a",
      owner: "me",
      state: "paused_budget",
      connect: "a2a",
      page: 2,
    })
  })

  it("drops what it does not know", () => {
    expect(
      parseAgentListSearch({
        q: "   ",
        kind: "robot",
        owner: "someone",
        state: "asleep",
        connect: "2",
      })
    ).toMatchObject({
      q: undefined,
      kind: undefined,
      owner: undefined,
      state: undefined,
      connect: undefined,
    })
    expect(parseAgentListSearch({ q: "a".repeat(201) }).q).toBeUndefined()
    expect(parseAgentListSearch({ q: 7 }).q).toBeUndefined()
    expect(parseAgentListSearch({ connect: 1 }).connect).toBe("1")
  })
})

describe("isFiltered", () => {
  it("is true when any filter is set and ignores paging and the panel", () => {
    expect(isFiltered({})).toBe(false)
    expect(isFiltered({ page: 2, connect: "1" })).toBe(false)
    expect(isFiltered({ q: "x" })).toBe(true)
    expect(isFiltered({ kind: "mcp" })).toBe(true)
    expect(isFiltered({ owner: "me" })).toBe(true)
    expect(isFiltered({ state: "active" })).toBe(true)
  })
})
