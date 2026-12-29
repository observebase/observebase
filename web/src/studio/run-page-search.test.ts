import { describe, expect, it } from "vitest"

import { parseRunPageSearch } from "./run-page-search"

describe("the run page's tab in the address", () => {
  it("reads a kept tab back and drops anything else", () => {
    expect(parseRunPageSearch({ tab: "trace" })).toEqual({ tab: "trace" })
    expect(parseRunPageSearch({ tab: "evidence" })).toEqual({ tab: "evidence" })
    expect(parseRunPageSearch({ tab: "thread" })).toEqual({})
    expect(parseRunPageSearch({ tab: "logs" })).toEqual({})
    expect(parseRunPageSearch({})).toEqual({})
  })

  it("keeps the run that a question is about, if it can be one", () => {
    expect(parseRunPageSearch({ tab: "trace", about: "r1" })).toEqual({
      tab: "trace",
      about: "r1",
    })
    expect(parseRunPageSearch({ about: "not a run" })).toEqual({})
  })
})
