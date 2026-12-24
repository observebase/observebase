import { describe, expect, it } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture, type Partially } from "@/test/api-fixtures"

import {
  applyHint,
  applyLabel,
  applyState,
  type ApplyState,
  panelCountParts,
  proposalPreview,
  proposalView,
  queryCheckText,
  removalText,
  specDiffHeader,
  versionStepText,
  waitingStatus,
  waitsForEditors,
} from "./proposal-model"

type Proposal = ReturnType<typeof componentSchemas.Proposal.parse>
type Change = Proposal["panel_changes"][number]

const ada = { kind: "user" as const, id: "ada", name: "Ada" }
const lin = { kind: "user" as const, id: "lin", name: "Lin" }

function proposal(patch: Partially<Proposal>): Proposal {
  return fixture(componentSchemas.Proposal, {
    state: "open",
    author: ada,
    awaits: "requester",
    waiting_for: null,
    allowed_actions: ["merge"],
    closed_by: null,
    merged_version: null,
    target_version: 4,
    latest_version: 3,
    base_version: 3,
    spec: { panels: [] },
    panel_changes: [],
    diff: [],
    ...patch,
  })
}

function change(
  id: string,
  kind: Change["change"],
  patch: Partial<Change> = {}
): Change {
  return {
    id,
    title: id.toUpperCase(),
    type: "timeseries",
    change: kind,
    fields: [],
    comments: null,
    ...patch,
  }
}

