import { screen, waitFor, within } from "@testing-library/react"
import { afterEach, describe, expect, it, vi } from "vitest"

import { ApiError } from "@/api/errors"
import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture, type Partially } from "@/test/api-fixtures"
import { problem, serveApi, type Routes } from "@/test/api-routes"
import { renderAuthed } from "@/test/authed-render"
import { FakeEventSource } from "@/test/fake-event-source"
import { must } from "@/test/must"
import { ActivityStreamProvider } from "@/live/activity-stream"
import { openMenu } from "@/test/menus"

import { mergeLeftProposalStale } from "./merge-problem"
import { ProposalPage } from "./proposal-page"
import { ProposalPreviewPage } from "./proposal-preview-page"
import {
  changeRows,
  choicesFrom,
  conflictText,
  dashboardLinkOf,
  droppedText,
  mergeHint,
  movedOnlyKeys,
  movedText,
  previewedPanelIds,
  previewLinkText,
  previewNote,
  splitMoved,
  stateLine,
} from "./proposal-view"
import type { MergeConflict, Proposal, ProposalSummary } from "./queries"

const id = "p1"
const dashboardId = "d1"

const proposalSpec = {
  specVersion: "0",
  title: "Checkout",
  time: { from: "now-1h", to: "now" },
  panels: [
    {
      id: "a",
      type: "text",
      title: "Notes",
      gridPos: { x: 0, y: 0, w: 6, h: 4 },
      content: "hello",
    },
    {
      id: "b",
      type: "text",
      title: "",
      gridPos: { x: 6, y: 0, w: 6, h: 4 },
      content: "two",
    },
  ],
}

function proposal(partial: Partially<Proposal> = {}): Proposal {
  return fixture(componentSchemas.Proposal, {
    id,
    dashboard_id: dashboardId,
    title: "Add notes",
    state: "open",
    revision: 2,
    base_version: 4,
    latest_version: 4,
    summary: "",
    actor: { kind: "user", id: "u2", name: "Grace", label: "Grace" },
    created_at: "2026-12-01T10:00:00Z",
    closed_by: null,
    close_reason: null,
    merged_version: null,
    target_version: 5,
    allowed_actions: ["merge", "discard"],
    mergeability: "current",
    spec: proposalSpec,
    ...partial,
  })
}

function summary(partial: Partially<ProposalSummary>): ProposalSummary {
  return fixture(componentSchemas.ProposalSummary, {
    state: "open",
    base_version: 4,
    latest_version: 4,
    behind: false,
    closed_by: null,
    merged_version: null,
    ...partial,
  })
}

const conflict = (partial: Partial<MergeConflict>): MergeConflict => ({
  kind: "panel",
  id: "a",
  reason: "both_changed",
  message: "",
  ...partial,
})

afterEach(() => {
  vi.unstubAllGlobals()
})

