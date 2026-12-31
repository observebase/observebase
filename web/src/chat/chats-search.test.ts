import { describe, expect, it } from "vitest"

import { parseChatsSearch } from "./chats-search"

describe("parseChatsSearch", () => {
  it("keeps only the archived state", () => {
    expect(parseChatsSearch({ state: "archived" }).state).toBe("archived")
    expect(parseChatsSearch({ state: "open" }).state).toBeUndefined()
  })

  it("drops the filters of an old link", () => {
    const parsed = parseChatsSearch({
      q: "slow",
      about: "dashboard",
      visibility: "shared",
    })
    expect(parsed.q).toBe("slow")
    expect(parsed).not.toHaveProperty("about")
    expect(parsed).not.toHaveProperty("visibility")
  })
})
