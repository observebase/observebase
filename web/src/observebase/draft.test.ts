import { describe, expect, it } from "vitest"

import { ApiError } from "@/api/errors"

import {
  changedText,
  discardDraftErrorText,
  draftConflictText,
  draftOutcome,
  keptText,
  saveDraftErrorText,
  saveDraftLabel,
  savedDraftText,
  showsEndedDraft,
} from "./draft"

type RunDraft = NonNullable<Parameters<typeof draftOutcome>[0]["draft"]>

function draft(patch: Partial<RunDraft> = {}): RunDraft {
  return {
    state: "open",
    summary: "Latency panel shows p99",
    carried_to: null,
    version: null,
    proposal_id: null,
    ...patch,
  }
}

const titles = new Map([
  ["p1", "Latency"],
  ["p2", "Errors"],
])

describe("saving a draft", () => {
  it.each([
    ["version", "Save as version 5"],
    ["proposal", "Propose changes"],
    [null, null],
  ] as const)("labels saving for %s", (canSave, label) => {
    expect(saveDraftLabel(canSave, 4)).toBe(label)
  })

  it("says what a save did", () => {
    expect(
      savedDraftText({
        dashboard_id: "d1",
        version: 5,
        url: "",
        replayed: false,
      })
    ).toBe("Saved as version 5")
    expect(
      savedDraftText({
        dashboard_id: "d1",
        proposal_id: "p1",
        url: "",
        replayed: false,
      })
    ).toBe("Proposed for an editor to merge")
  })
})

describe("draftOutcome", () => {
  it("reads nothing for a run without a draft", () => {
    expect(draftOutcome({ state: "succeeded", draft: null })).toBeNull()
    expect(draftOutcome({ state: "succeeded" })).toBeNull()
  })

  it.each([
    [
      "succeeded",
      draft(),
      { kind: "open", text: "Changed, not saved: Latency panel shows p99" },
    ],
    ["failed", draft(), { kind: "kept", text: keptText }],
    ["canceled", draft(), { kind: "kept", text: keptText }],
    [
      "succeeded",
      draft({ state: "carried", carried_to: "r2" }),
      { kind: "carried", text: "Changed, continued in a later step" },
    ],
    [
      "succeeded",
      draft({ state: "saved", version: 5 }),
      { kind: "saved", text: "Saved as version 5", version: 5 },
    ],
    [
      "succeeded",
      draft({ state: "proposed", proposal_id: "p9" }),
      { kind: "proposed", text: "Proposed", proposalId: "p9" },
    ],
    [
      "succeeded",
      draft({ state: "discarded" }),
      { kind: "discarded", text: "Discarded" },
    ],
  ] as const)("reads a %s run with %j", (state, held, outcome) => {
    expect(draftOutcome({ state, draft: held })).toEqual(outcome)
  })

  it("drops the colon when the draft has no summary", () => {
    expect(changedText("  ")).toBe("Changed, not saved")
  })
})

describe("draft problems", () => {
  it("names the panels a newer version also changed", () => {
    expect(
      draftConflictText(
        [
          { kind: "panel", id: "p1", reason: "both_changed", message: "" },
          { kind: "panel", id: "p2", reason: "both_changed", message: "" },
          { kind: "panel", id: "p3", reason: "invalid", message: "" },
          { kind: "variable", id: "env", reason: "both_changed", message: "" },
        ],
        titles
      )
    ).toBe(
      'The dashboard changed since these changes started, in "Latency", "Errors", "p3" and the variable env. Your changes are kept.'
    )
    expect(draftConflictText([], titles)).toBe(
      "The dashboard changed since these changes started. Your changes are kept."
    )
  })

  it("reads a version conflict on save from its conflicts", () => {
    const conflict = new ApiError(
      409,
      "version_conflict",
      "x",
      [],
      6,
      undefined,
      undefined,
      [{ kind: "setting", id: "time", reason: "both_changed", message: "" }]
    )
    expect(saveDraftErrorText(conflict, titles)).toBe(
      "The dashboard changed since these changes started, in the dashboard settings. Your changes are kept."
    )
  })

  it.each([
    [
      new ApiError(409, "build_running", "x"),
      "A follow-up is still working on these changes.",
    ],
    [
      new ApiError(404, "not_found", "x"),
      "These changes were already saved or discarded.",
    ],
    [new Error("x"), "The changes could not be saved."],
  ])("explains a failed save %#", (error, text) => {
    expect(saveDraftErrorText(error, titles)).toBe(text)
  })

  it.each([
    [
      new ApiError(409, "not_a_draft", "x"),
      "These changes were already saved or discarded.",
    ],
    [
      new ApiError(404, "not_found", "x"),
      "These changes were already saved or discarded.",
    ],
    [new Error("x"), "The changes could not be discarded."],
  ])("explains a failed discard %#", (error, text) => {
    expect(discardDraftErrorText(error)).toBe(text)
  })
})

describe("showsEndedDraft", () => {
  it.each([
    [{ id: "r0", dashboard_id: "d1", draft: draft() }, true],
    [{ id: "r1", dashboard_id: "d1", draft: draft() }, false],
    [{ id: "r0", dashboard_id: "d2", draft: draft() }, false],
    [
      { id: "r0", dashboard_id: "d1", draft: draft({ state: "carried" }) },
      false,
    ],
    [{ id: "r0", dashboard_id: "d1", draft: null }, false],
    [undefined, false],
  ])("knows whether %j still shows a draft that r1 holds", (run, ended) => {
    expect(showsEndedDraft(run, "d1", "r1")).toBe(ended)
  })
})