describe("proposals", () => {
  it("counts the panels a proposal touches", () => {
    expect(
      panelCountParts({ added: 1, changed: 2, removed: 0, moved: 1 })
    ).toEqual([
      { kind: "added", text: "1 panel added" },
      { kind: "changed", text: "2 panels changed" },
      { kind: "moved", text: "1 panel moved" },
    ])
  })

  it.each([
    [{ target_version: null }, null],
    [{ state: "merged" }, "version 4"],
    [{}, "version 3 → 4"],
  ] as const)("words the version step %j", (patch, text) => {
    expect(versionStepText(proposal(patch))).toBe(text)
  })

  it.each([
    [{ title: "Errors", comments: null }, "This removes the panel “Errors”."],
    [{ title: "", comments: 0 }, "This removes the panel “p1”."],
    [
      { title: "Errors", comments: 2 },
      "This removes the panel “Errors” and its 2 comments. They stay in version 3.",
    ],
  ])("explains a removal %j", (patch, text) => {
    expect(removalText({ id: "p1", ...patch }, 3)).toBe(text)
  })

  it.each<[Partially<Proposal>, string, ReturnType<typeof proposalView>]>([
    [
      { state: "merged", merged_version: 5 },
      "ada",
      { status: "Applied as version 5", tone: "ok", note: null },
    ],
    [{ state: "merged" }, "ada", { status: "Applied", tone: "ok", note: null }],
    [
      { state: "discarded", awaits: "editors", closed_by: ada },
      "ada",
      {
        status: "Withdrawn",
        tone: "none",
        note: "Nothing changed on the dashboard.",
      },
    ],
    [
      { state: "discarded", awaits: "editors", closed_by: lin },
      "ada",
      {
        status: "Discarded",
        tone: "none",
        note: "Nothing changed on the dashboard.",
      },
    ],
    [
      { state: "open" },
      "ada",
      {
        status: "Proposal ready",
        tone: "warning",
        note: null,
      },
    ],
    [
      { waiting_for: { kind: "editors", user: lin } },
      "ada",
      {
        status: "Waiting for Lin",
        tone: "warning",
        note: "The proposal went to Lin, its editor, and to their Inbox.",
      },
    ],
    [
      { waiting_for: { kind: "editors", user: null }, allowed_actions: [] },
      "ada",
      {
        status: "Waiting for an editor",
        tone: "warning",
        note: "You can comment on API but not edit it, so the proposal went to its editors and to their Inbox.",
      },
    ],
    [
      { waiting_for: { kind: "editors", user: null } },
      "lin",
      { status: "Waiting for an editor", tone: "warning", note: null },
    ],
  ])("shows a proposal %j to %s", (patch, viewer, view) => {
    expect(proposalView(proposal(patch), viewer, "API")).toEqual(view)
  })

  it("says who a proposal waits for and how its queries checked", () => {
    expect(
      proposalView(
        proposal({
          waiting_for: { kind: "editors", user: null },
          allowed_actions: [],
        }),
        "ada"
      ).note
    ).toMatch(/^You can comment on this dashboard/)
    expect(
      waitingStatus(
        proposal({
          state: "merged",
          waiting_for: { kind: "editors", user: null },
        })
      )
    ).toBeNull()
    expect(
      waitsForEditors(
        proposal({ waiting_for: { kind: "editors", user: null } })
      )
    ).toBe(true)
    expect(waitsForEditors(proposal({}))).toBe(false)
    expect(queryCheckText(null)).toBeNull()
    expect(
      queryCheckText({ checked_panels: 0, panels_with_data: 0 })
    ).toBeNull()
    expect(queryCheckText({ checked_panels: 3, panels_with_data: 2 })).toBe(
      "Every new query ran once before the proposal was made: 2 of 3 returned data."
    )
  })

  it.each([
    [
      { base_version: 3, target_version: 4 },
      "Checkout API",
      "ObserveSpec · checkout-api · v3 → v4",
    ],
    [
      { base_version: 3, target_version: null },
      undefined,
      "ObserveSpec · dashboard · v3",
    ],
  ] as const)("heads the spec diff %j", (patch, title, text) => {
    expect(specDiffHeader(patch, title)).toBe(text)
  })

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

  it("previews changed panels first and folds unchanged ones past the limit", () => {
    const preview = proposalPreview(
      proposal({
        target_version: 4,
        spec: {
          panels: [
            { id: "a", title: "Errors", type: "timeseries" },
            {
              id: "row",
              type: "row",
              panels: [{ id: "b", title: "Latency", type: "timeseries" }],
            },
            { id: "c", title: "", type: "stat" },
            { id: "d", title: "Saturation", type: "gauge" },
            { id: "e", type: "text" },
            "junk",
          ],
        },
        panel_changes: [
          change("a", "changed", {
            fields: ["title", "thresholds", "unit", "queries"],
          }),
          change("b", "added"),
          change("c", "changed", { fields: ["thresholds"] }),
          change("gone", "removed", { title: "" }),
        ],
        diff: [
          {
            op: "replace",
            path: "/panels/a/title",
            from: "Old errors",
            to: "Errors",
          },
          {
            op: "add",
            path: "/panels/a/thresholds/1",
            to: { value: 90, color: "red" },
          },
          { op: "add", path: "/panels/c/thresholds", to: "not a step" },
        ],
      }),
      4
    )
    expect(preview.tiles).toEqual([
      {
        id: "a",
        title: "Errors",
        change: "changed",
        note: "Renamed from “Old errors”; threshold 90 added; unit and queries changed",
      },
      { id: "b", title: "Latency", change: "added", note: null },
      { id: "c", title: "c", change: "changed", note: "Thresholds changed" },
      {
        id: "gone",
        title: "gone",
        change: "removed",
        note: "Not in version 4",
      },
    ])
    expect(preview.unchanged).toBe(2)
  })

  it("previews unchanged panels while there is room", () => {
    const preview = proposalPreview(
      proposal({
        target_version: null,
        spec: {
          panels: [
            { id: "a", title: "A", type: "stat" },
            { id: "b", title: "B", type: "stat" },
          ],
        },
        panel_changes: [
          change("b", "moved"),
          change("z", "removed"),
          change("b2", "changed", { fields: [] }),
        ],
        diff: [
          {
            op: "add",
            path: "/panels/b/thresholds",
            to: [{ value: 1 }, { value: 2 }],
          },
        ],
      })
    )
    expect(preview).toEqual({
      tiles: [
        { id: "a", title: "A", change: null, note: null },
        { id: "b", title: "B", change: "moved", note: null },
        { id: "z", title: "Z", change: "removed", note: null },
      ],
      unchanged: 0,
    })
  })
})
