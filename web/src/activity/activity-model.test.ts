import { MutationObserver, QueryClient } from "@tanstack/react-query"
import { afterEach, describe, expect, it } from "vitest"

import { ApiError } from "@/api/errors"
import { componentSchemas } from "@/api/schema.zod.gen"
import type { Chat } from "@/chat/chats-queries"
import type { VersionMeta } from "@/history/use-version-history"
import type { ProposalSummary } from "@/proposals/queries"
import type { Revision } from "@/revisions/queries"
import { fixture, type Partially } from "@/test/api-fixtures"

import {
  useActivityStore,
  unusableChat,
  watchPostedDrafts,
} from "./activity-store"
import { clientNameFrom } from "./client-name"
import { claudeCodePrompt, commentsListCommand } from "./copy-prompt"
import { dayLabel, nextDayStart, withDayBreaks } from "./day-label"
import { withoutEditor } from "./editor-entry"
import { leavesDraft, type DraftLocation } from "./leaves-draft"
import { proposalStateText } from "./proposal-state"
import {
  buildTimeline,
  currentStep,
  cutAtLoaded,
  filterTimeline,
  firstNewVersion,
  latestOf,
  type RunningRequest,
} from "./timeline-model"

function revision(partial: Partially<Revision>): Revision {
  return fixture(componentSchemas.Revision, {
    id: "r1",
    dashboard_id: "d1",
    comment_id: null,
    panel_id: null,
    base_version: 3,
    status: "succeeded",
    result_version: null,
    error: null,
    redacted: false,
    started_at: null,
    finished_at: null,
    created_at: "2026-12-04T10:00:00Z",
    ...partial,
  })
}

function version(n: number, partial: Partially<VersionMeta> = {}): VersionMeta {
  return fixture(componentSchemas.VersionMeta, {
    version: n,
    merged_proposal_id: null,
    created_at: "2026-12-04T11:00:00Z",
    ...partial,
  })
}

function proposal(partial: Partially<ProposalSummary>): ProposalSummary {
  return fixture(componentSchemas.ProposalSummary, {
    id: "p1",
    state: "open",
    merged_version: null,
    created_at: "2026-12-04T12:00:00Z",
    ...partial,
  })
}

const running: RunningRequest = {
  id: "i1",
  status: "running",
  dashboard_id: "d1",
  panel_id: null,
  created_at: "2026-12-04T08:00:00Z",
  started_at: "2026-12-04T08:00:05Z",
}

describe("currentStep", () => {
  const at = (s: number) => `2026-12-04T10:00:${String(s).padStart(2, "0")}Z`

  it.each([
    [[], 0],
    [
      [
        { attempt: 1, at: at(1) },
        { attempt: 1, at: at(2) },
      ],
      2,
    ],
    [
      [
        { attempt: 1, at: at(1) },
        { attempt: 2, at: at(2) },
        { attempt: 2, at: at(3) },
      ],
      2,
    ],
    [
      [
        { attempt: 1, at: at(5) },
        { attempt: 1, at: at(2) },
      ],
      1,
    ],
  ])("counts the steps of the latest attempt in %j as %i", (steps, step) => {
    expect(currentStep(steps)).toBe(step)
  })
})

