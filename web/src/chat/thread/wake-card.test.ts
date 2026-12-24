import { describe, expect, it } from "vitest"

import { tellText } from "./wake-card"

const run = (state: string) => ({ id: "r1", state })

describe("tellText", () => {
  it("names who a woken run told when its finding reports something", () => {
    expect(
      tellText(["admin", "On call"], {
        root_kind: "wake",
        run: run("succeeded"),
        finding: { title: "Errors up", no_incident: false },
      })
    ).toBe("Told admin, On call")
  })

  it("says no one was told when the finding reports nothing wrong", () => {
    expect(
      tellText(["admin"], {
        root_kind: "wake",
        run: run("succeeded"),
        finding: { title: "All quiet", no_incident: true },
      })
    ).toBe("No one, nothing to report")
  })

  it("says no one was told when a woken run ended without a finding", () => {
    expect(
      tellText(["admin"], {
        root_kind: "wake",
        run: run("failed"),
        finding: null,
      })
    ).toBe("No one, nothing to report")
  })

  it("says who it tells while a woken run is still working", () => {
    expect(
      tellText(["admin"], {
        root_kind: "wake",
        run: run("running"),
        finding: null,
      })
    ).toBe("Tells admin if it finds something")
  })

  it("says Run now tells no one", () => {
    expect(
      tellText(["admin"], {
        root_kind: "system",
        run: run("succeeded"),
        finding: { title: "Errors up", no_incident: false },
      })
    ).toBe("No one, started by Run now")
  })

  it("shows nothing for an agent that tells no one", () => {
    expect(
      tellText([], { root_kind: "wake", run: run("succeeded"), finding: null })
    ).toBeNull()
  })
})
