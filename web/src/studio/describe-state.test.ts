import { describe, expect, it } from "vitest"

import {
  changedLine,
  maxDescribeLength,
  redraftText,
  requestProblem,
} from "./describe-state"
import { triggerSentence } from "./trigger-text"

const every = {
  kind: "schedule",
  schedule: { interval_seconds: 3600 },
} as const

describe("what a revision says it changed", () => {
  it("is empty for a first draft and names each moved field otherwise", () => {
    expect(changedLine({ changed: [] })).toBe("")
    expect(
      changedLine({ changed: ["instructions", "triggers", "budget"] })
    ).toBe("Changed: brief, triggers, budget")
    expect(changedLine({ changed: ["tell", "model"] })).toBe(
      "Changed: who to tell, model"
    )
  })
})

describe("a request to draft", () => {
  it("must say something and fit the server's limit", () => {
    expect(requestProblem("  ")).toBe("Say what the agent should watch first.")
    expect(requestProblem("watch checkout")).toBeNull()
    expect(requestProblem("a".repeat(maxDescribeLength))).toBeNull()
    expect(requestProblem("a".repeat(maxDescribeLength + 1))).toBe(
      `Use at most ${maxDescribeLength} characters.`
    )
  })
})

describe("a trigger that is not saved yet", () => {
  it("reads as the same sentence a saved one does", () => {
    expect(triggerSentence(every, () => "")).toBe("Every hour")
    expect(
      triggerSentence(
        {
          kind: "event",
          event: { types: ["observation.created"], folder_id: "f1" },
        },
        () => "Checkout"
      )
    ).toContain("in Checkout")
  })
})

describe("redraftText", () => {
  it("joins every request so the change is drafted again in one call", () => {
    expect(redraftText(["Add a p95 trigger", "Spend less"])).toEqual({
      text: "Add a p95 trigger\nSpend less",
      truncated: false,
    })
  })

  it("keeps only the last request when all of them would be too long", () => {
    const long = "x".repeat(maxDescribeLength - 5)
    expect(redraftText([long, "Spend less"])).toEqual({
      text: "Spend less",
      truncated: true,
    })
  })
})
