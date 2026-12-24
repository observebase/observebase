import { describe, expect, it } from "vitest"

import { parseRunPageSearch, runPageSearchOf } from "./run-page-search"

describe("the run page's tab in the address", () => {
  it("keeps Trace and Evidence and leaves Thread out", () => {
    expect(runPageSearchOf("trace")).toEqual({ tab: "trace" })
    expect(runPageSearchOf("evidence")).toEqual({ tab: "evidence" })
    expect(runPageSearchOf("thread")).toEqual({})
  })

  it("reads a kept tab back and drops anything else", () => {
    expect(parseRunPageSearch({ tab: "trace" })).toEqual({ tab: "trace" })
    expect(parseRunPageSearch({ tab: "evidence" })).toEqual({ tab: "evidence" })
    expect(parseRunPageSearch({ tab: "thread" })).toEqual({})
    expect(parseRunPageSearch({ tab: "logs" })).toEqual({})
    expect(parseRunPageSearch({})).toEqual({})
  })
})
