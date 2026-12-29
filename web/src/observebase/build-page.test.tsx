import { screen, waitFor } from "@testing-library/react"
import { describe, expect, it } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture, type Partially } from "@/test/api-fixtures"
import { chatMessage, chatMessages } from "@/test/chat-messages"
import {
  created,
  editor,
  fakeApi,
  problem,
  renderSignedIn,
} from "@/test/signed-in"

import { BuildPage } from "./build-page"
import type { ObservebaseRequest } from "./queries"

function run(patch: Partially<ObservebaseRequest> = {}) {
  return {
    request: fixture(componentSchemas.AgentRequest, {
      id: "r1",
      kind: "build",
      intent: "ask",
      base_version: null,
      dashboard_id: null,
      state: "running",
      status: "running",
      requested_by: { kind: "user", id: editor.id, name: editor.name },
      created_at: "2026-11-25T14:00:00Z",
      ...patch,
    }),
  }
}

const build = { saves: 1, panels: 1, planned_panels: 3, title: "Checkout" }

const spec = {
  specVersion: "0",
  title: "Checkout health",
  time: { from: "now-1h", to: "now" },
  panels: [
    {
      id: "notes",
      type: "text",
      title: "Notes",
      gridPos: { x: 0, y: 0, w: 12, h: 4 },
      content: "Built by the agent",
    },
  ],
}

function builtSoFar() {
  return {
    build: fixture(componentSchemas.AgentBuild, {
      request_id: "r1",
      saves: 1,
      panels: 1,
      planned_panels: 3,
      spec,
    }),
  }
}

describe("BuildPage", () => {
  it("shows the panels saved so far while the build runs", async () => {
    const api = fakeApi({
      "GET /runs/r1": run({ build }),
      "GET /runs/r1/build": builtSoFar(),
    })
    await renderSignedIn(<BuildPage requestId="r1" />, { url: "/b/r1" })

    expect(
      await screen.findByRole("heading", { name: "Checkout health" })
    ).toBeInTheDocument()
    expect(await screen.findByText("Built by the agent")).toBeInTheDocument()
    await waitFor(() =>
      expect(document.title).toBe("Building Checkout health - Observebase")
    )
    expect(api.sent("GET", "/runs/r1/build")).toHaveLength(1)
  })

  it("waits for the first panel of a new dashboard", async () => {
    fakeApi({ "GET /runs/r1": run({ build: { ...build, panels: 0 } }) })
    await renderSignedIn(<BuildPage requestId="r1" />, { url: "/b/r1" })
    expect(
      await screen.findByText("Waiting for the first panel")
    ).toBeInTheDocument()
    await waitFor(() =>
      expect(document.title).toBe("Building Checkout - Observebase")
    )
  })

  it("says nothing was saved when a build stops empty", async () => {
    fakeApi({
      "GET /runs/r1": run({
        state: "failed",
        status: "failed",
        result_kind: "none",
        dashboard_id: "d1",
      }),
    })
    await renderSignedIn(<BuildPage requestId="r1" />, { url: "/b/r1" })
    expect(await screen.findByText("Nothing was saved.")).toBeInTheDocument()
  })

  it("explains a chat the viewer cannot open", async () => {
    fakeApi({ "GET /runs/r1": problem(404, "not_found") })
    await renderSignedIn(<BuildPage requestId="r1" />, { url: "/b/r1" })
    expect(
      (await screen.findAllByText(/You can't open this chat/)).length
    ).toBeGreaterThan(0)
  })

  it("sends a build page with nothing built back to its chat", async () => {
    fakeApi({ "GET /runs/r1": run({ state: "queued", status: "queued" }) })
    const { router } = await renderSignedIn(<BuildPage requestId="r1" />, {
      url: "/b/r1",
    })
    await waitFor(() => expect(router.state.location.pathname).toBe("/c/r1"))
  })

  it("shows the chat of a failed build beside what it built, and continues it", async () => {
    const failed = run({
      build,
      chat_id: "c1",
      state: "failed",
      status: "failed",
      result_kind: "none",
      error: "the model did not answer",
      allowed_actions: ["keep_build", "continue"],
    })
    const next = run({ id: "r2", chat_id: "c1", build }).request
    const api = fakeApi({
      "GET /runs/r1": failed,
      "GET /runs/r1/build": builtSoFar(),
      "POST /runs/r1/continue": created({ request: next }),
      "GET /chats/c1": fixture(componentSchemas.ChatDetail, {
        chat: { id: "c1", queued_turn: null },
        turns: [failed.request],
      }),
      "GET /chats/c1/messages": chatMessages([
        chatMessage({
          kind: "run",
          body: "",
          run: { id: "r1", kind: "build", state: "failed" },
        }),
      ]),
    })
    const { user, router } = await renderSignedIn(
      <BuildPage requestId="r1" />,
      { url: "/b/r1" }
    )
    expect(await screen.findByText("Built by the agent")).toBeInTheDocument()
    expect(
      await screen.findByRole("region", { name: "Conversation" })
    ).toBeVisible()
    expect(await screen.findByText(/model did not answer/i)).toBeVisible()
    expect(
      screen.getByRole("button", { name: "Save what was built" })
    ).toBeEnabled()
    await user.click(screen.getByRole("button", { name: /\d steps?$/ }))
    const trace = await screen.findByRole("complementary", { name: /^Run:/ })
    expect(trace.closest("[data-panel-host]")).not.toBeNull()
    await user.click(screen.getByRole("button", { name: "Continue" }))
    await user.click(screen.getByRole("button", { name: "Continue build" }))
    await waitFor(() => expect(router.state.location.pathname).toBe("/b/r2"))
    expect(api.sent("POST", "/runs/r1/continue")).toHaveLength(1)
  })

  it.each([
    ["running", "running", "Building"],
    ["failed", "failed", "Failed"],
  ] as const)(
    "shows a %s run without its chat to a viewer who may not read it",
    async (state, status, text) => {
      const api = fakeApi({
        "GET /runs/r1": run({
          build,
          chat_id: null,
          state,
          status,
          failure_code: null,
          result_version: null,
          result_kind: "none",
          requested_by: { kind: "user", id: "u2", name: "Grace" },
          allowed_actions: [],
        }),
        "GET /runs/r1/build": problem(404, "not_found"),
      })
      await renderSignedIn(<BuildPage requestId="r1" />, { url: "/b/r1" })
      expect(
        await screen.findByText("Only the user who asked can watch this build.")
      ).toBeVisible()
      expect(screen.getByText(text)).toBeVisible()
      expect(screen.queryByRole("heading", { name: "Chat" })).toBeNull()
      expect(screen.queryByRole("alert")).toBeNull()
      expect(
        api.requests.filter((sent) => sent.path.startsWith("/chats"))
      ).toEqual([])
    }
  )
})
