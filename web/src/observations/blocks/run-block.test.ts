import { describe, expect, it } from "vitest"

import { isQuietRun, quietRunText } from "./run-block"

describe("a quiet run in an observation", () => {
  it("is a finished run that found no incident and cites nothing", () => {
    expect(isQuietRun(true, [], { no_incident: true })).toBe(true)
    expect(isQuietRun(true, [], { no_incident: false })).toBe(false)
    expect(isQuietRun(false, [], { no_incident: true })).toBe(false)
    expect(isQuietRun(true, ["b1"], { no_incident: true })).toBe(false)
    expect(isQuietRun(true, [], undefined)).toBe(false)
  })

  it("reads as the finding's title, or as nothing to report without one", () => {
    expect(quietRunText({ title: " Deploy check: no break " })).toBe(
      "Deploy check: no break"
    )
    expect(quietRunText({ title: "" })).toBe("nothing to report")
    expect(quietRunText(undefined)).toBe("nothing to report")
  })
})
