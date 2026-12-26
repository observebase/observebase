import { screen, waitFor, within } from "@testing-library/react"
import { describe, expect, it } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import showPanelResult from "@/mcp-panel/fixtures/show-panel-result.json"
import type { ObservebaseRequest } from "@/observebase/queries"
import { fixture, type Partially } from "@/test/api-fixtures"
import { chatMessage, chatMessages } from "@/test/chat-messages"
import { envelopeFixture } from "@/test/fake-server"
import { pageOf } from "@/test/paged"
import {
  created,
  editor,
  fakeApi,
  renderSignedIn,
  respond,
} from "@/test/signed-in"
import type { Dashboard } from "@/spec"

import { ChatPage } from "./chat-page"

const agent = fixture(componentSchemas.AgentInfo, {
  available: true,
  model: "m1",
  effort: null,
})

const proposal = fixture(componentSchemas.Proposal, {
  id: "p1",
  state: "open",
  revision: 2,
  allowed_actions: ["merge"],
  mergeability: "current",
  target_version: 4,
  conflicts: [],
})

function request(
  patch: Partially<ObservebaseRequest> = {}
): ObservebaseRequest {
  return fixture(componentSchemas.AgentRequest, {
    id: "r1",
    kind: "build",
    prompt: "Add a latency panel",
    investigation: false,
    chat_id: "c1",
    status: "succeeded",
    state: "succeeded",
    finding: null,
    dashboard_id: null,
    proposal_id: null,
    steps: [],
    usage: null,
    error: null,
    read_only: false,
    redacted: false,
    requested_by: { kind: "user", id: editor.id, name: editor.name },
    started_at: "2026-11-25T14:00:00Z",
    finished_at: "2026-11-25T14:00:09Z",
    from: "2026-11-25T13:00:00Z",
    to: "2026-11-25T14:00:00Z",
    as_of: null,
    scope: null,
    ...patch,
  })
}

function serve(
  run: ObservebaseRequest,
  kind: string,
  extra: Record<string, unknown> = {}
) {
  return fakeApi({
    "GET /agent": agent,
    "GET /datasources": pageOf("datasources", []),
    "GET /chats/c1": fixture(componentSchemas.ChatDetail, { turns: [] }),
    "GET /chats/c1/pins": { pins: [] },
    "GET /chats/c1/messages": chatMessages([
      chatMessage({
        id: "m1",
        kind: "run",
        body: "Done.",
        run: { id: "r1", kind, state: "succeeded" },
      }),
    ]),
    "GET /runs/r1": { request: run },
    "GET /proposals/p1": proposal,
    ...extra,
  })
}

