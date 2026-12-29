import { describe, expect, it } from "vitest"

import {
  applyHint,
  applyLabel,
  applyState,
  type ApplyState,
} from "./proposal-model"

describe("proposals", () => {
  it.each<[number | null, string]>([
    [null, "Apply"],
    [4, "Apply as version 4"],
  ])("labels applying to version %s", (target, label) => {
    expect(applyLabel({ target_version: target })).toBe(label)
  })

  it.each([
    ["behind_conflicting", /^The dashboard changed since this proposal/],
    ["blocked", /cannot merge onto/],
    ["current", null],
  ] as const)("hints why %s blocks applying", (mergeability, hint) => {
    const text = applyHint({ mergeability })
    if (hint === null) expect(text).toBeNull()
    else expect(text).toMatch(hint)
  })

  it.each<[Partial<Parameters<typeof applyState>[0]>, ApplyState]>([
    [
      { state: "merged", merged_version: 5 },
      { kind: "closed", text: "Applied as version 5" },
    ],
    [
      { state: "merged", merged_version: null },
      { kind: "closed", text: "Applied" },
    ],
    [{ state: "discarded" }, { kind: "closed", text: "Discarded" }],
    [
      { state: "open", allowed_actions: ["discard"] },
      { kind: "closed", text: "Waiting for an Editor" },
    ],
    [{ state: "open", mergeability: "behind_conflicting" }, { kind: "review" }],
    [{ state: "open" }, { kind: "apply", label: "Apply as version 4" }],
  ])("reads a proposal in state %j as %j", (partial, expected) => {
    expect(
      applyState({
        state: "open",
        merged_version: null,
        allowed_actions: ["merge", "discard"],
        target_version: 4,
        mergeability: "current",
        ...partial,
      })
    ).toEqual(expected)
  })
})