describe("buildTimeline", () => {
  it("orders every kind of entry by time and kind", () => {
    const annotation = fixture(componentSchemas.Annotation, {
      id: "a1",
      panel_id: "p1",
      created_at: "2026-12-04T12:00:00Z",
    })
    const finding = fixture(componentSchemas.Finding, {
      id: "f1",
      created_at: "2026-12-04T12:00:00Z",
    })
    const merged = proposal({ id: "p2", state: "merged" })
    const entries = buildTimeline({
      requests: [
        revision({ id: "r1", status: "running" }),
        revision({ id: "r2", comment_id: "t1" }),
        revision({ id: "r3", base_version: null }),
        revision({ id: "r4", started_at: "nonsense", status: "queued" }),
      ],
      versions: [
        version(5, { merged_proposal_id: "p2", created_at: "bad" }),
        version(4, { created_at: "bad", merged_proposal_id: "p9" }),
      ],
      imported: {
        record: fixture(componentSchemas.ImportRecord, {
          created_at: "2026-12-04T07:00:00Z",
        }),
        unverified: [],
      },
      investigations: [running, { ...running, id: "i2", status: "failed" }],
      findings: [finding],
      proposals: [
        proposal({}),
        merged,
        proposal({ id: "p3", state: "discarded" }),
      ],
      annotations: [annotation],
    })
    expect(entries.map((entry) => entry.key)).toEqual([
      "running:r4",
      "version:4",
      "version:5",
      "import",
      "running:i1",
      "request:r1",
      "request:r4",
      "running:r1",
      "proposal:p1",
      "annotation:a1",
      "finding:f1",
    ])
    const [, v4, v5] = entries
    expect(v4?.kind === "version" && v4.proposal).toBeNull()
    expect(v5?.kind === "version" && v5.proposal?.id).toBe("p2")
  })

  it("starts a running entry just after the request it belongs to", () => {
    const [entry] = buildTimeline({
      requests: [],
      versions: [],
      investigations: [{ ...running, started_at: null }],
    })
    expect(entry?.at).toBe("2026-12-04T08:00:00.001Z")
  })
})

describe("cutAtLoaded", () => {
  const entries = buildTimeline({
    requests: [],
    versions: [
      version(3, { created_at: "2026-12-04T12:00:00Z" }),
      version(2, { created_at: "2026-12-03T12:00:00Z" }),
    ],
    findings: [
      fixture(componentSchemas.Finding, {
        id: "f1",
        created_at: "2026-12-02T12:00:00Z",
      }),
    ],
  })
  const keys = (shown: readonly { key: string }[]) =>
    shown.map((entry) => entry.key).sort()

  it("keeps everything when no list has more pages", () => {
    expect(cutAtLoaded(entries, null)).toHaveLength(entries.length)
  })

  it("drops the versions and answers older than the cut and keeps the rest", () => {
    const shown = cutAtLoaded(entries, "2026-12-03T12:00:00Z")
    expect(keys(shown)).toEqual(["version:2", "version:3"])
  })
})

describe("latestOf", () => {
  it("takes the newest time and ignores lists with no more pages", () => {
    expect(
      latestOf([null, "2026-12-03T12:00:00Z", "2026-12-04T12:00:00Z", null])
    ).toBe("2026-12-04T12:00:00Z")
    expect(latestOf([null, null])).toBeNull()
  })
})

describe("filterTimeline", () => {
  const entries = buildTimeline({
    requests: [revision({ panel_id: "p2" })],
    versions: [version(1)],
    imported: {
      record: fixture(componentSchemas.ImportRecord, {}),
      unverified: [{ panelId: "p2", title: "CPU", reason: "bad" }],
    },
    proposals: [proposal({})],
  })
  const keys = (panel: string | null) =>
    filterTimeline(entries, panel).map((entry) => entry.key)

  it.each([
    [null, ["import", "request:r1", "version:1", "proposal:p1"]],
    ["p2", ["import", "request:r1", "proposal:p1"]],
    ["p1", ["proposal:p1"]],
  ])("shows panel %s", (panel, expected) => {
    expect(keys(panel)).toEqual(expected)
  })

  it("finds the first version not seen before", () => {
    expect(firstNewVersion(entries, new Set([1]))).toBeNull()
    expect(firstNewVersion(entries, new Set())).toBe(1)
  })
})

