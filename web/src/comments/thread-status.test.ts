import { describe, expect, it } from "vitest"

import { threadStatusChange } from "./thread-status"

describe("threadStatusChange", () => {
  it("offers what the server allows", () => {
    expect(
      threadStatusChange({
        allowed_actions: ["reply", "resolve"],
        revision: null,
      })
    ).toBe("resolved")
    expect(
      threadStatusChange({ allowed_actions: ["reopen"], revision: null })
    ).toBe("open")
    expect(
      threadStatusChange({ allowed_actions: ["reply"], revision: null })
    ).toBeNull()
  })

  it("offers nothing while the thread's request runs", () => {
    expect(
      threadStatusChange({
        allowed_actions: ["resolve"],
        revision: { id: "r1", status: "running" },
      })
    ).toBeNull()
    expect(
      threadStatusChange({
        allowed_actions: ["resolve"],
        revision: { id: "r1", status: "succeeded" },
      })
    ).toBe("resolved")
  })
})