describe("the actions under an inline run", () => {
  it("offers Apply for a revise that ended in a proposal, to its requester", async () => {
    serve(
      request({
        result_kind: "proposal",
        proposal_id: "p1",
      }),
      "revise"
    )
    await renderSignedIn(<ChatPage chatId="c1" />)
    expect(
      await screen.findByRole("button", { name: "Apply as version 4" })
    ).toBeVisible()
  })

  it("offers no Apply to a reader who is not the requester", async () => {
    serve(
      request({
        result_kind: "proposal",
        proposal_id: "p1",
        read_only: true,
        requested_by: { kind: "user", id: "someone-else", name: "Bea" },
      }),
      "revise"
    )
    await renderSignedIn(<ChatPage chatId="c1" />)
    await waitFor(() => expect(screen.getByText("Done.")).toBeVisible())
    expect(screen.queryByRole("button", { name: /^Apply/ })).toBeNull()
  })

  it("links a build to the dashboard it saved", async () => {
    serve(
      request({
        result_kind: "version",
        result_version: 1,
        dashboard_id: "d1",
      }),
      "build"
    )
    await renderSignedIn(<ChatPage chatId="c1" />)
    const link = await screen.findByRole("link", { name: "Open dashboard" })
    expect(link.getAttribute("href")).toContain("d1")
  })

  it("offers neither on an ask", async () => {
    serve(
      request({
        result_kind: "answer",
        finding: fixture(componentSchemas.Finding, {
          id: "f1",
          agent_request_id: "r1",
          observation_id: null,
          title: "Deploy raised latency",
          markdown: "The deploy raised latency.",
          evidence: [],
          claims: [],
          suggested_change: null,
          ask_on: null,
        }),
      }),
      "ask"
    )
    await renderSignedIn(<ChatPage chatId="c1" />)
    await waitFor(() =>
      expect(screen.getByText("The deploy raised latency.")).toBeVisible()
    )
    expect(screen.queryByRole("button", { name: /^Apply/ })).toBeNull()
    expect(screen.queryByRole("link", { name: "Open dashboard" })).toBeNull()
  })

  it("shows every piece of evidence open, and each can be collapsed", async () => {
    const { panel, data } = showPanelResult.structuredContent
    const claim = (text: string, evidence: string) => ({
      text,
      figures: [],
      evidence: [evidence],
      inferred: false,
    })
    const api = serve(
      request({
        result_kind: "answer",
        finding: fixture(componentSchemas.Finding, {
          id: "f1",
          agent_request_id: "r1",
          observation_id: null,
          title: "Checkout errors",
          markdown: "Checkout fails since the deploy.",
          evidence: [
            { ...panel, id: "E1", title: "Error rate" },
            { ...panel, id: "E2", title: "Latency" },
          ],
          claims: [
            claim("Errors rose.", "E1"),
            claim("Latency rose too.", "E2"),
          ],
          suggested_change: null,
          ask_on: null,
        }),
      }),
      "ask",
      {
        "GET /runs/f1/answer/panels/E1/data": data,
        "GET /runs/f1/answer/panels/E2/data": data,
      }
    )
    const { user } = await renderSignedIn(<ChatPage chatId="c1" />)
    const list = within(await screen.findByRole("list", { name: "Evidence" }))
    for (const id of ["E1", "E2"]) {
      await waitFor(() =>
        expect(
          api.sent("GET", `/runs/f1/answer/panels/${id}/data`)
        ).toHaveLength(1)
      )
    }
    const errors = list.getByRole("button", { name: "Error rate" })
    const latency = list.getByRole("button", { name: "Latency" })
    expect(errors).toHaveAttribute("aria-expanded", "true")
    expect(latency).toHaveAttribute("aria-expanded", "true")

    await user.click(errors)
    expect(errors).toHaveAttribute("aria-expanded", "false")
    expect(latency).toHaveAttribute("aria-expanded", "true")

    await user.click(screen.getByRole("button", { name: "Collapse all" }))
    expect(latency).toHaveAttribute("aria-expanded", "false")

    await user.click(
      screen.getByRole("button", { name: "Evidence 2: Latency" })
    )
    expect(errors).toHaveAttribute("aria-expanded", "false")
    expect(latency).toHaveAttribute("aria-expanded", "true")
    await waitFor(() => expect(latency.closest("li")).toHaveFocus())

    await user.click(screen.getByRole("button", { name: "Collapse all" }))
    await user.click(screen.getByRole("button", { name: "Expand all" }))
    expect(errors).toHaveAttribute("aria-expanded", "true")
    expect(latency).toHaveAttribute("aria-expanded", "true")
    expect(api.sent("GET", "/runs/f1/answer/panels/E1/data")).toHaveLength(1)
  })

  it("points to the dashboard that already covers the request, and can build anyway", async () => {
    const api = serve(
      request({
        prompt: "Build a checkout dashboard",
        result_kind: "answer",
        finding: fixture(componentSchemas.Finding, {
          id: "f1",
          agent_request_id: "r1",
          observation_id: null,
          title: "Checkout already has a dashboard",
          markdown: "Checkout health covers this.",
          evidence: [],
          claims: [],
          suggested_change: null,
          ask_on: null,
          existing: [
            {
              kind: "dashboard",
              id: "d1",
              title: "Checkout health",
              folder: { id: "f1", title: "Payments" },
              owner: "Asha",
              changed_at: "2026-11-25T14:00:00Z",
              changed_by: "Asha",
              grade: "same",
              why: [],
            },
          ],
        }),
      }),
      "ask",
      { "POST /runs": { request: request({ id: "r2", state: "queued" }) } }
    )
    const { user } = await renderSignedIn(<ChatPage chatId="c1" />)
    expect(
      await screen.findByText("This already exists, so nothing new was built.")
    ).toBeVisible()
    expect(
      screen.getByRole("link", { name: "Checkout health" })
    ).toHaveAttribute("href", "/d/d1/checkout-health")
    await user.click(
      screen.getByRole("button", { name: "Build a new one anyway" })
    )
    await waitFor(() => expect(api.sent("POST", "/runs")).toHaveLength(1))
  })
})