describe("day labels", () => {
  const now = new Date(2026, 11, 4, 15).getTime()

  it.each([
    [new Date(2026, 11, 4, 1).toISOString(), "Today"],
    [new Date(2026, 11, 3, 23).toISOString(), "Yesterday"],
    [new Date(2026, 10, 2, 9).toISOString(), "Mon, Nov 2"],
    [new Date(2025, 0, 9, 9).toISOString(), "Jan 9, 2025"],
    ["never", ""],
  ])("labels %s as %j", (iso, label) => {
    expect(dayLabel(iso, now)).toBe(label)
  })

  it("starts the next day at local midnight", () => {
    expect(nextDayStart(now)).toBe(new Date(2026, 11, 5).getTime())
  })

  it("breaks entries by day and skips undated ones", () => {
    const rows = withDayBreaks(
      [
        { key: "a", at: new Date(2026, 11, 3, 9).toISOString() },
        { key: "b", at: "never" },
        { key: "c", at: new Date(2026, 11, 4, 9).toISOString() },
        { key: "d", at: new Date(2026, 11, 4, 10).toISOString() },
      ],
      now
    )
    expect(
      rows.map((row) => (row.kind === "day" ? row.label : row.entry.key))
    ).toEqual(["Yesterday", "a", "b", "Today", "c", "d"])
  })
})

describe("prompts and names", () => {
  it("writes a prompt for an outside agent with a plain title", () => {
    const prompt = claudeCodePrompt({
      dashboardId: "d1",
      title: " Latency‮\n  board ",
      url: "http://x/d/d1",
    })
    expect(prompt).toContain('dashboard "Latency board" (http://x/d/d1)')
    expect(prompt).toContain(commentsListCommand("d1"))
    expect(
      claudeCodePrompt({ dashboardId: "d1", title: "‎ ", url: "u" })
    ).toContain('"Untitled dashboard"')
  })

  it.each([
    [null, "Claude Code"],
    ["made by Cursor", "Cursor"],
  ])("names the client of %j", (madeBy, name) => {
    expect(clientNameFrom(madeBy)).toBe(name)
  })

  const asker = { kind: "user", id: "u1", name: "Ada" } as const

  it.each([
    [undefined, "Proposal"],
    [
      proposal({ state: "open", awaits: "editors", author: asker }),
      "Proposal opened, waiting for an Editor",
    ],
    [
      proposal({ state: "open", awaits: "requester", author: asker }),
      "Proposal opened, waiting for you",
    ],
    [
      proposal({
        state: "open",
        awaits: "requester",
        author: { ...asker, id: "u2", name: "Grace" },
      }),
      "Proposal opened, waiting for Grace",
    ],
    [proposal({ state: "discarded" }), "Proposal discarded"],
    [proposal({ state: "merged" }), "Proposal merged"],
    [
      proposal({ state: "merged", merged_version: 7 }),
      "Proposal merged as version 7",
    ],
  ])("describes a run's proposal", (summary, text) => {
    expect(proposalStateText(summary, "u1")).toBe(text)
  })

  it("drops the editor from an address", () => {
    expect(withoutEditor("/d/d1?panel=p1&edit=query&from=now-1h#x")).toBe(
      "/d/d1?from=now-1h#x"
    )
  })
})

describe("leavesDraft", () => {
  const at = (search: unknown, routeId = "dash", id = "d1"): DraftLocation => ({
    routeId,
    params: { dashboardId: id },
    search,
  })
  const editing = { panel: "p1", edit: "query" }

  it.each([
    [at(editing, "other"), true],
    [at(editing, "dash", "d2"), true],
    [at({ panel: "p2", edit: "query" }), true],
    [at({ panel: "p1" }), true],
    [at({ ...editing, version: 3 }), true],
    [at({ ...editing, from: "now-1h" }), false],
    [at({ panel: "p1", edit: "json" }), false],
  ])("leaving for %j is %s", (next, leaves) => {
    expect(leavesDraft(at(editing), next)).toBe(leaves)
  })

  it("reads a missing search as empty", () => {
    expect(leavesDraft(at(null), at("x"))).toBe(true)
  })
})