describe("proposal view", () => {
  it.each([
    [
      conflict({}),
      'Panel "Notes" was changed on the dashboard and in this proposal.',
    ],
    [
      conflict({ kind: "variable", id: "env", reason: "changed_and_removed" }),
      'Variable "env" was removed on one side and changed on the other.',
    ],
    [
      conflict({ kind: "setting", id: "time" }),
      "The dashboard's time setting was changed on the dashboard and in this proposal.",
    ],
    [conflict({ reason: "invalid", message: "Bad query." }), "Bad query."],
  ])("explains a conflict", (item, text) => {
    expect(conflictText(item, "Notes")).toBe(text)
  })

  it("lists changes and conflicts by kind and label with both titles", () => {
    const rows = changeRows(
      {
        spec: proposalSpec,
        changes: [
          { kind: "setting", id: "time", change: "changed" },
          { kind: "variable", id: "env", change: "added" },
          { kind: "panel", id: "b", change: "changed" },
          { kind: "panel", id: "a", change: "changed" },
        ],
        conflicts: [
          conflict({ id: "a" }),
          conflict({ id: "gone", reason: "changed_and_removed" }),
        ],
      },
      new Map([
        ["a", "Old notes"],
        ["gone", "Removed"],
      ])
    )
    expect(
      rows.map((row) => [row.label, row.change, row.conflict !== null])
    ).toEqual([
      ["b", "changed", false],
      ["Notes", "changed", true],
      ["Removed", "conflict", true],
      ["Variable env", "added", false],
      ["Dashboard settings", "changed", false],
    ])
    expect(rows[1]).toMatchObject({
      dashboardTitle: "Old notes",
      proposalTitle: "Notes",
    })
    expect(rows[3]).toMatchObject({ dashboardTitle: null, proposalTitle: null })
  })

  it("folds panels that only moved behind the real changes", () => {
    const rows = changeRows(
      {
        spec: proposalSpec,
        changes: [
          { kind: "panel", id: "a", change: "moved" },
          { kind: "panel", id: "new", change: "added" },
          { kind: "panel", id: "b", change: "moved" },
          { kind: "panel", id: "c", change: "moved" },
        ],
        conflicts: [conflict({ id: "c" })],
      },
      new Map()
    )
    const moved = movedOnlyKeys(rows)
    expect([...moved]).toEqual(["panel:b", "panel:a"])
    expect(splitMoved(rows, moved)).toEqual({
      changed: [
        expect.objectContaining({ key: "panel:c" }),
        expect.objectContaining({ key: "panel:new" }),
      ],
      moved: [
        expect.objectContaining({ key: "panel:b" }),
        expect.objectContaining({ key: "panel:a" }),
      ],
    })
    const groups = [
      { key: "dashboard" },
      { key: "panel:a" },
      { key: "panel:new" },
    ]
    expect(splitMoved(groups, moved)).toEqual({
      changed: [{ key: "dashboard" }, { key: "panel:new" }],
      moved: [{ key: "panel:a" }],
    })
  })

  it("leaves a reordered variable out of the moved panels", () => {
    const rows = changeRows(
      {
        spec: proposalSpec,
        changes: [
          { kind: "panel", id: "a", change: "moved" },
          { kind: "variable", id: "env", change: "moved" },
          { kind: "panel", id: "new", change: "added" },
        ],
        conflicts: [],
      },
      new Map()
    )
    expect([...movedOnlyKeys(rows)]).toEqual(["panel:a"])
  })

  it("folds nothing when every change is a move", () => {
    const rows = changeRows(
      {
        spec: proposalSpec,
        changes: [
          { kind: "panel", id: "a", change: "moved" },
          { kind: "panel", id: "b", change: "moved" },
        ],
        conflicts: [],
      },
      new Map()
    )
    expect(movedOnlyKeys(rows).size).toBe(0)
  })

  it.each([
    [1, "1 panel moved"],
    [39, "39 panels moved"],
  ])("counts moved panels", (count, text) => {
    expect(movedText(count)).toBe(text)
  })

  it("turns picks into merge choices and names what is still missing", () => {
    const conflicts = [
      conflict({ id: "a" }),
      conflict({ kind: "variable", id: "env" }),
      conflict({ id: "x", reason: "invalid" }),
    ]
    expect(
      choicesFrom(conflicts, { "panel:a": "theirs", "panel:x": "ours" })
    ).toEqual({
      choices: [{ kind: "panel", id: "a", take: "theirs" }],
      missing: ["variable:env", "panel:x"],
    })
  })

  it.each([
    ["blocked", [], expect.stringContaining("cannot be merged")],
    ["current", ["panel:a"], "Choose a side for each conflict first"],
    ["current", [], null],
    [null, [], null],
  ] as const)(
    "hints why a merge cannot run yet",
    (mergeability, missing, hint) => {
      expect(mergeHint({ mergeability }, missing)).toEqual(hint)
    }
  )

  it("names the proposed changes a merge drops", () => {
    const item = {
      spec: proposalSpec,
      conflicts: [
        conflict({ id: "a" }),
        conflict({ kind: "variable", id: "env" }),
        conflict({ kind: "setting", id: "time" }),
        conflict({ id: "b", reason: "invalid" }),
      ],
    }
    expect(droppedText(item, { "panel:a": "theirs" })).toBeNull()
    expect(
      droppedText(item, {
        "panel:a": "ours",
        "variable:env": "ours",
        "setting:time": "ours",
        "panel:b": "ours",
      })
    ).toBe(
      'The proposed change to panel "Notes", variable "env", the time setting was dropped; the dashboard keeps its own.'
    )
  })

  it.each([
    [summary({}), "Open, based on version 4"],
    [
      summary({ behind: true, latest_version: 6 }),
      "Open, based on version 4. The dashboard is now at version 6.",
    ],
    [
      summary({ state: "merged", merged_version: null }),
      expect.stringContaining("Merged without a new version"),
    ],
    [summary({ state: "merged", merged_version: 5 }), "Merged as version 5"],
    [
      summary({
        state: "merged",
        merged_version: 5,
        closed_by: { kind: "user", id: "u", name: "Ada" },
      }),
      "Merged as version 5 by Ada",
    ],
    [summary({ state: "discarded" }), "Discarded"],
    [
      summary({
        state: "discarded",
        closed_by: { kind: "user", id: "u", name: "Ada" },
      }),
      "Discarded by Ada",
    ],
  ])("says where the proposal stands", (item, line) => {
    expect(stateLine(item)).toEqual(line)
  })

  it.each([
    [summary({}), { version: 4, label: "Open the dashboard at version 4" }],
    [
      summary({ state: "merged", merged_version: null }),
      { version: null, label: "Open the dashboard" },
    ],
    [
      summary({ state: "merged", merged_version: 7 }),
      { version: 7, label: "Open the dashboard at version 7" },
    ],
  ])("links to the dashboard version that matters", (item, link) => {
    expect(dashboardLinkOf(item)).toEqual(link)
  })

  it.each([
    ["merged", 5, null],
    ["open", 5, "Preview version 5"],
    ["open", null, "Preview the proposed dashboard"],
    ["discarded", null, "Preview the proposed dashboard"],
  ] as const)("names the preview link", (state, target, text) => {
    expect(previewLinkText({ state, target_version: target })).toBe(text)
  })

  it("outlines only added and changed panels in the preview", () => {
    const changes = (["added", "changed", "removed", "moved"] as const).map(
      (change, index) => ({
        id: `p${index}`,
        title: "",
        type: "stat",
        change,
        fields: [],
        comments: null,
      })
    )
    expect([...previewedPanelIds({ panel_changes: changes })]).toEqual([
      "p0",
      "p1",
    ])
  })

  it.each([
    [
      { state: "open", target_version: 5, merged_version: null, removed: 0 },
      [
        "Version 5 as this proposal would make it. Nothing is saved until someone applies it.",
      ],
    ],
    [
      { state: "open", target_version: null, merged_version: null, removed: 1 },
      [
        expect.stringContaining("The dashboard as this proposal"),
        "1 panel it removes is not shown.",
      ],
    ],
    [
      {
        state: "discarded",
        target_version: null,
        merged_version: null,
        removed: 2,
      },
      [
        expect.stringContaining("discarded"),
        "2 panels it removes are not shown.",
      ],
    ],
    [
      {
        state: "merged",
        target_version: null,
        merged_version: null,
        removed: 0,
      },
      ["This proposal was applied."],
    ],
    [
      { state: "merged", target_version: null, merged_version: 6, removed: 0 },
      ["This proposal was applied as version 6."],
    ],
  ] as const)("notes what the preview shows", ({ removed, ...item }, lines) => {
    const note = previewNote({
      ...item,
      panel_counts: { added: 0, changed: 0, removed, moved: 0 },
    })
    expect(note.filter((line) => !line.startsWith("Outlined"))).toEqual(lines)
  })

  it("knows which merge refusals mean the proposal moved on", () => {
    expect(
      mergeLeftProposalStale(new ApiError(409, "proposal_changed", ""))
    ).toBe(true)
    expect(mergeLeftProposalStale(new ApiError(403, "forbidden", ""))).toBe(
      false
    )
    expect(mergeLeftProposalStale(new Error("x"))).toBe(false)
  })
})