const dashboardSpec: Dashboard = {
  specVersion: "0",
  title: "Checkout",
  time: { from: "now-1h", to: "now" },
  panels: [
    {
      id: "p1",
      type: "text",
      title: "Latency",
      gridPos: { x: 0, y: 0, w: 12, h: 4 },
      content: "x",
    },
  ],
}

function withDraft(
  canSave: "version" | "proposal" | null = "version",
  runId = "r1"
) {
  return {
    ...envelopeFixture(dashboardSpec, { id: "d1", version: 4 }),
    draft: {
      run_id: runId,
      saves: 2,
      base_version: 4,
      summary: "Latency panel shows p99",
      panels_changed: ["p1"],
      can_save: canSave,
    },
  }
}

function draftRun(patch: Partially<ObservebaseRequest> = {}) {
  return request({
    result_kind: "draft",
    dashboard_id: "d1",
    allowed_actions: ["save_draft", "discard_draft"],
    draft: {
      state: "open",
      summary: "Latency panel shows p99",
      carried_to: null,
      version: null,
      proposal_id: null,
    },
    ...patch,
  })
}

describe("a revise that kept an unsaved draft", () => {
  it("reads as changed, not saved, and saves it as the next version", async () => {
    const api = serve(draftRun(), "revise", {
      "GET /dashboards/d1": withDraft(),
      "POST /runs/r1/build/save": created({
        dashboard_id: "d1",
        version: 5,
        url: "",
        replayed: false,
      }),
    })
    const { user } = await renderSignedIn(<ChatPage chatId="c1" />)
    expect(
      await screen.findByText("Changed, not saved: Latency panel shows p99")
    ).toBeVisible()
    expect(screen.queryByText("Done.")).toBeNull()
    expect(screen.queryByText(/proposal/i)).toBeNull()
    await user.click(
      await screen.findByRole("button", { name: "Save as version 5" })
    )
    await waitFor(() =>
      expect(api.sent("POST", "/runs/r1/build/save")).toHaveLength(1)
    )
  })

  it("offers Propose changes to a requester who may only propose", async () => {
    serve(draftRun(), "revise", { "GET /dashboards/d1": withDraft("proposal") })
    await renderSignedIn(<ChatPage chatId="c1" />)
    expect(
      await screen.findByRole("button", { name: "Propose changes" })
    ).toBeVisible()
  })

  it("names the panels when a newer version conflicts and keeps the draft", async () => {
    serve(draftRun(), "revise", {
      "GET /dashboards/d1": withDraft(),
      "POST /runs/r1/build/save": respond(409, {
        error: "conflict",
        code: "version_conflict",
        latest_version: 6,
        conflicts: [
          { kind: "panel", id: "p1", reason: "both_changed", message: "x" },
        ],
      }),
    })
    const { user } = await renderSignedIn(<ChatPage chatId="c1" />)
    await user.click(
      await screen.findByRole("button", { name: "Save as version 5" })
    )
    expect(await screen.findByRole("alert")).toHaveTextContent(
      'The dashboard changed since these changes started, in "Latency". Your changes are kept.'
    )
    expect(
      screen.getByRole("button", { name: "Save as version 5" })
    ).toBeVisible()
  })

  it("discards the draft after a confirm", async () => {
    const api = serve(draftRun(), "revise", {
      "GET /dashboards/d1": withDraft(),
      "DELETE /runs/r1/build": {
        request: draftRun({
          allowed_actions: [],
          draft: {
            state: "discarded",
            summary: "Latency panel shows p99",
            carried_to: null,
            version: null,
            proposal_id: null,
          },
        }),
      },
    })
    const { user } = await renderSignedIn(<ChatPage chatId="c1" />)
    await user.click(await screen.findByRole("button", { name: "Discard" }))
    const confirm = await screen.findByRole("alertdialog", {
      name: "Discard these changes?",
    })
    await user.click(within(confirm).getByRole("button", { name: "Discard" }))
    await waitFor(() =>
      expect(api.sent("DELETE", "/runs/r1/build")).toHaveLength(1)
    )
    expect(await screen.findByText("Discarded")).toBeVisible()
  })

  it("offers no Save or Discard on a run whose draft a later step took", async () => {
    serve(
      draftRun({
        allowed_actions: [],
        draft: {
          state: "carried",
          summary: "Latency panel shows p99",
          carried_to: "r2",
          version: null,
          proposal_id: null,
        },
      }),
      "revise",
      { "GET /dashboards/d1": withDraft("version", "r2") }
    )
    await renderSignedIn(<ChatPage chatId="c1" />)
    expect(
      await screen.findByText("Changed, continued in a later step")
    ).toBeVisible()
    expect(screen.queryByRole("button", { name: /^Save/ })).toBeNull()
    expect(screen.queryByRole("button", { name: "Discard" })).toBeNull()
  })

  it("links a proposed draft to its proposal", async () => {
    serve(
      draftRun({
        result_kind: "proposal",
        proposal_id: "p1",
        allowed_actions: [],
        draft: {
          state: "proposed",
          summary: "Latency panel shows p99",
          carried_to: null,
          version: null,
          proposal_id: "p1",
        },
      }),
      "revise"
    )
    await renderSignedIn(<ChatPage chatId="c1" />)
    const proposed = await screen.findByRole("link", { name: "Proposed" })
    expect(proposed.getAttribute("href")).toContain("/proposals/p1")
  })

  it("links a saved draft to its version", async () => {
    serve(
      draftRun({
        result_kind: "version",
        result_version: 5,
        allowed_actions: [],
        draft: {
          state: "saved",
          summary: "Latency panel shows p99",
          carried_to: null,
          version: 5,
          proposal_id: null,
        },
      }),
      "revise"
    )
    await renderSignedIn(<ChatPage chatId="c1" />)
    const saved = await screen.findByRole("link", {
      name: "Saved as version 5",
    })
    expect(saved.getAttribute("href")).toContain("version=5")
  })

  it("tells the requester of a failed follow-up their changes are still there", async () => {
    serve(
      draftRun({
        status: "failed",
        state: "failed",
        failure_code: "draft_conflict",
        error: "the dashboard changed",
      }),
      "revise",
      { "GET /dashboards/d1": withDraft() }
    )
    await renderSignedIn(<ChatPage chatId="c1" />)
    expect(
      await screen.findByText("Your unsaved changes are still there.")
    ).toBeVisible()
    expect(
      await screen.findByRole("button", { name: "Save as version 5" })
    ).toBeVisible()
  })
})

describe("a proposal under a run", () => {
  it.each([
    [{ state: "merged", merged_version: 4 }, "Applied as version 4"],
    [{ state: "discarded" }, "Discarded"],
    [{ allowed_actions: [] }, "Waiting for an Editor"],
  ] as const)("reads %j as %s", async (patch, text) => {
    serve(request({ result_kind: "proposal", proposal_id: "p1" }), "revise", {
      "GET /proposals/p1": { ...proposal, ...patch },
    })
    await renderSignedIn(<ChatPage chatId="c1" />)
    expect(await screen.findByText(text)).toBeVisible()
    expect(screen.queryByRole("button", { name: /^Apply/ })).toBeNull()
  })
})