describe("activity store", () => {
  afterEach(() => {
    localStorage.clear()
    useActivityStore.setState({
      chats: {},
      drafts: {},
      targets: {},
      openings: 0,
    })
  })

  it("counts openings and keeps drafts and targets per dashboard", () => {
    const store = useActivityStore.getState()
    store.setOpen(true)
    store.setOpen(false)
    store.setOpen(true)
    store.setDraft("d1", "hello")
    store.setTarget("d1", "p1")
    expect(useActivityStore.getState()).toMatchObject({
      open: true,
      openings: 2,
      drafts: { d1: "hello" },
      targets: { d1: "p1" },
    })
  })

  it("remembers one chat per dashboard and forgets only the one asked", () => {
    const store = useActivityStore.getState()
    store.setChat("d1", "c1")
    const before = useActivityStore.getState()
    store.setChat("d1", "c1")
    expect(useActivityStore.getState()).toBe(before)
    store.setChat("d2", "c2")
    store.forgetChat("d1", "other")
    store.forgetChat("d1", "c1")
    expect(useActivityStore.getState().chats).toEqual({ d2: "c2" })
    store.forgetChats()
    expect(useActivityStore.getState().chats).toEqual({})
  })

  it("restores whether the card is open and ignores what is not saved state", async () => {
    localStorage.setItem(
      "observebase-activity",
      JSON.stringify({ state: { open: false, width: 9999 }, version: 0 })
    )
    await useActivityStore.persist.rehydrate()
    expect(useActivityStore.getState().open).toBe(false)
    expect(useActivityStore.getState()).not.toHaveProperty("width")
    localStorage.setItem(
      "observebase-activity",
      JSON.stringify({ state: "junk", version: 0 })
    )
    await useActivityStore.persist.rehydrate()
    expect(useActivityStore.getState().open).toBe(false)
  })

  it("empties a draft once the comment it holds is posted, even after the composer is gone", async () => {
    const queryClient = new QueryClient()
    const stop = watchPostedDrafts(queryClient)
    const post = (key: unknown[], variables: object) =>
      new MutationObserver<null, Error, object>(queryClient, {
        mutationKey: key,
        mutationFn: () => Promise.resolve(null),
      }).mutate(variables)
    useActivityStore.getState().setDraft("d1", " Fix it ")
    await post(["dashboards", "d1", "posts"], { body: "Other" })
    await post(["dashboards", "d1", "posts"], { parentId: "x", body: "Fix it" })
    await post(["dashboards", "d1"], { body: "Fix it" })
    expect(useActivityStore.getState().drafts.d1).toBe(" Fix it ")
    await post(["dashboards", "d1", "posts"], { prompt: "Fix it" })
    expect(useActivityStore.getState().drafts.d1).toBe("")
    useActivityStore.getState().setDraft("d1", "Again")
    await post(["dashboards", "d1", "posts"], { body: "Again" })
    expect(useActivityStore.getState().drafts.d1).toBe("")
    await post(["dashboards", 1, "posts"], { body: "x" })
    await post(["dashboards", "d1", "posts"], "text" as never)
    stop()
  })

  it.each([
    [new ApiError(403, "forbidden", "no"), undefined, true],
    [new ApiError(404, "not_found", "gone"), undefined, true],
    [new ApiError(500, "internal", "oops"), undefined, false],
    [null, undefined, false],
    [null, { read_only: true, dashboard_id: "d1" }, true],
    [null, { read_only: false, dashboard_id: "d2" }, true],
    [null, { read_only: false, dashboard_id: "d1" }, false],
    [null, { read_only: false, archived: true, dashboard_id: "d1" }, true],
  ])(
    "judges a remembered chat unusable (%s, %j) as %s",
    (error, chat, unusable) => {
      expect(unusableChat(error, chat as Chat | undefined, "d1")).toBe(unusable)
    }
  )
})