describe("ProposalPage", () => {
  const dashboard = {
    dashboard: {
      id: dashboardId,
      title: "Checkout",
      folder: { id: "f", title: "F" },
    },
    version: { version: 4, spec: { ...proposalSpec, panels: [] } },
  }

  function serve(routes: Routes) {
    return serveApi({
      [`GET /dashboards/${dashboardId}`]: dashboard,
      [`GET /dashboards/${dashboardId}/versions/4`]: dashboard,
      "GET /threads": {
        threads: [],
        messages: [],
        next_cursor: null,
        can_comment: true,
      },
      ...routes,
    })
  }

  it("shows the proposal, resolves its conflicts and merges it", async () => {
    let current = proposal({
      summary: "Adds a notes panel",
      changes: [{ kind: "panel", id: "a", change: "added" }],
      conflicts: [conflict({ id: "a" })],
      diff: [{ op: "add", path: "/panels/0", to: proposalSpec.panels[0] }],
    })
    const api = serve({
      [`GET /proposals/${id}`]: () => current,
      [`POST /proposals/${id}/merge`]: () => {
        current = proposal({ state: "merged", merged_version: 5 })
        return summary({
          id,
          dashboard_id: dashboardId,
          state: "merged",
          merged_version: 5,
        })
      },
    })
    const { user } = renderAuthed(<ProposalPage proposalId={id} />)
    expect(
      await screen.findByRole("heading", { name: "Add notes", level: 1 })
    ).toBeInTheDocument()
    expect(document.title).toBe("Add notes - Proposals - Observebase")
    expect(screen.getByText("Adds a notes panel")).toBeInTheDocument()
    expect(screen.getByText("Open, based on version 4")).toBeInTheDocument()
    expect(
      await screen.findByRole("link", { name: "Checkout" })
    ).toBeInTheDocument()
    await openMenu(user)
    expect(
      screen.getByRole("menuitem", { name: "Preview version 5" })
    ).toHaveAttribute("href", `/proposals/${id}/preview`)
    expect(
      screen.getByRole("menuitem", { name: "Open the dashboard at version 4" })
    ).toHaveAttribute("href", `/d/${dashboardId}?version=4`)
    await user.keyboard("{Escape}")
    expect(
      await screen.findByText("What changes from version 4")
    ).toBeInTheDocument()

    const merge = screen.getByRole("button", { name: "Merge" })
    expect(merge).toHaveAttribute("aria-disabled", "true")
    expect(
      screen.getByText("Choose a side for each conflict first")
    ).toBeInTheDocument()
    await user.click(merge)
    expect(api.calls("POST", `/proposals/${id}/merge`)).toHaveLength(0)

    const sides = screen.getByRole("radiogroup", { name: "Notes" })
    await user.click(
      within(sides).getByRole("radio", { name: "Keep the dashboard's" })
    )
    await user.click(screen.getByRole("button", { name: "Merge" }))
    await waitFor(() =>
      expect(api.calls("POST", `/proposals/${id}/merge`)[0]?.body).toEqual({
        revision: 2,
        choices: [{ kind: "panel", id: "a", take: "ours" }],
      })
    )
    expect(await screen.findByText("Merged as version 5")).toBeInTheDocument()
    expect(
      screen.queryByRole("button", { name: "Merge" })
    ).not.toBeInTheDocument()
  })

  it("shows why a merge was refused and reloads a proposal that moved on", async () => {
    let revision = 2
    const api = serve({
      [`GET /proposals/${id}`]: () => proposal({ revision, conflicts: [] }),
      [`POST /proposals/${id}/merge`]: () => {
        revision = 3
        return Response.json(
          { error: "changed", code: "proposal_changed", revision: 3 },
          { status: 409 }
        )
      },
    })
    const { user } = renderAuthed(<ProposalPage proposalId={id} />)
    await user.click(await screen.findByRole("button", { name: "Merge" }))
    expect(
      await screen.findByText(
        "This proposal has a newer revision. Review it and merge again."
      )
    ).toBeInTheDocument()
    await waitFor(() =>
      expect(api.calls("GET", `/proposals/${id}`).length).toBeGreaterThan(1)
    )
    expect(api.calls("POST", `/proposals/${id}/merge`)[0]?.body).toEqual({
      revision: 2,
    })
  })

  it("lets its author discard it with a reason", async () => {
    let current = proposal({ allowed_actions: ["discard"] })
    const api = serve({
      [`GET /proposals/${id}`]: () => current,
      [`POST /proposals/${id}/discard`]: () => {
        current = proposal({
          state: "discarded",
          closed_by: { kind: "user", id: "u1", name: "Ada" },
          close_reason: "Not needed",
        })
        return summary({ id, state: "discarded" })
      },
    })
    const { user } = renderAuthed(<ProposalPage proposalId={id} />)
    expect(
      await screen.findByText(/You can discard this one because you opened it/)
    ).toBeInTheDocument()
    expect(
      screen.queryByRole("button", { name: "Merge" })
    ).not.toBeInTheDocument()
    await user.click(screen.getByRole("button", { name: "Discard" }))
    const dialog = await screen.findByRole("alertdialog")
    await user.type(
      within(dialog).getByLabelText("Reason (optional)"),
      " Not needed "
    )
    await user.click(within(dialog).getByRole("button", { name: "Discard" }))
    await waitFor(() =>
      expect(api.calls("POST", `/proposals/${id}/discard`)[0]?.body).toEqual({
        reason: "Not needed",
      })
    )
    expect(await screen.findByText("Discarded by Ada")).toBeInTheDocument()
    expect(screen.getByText("Reason: Not needed")).toBeInTheDocument()
  })

  it("keeps the discard dialog open with the refusal", async () => {
    serve({
      [`GET /proposals/${id}`]: proposal({ allowed_actions: ["discard"] }),
      [`POST /proposals/${id}/discard`]: problem(
        403,
        "forbidden",
        "You cannot discard this."
      ),
    })
    const { user } = renderAuthed(<ProposalPage proposalId={id} />)
    await user.click(await screen.findByRole("button", { name: "Discard" }))
    const dialog = await screen.findByRole("alertdialog")
    await user.click(within(dialog).getByRole("button", { name: "Discard" }))
    expect(
      await within(dialog).findByText("You cannot discard this.")
    ).toBeInTheDocument()
    await user.click(within(dialog).getByRole("button", { name: "Cancel" }))
    await waitFor(() =>
      expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument()
    )
  })

  it("follows the proposal when someone else closes it", async () => {
    vi.stubGlobal("EventSource", FakeEventSource)
    FakeEventSource.instances = []
    let current = proposal({ conflicts: [] })
    const api = serve({ [`GET /proposals/${id}`]: () => current })
    renderAuthed(
      <ActivityStreamProvider>
        <ProposalPage proposalId={id} />
      </ActivityStreamProvider>
    )
    expect(
      await screen.findByRole("button", { name: "Merge" })
    ).toBeInTheDocument()
    current = proposal({ state: "merged", merged_version: 5 })
    const stream = must(FakeEventSource.open()[0])
    stream.emit("ready")
    stream.emit(
      "activity",
      fixture(componentSchemas.ActivityEvent, {
        seq: 9,
        type: "proposal.merged",
        target: { kind: "proposal", id: "other" },
        actor: { kind: "user", id: "u3", name: "Lin", label: "Lin" },
      })
    )
    stream.emit(
      "activity",
      fixture(componentSchemas.ActivityEvent, {
        seq: 10,
        type: "proposal.merged",
        target: { kind: "proposal", id },
        actor: { kind: "user", id: "u3", name: "Lin", label: "Lin" },
      })
    )
    expect(await screen.findByText("Merged as version 5")).toBeInTheDocument()
    expect(
      screen.queryByRole("button", { name: "Merge" })
    ).not.toBeInTheDocument()
    expect(api.calls("GET", `/proposals/${id}`)).toHaveLength(2)
  })

  it.each([
    ["merge", "Merge", "merged"],
    ["discard", "Discard", "discarded"],
  ] as const)(
    "says the proposal was already closed when a %s is refused",
    async (action, button, closedAs) => {
      let current = proposal({ conflicts: [] })
      serve({
        [`GET /proposals/${id}`]: () => current,
        [`POST /proposals/${id}/${action}`]: () => {
          current = proposal({
            state: closedAs,
            merged_version: closedAs === "merged" ? 5 : null,
          })
          return problem(409, "invalid_transition", "not open")
        },
      })
      const { user } = renderAuthed(<ProposalPage proposalId={id} />)
      await user.click(await screen.findByRole("button", { name: button }))
      if (action === "discard") {
        const dialog = await screen.findByRole("alertdialog")
        await user.click(within(dialog).getByRole("button", { name: button }))
      }
      expect(
        await screen.findByText("This proposal is already closed.")
      ).toBeInTheDocument()
      await waitFor(() =>
        expect(
          screen.queryByRole("button", { name: button })
        ).not.toBeInTheDocument()
      )
      expect(
        screen.getByText("This proposal is already closed.")
      ).toBeInTheDocument()
    }
  )

  it("tells a reader who cannot act who merges", async () => {
    serve({
      [`GET /proposals/${id}`]: proposal({
        allowed_actions: [],
        mergeability: "blocked",
        changes: [],
      }),
    })
    renderAuthed(<ProposalPage proposalId={id} />)
    expect(
      await screen.findByText(
        "Only someone who can edit this dashboard can merge a proposal."
      )
    ).toBeInTheDocument()
    expect(
      screen.getByText(
        "This proposal changes nothing on the current dashboard."
      )
    ).toBeInTheDocument()
  })

  it("says when the proposal does not exist and retries other failures", async () => {
    serve({ [`GET /proposals/${id}`]: problem(404, "not_found") })
    renderAuthed(<ProposalPage proposalId={id} />)
    expect(
      await screen.findByRole("heading", { name: "Proposal not found" })
    ).toBeInTheDocument()
  })

  it("offers a retry when the proposal cannot load", async () => {
    let fail = true
    serve({
      [`GET /proposals/${id}`]: () =>
        fail ? problem(500, "internal") : proposal(),
    })
    const { user } = renderAuthed(<ProposalPage proposalId={id} />)
    expect(
      await screen.findByText("Could not load this proposal")
    ).toBeInTheDocument()
    fail = false
    await user.click(screen.getByRole("button", { name: /Try again|Retry/ }))
    expect(
      await screen.findByRole("heading", { name: "Add notes", level: 1 })
    ).toBeInTheDocument()
  })
})

describe("ProposalPreviewPage", () => {
  it("shows the dashboard the proposal would make", async () => {
    serveApi({
      [`GET /proposals/${id}`]: proposal({
        panel_counts: { added: 1, changed: 0, removed: 1, moved: 0 },
        panel_changes: [
          {
            id: "a",
            title: "Notes",
            type: "text",
            change: "added",
            fields: [],
            comments: null,
          },
        ],
      }),
    })
    renderAuthed(<ProposalPreviewPage proposalId={id} />)
    expect(
      await screen.findByRole("heading", { name: "Add notes" })
    ).toBeInTheDocument()
    expect(document.title).toBe("Add notes - Preview - Observebase")
    expect(
      screen.getByText("1 panel it removes is not shown.")
    ).toBeInTheDocument()
    expect(
      screen.getByRole("link", { name: "Back to the proposal" })
    ).toHaveAttribute("href", `/proposals/${id}`)
  })

  it.each([
    [problem(404, "not_found"), "Proposal not found"],
    [problem(500, "internal"), "Could not load this proposal"],
  ])("explains a preview that cannot load", async (reply, text) => {
    serveApi({ [`GET /proposals/${id}`]: reply })
    renderAuthed(<ProposalPreviewPage proposalId={id} />)
    expect(await screen.findByText(text)).toBeInTheDocument()
  })
})
