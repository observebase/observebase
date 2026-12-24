import { screen, waitFor } from "@testing-library/react"
import { describe, expect, it } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import type { Answer } from "@/answers/queries"
import type { components } from "@/api/schema.gen"
import type { ObservebaseRequest } from "@/observebase/queries"
import { fixture, type Partially } from "@/test/api-fixtures"
import { chatMessage, chatMessages } from "@/test/chat-messages"
import { pageOf } from "@/test/paged"
import { editor, fakeApi, renderSignedIn } from "@/test/signed-in"

import { ChatPage } from "./chat-page"

type RunVersion = components["schemas"]["RunVersion"]

const agent = fixture(componentSchemas.AgentInfo, {
  available: true,
  model: "m1",
  effort: null,
})

function version(id: string, state: "succeeded" | "running" = "succeeded") {
  return fixture(componentSchemas.RunVersion, {
    id,
    state,
    from: "2026-11-25T13:00:00Z",
    to: "2026-11-25T14:00:00Z",
    as_of: null,
    created_at: "2026-11-25T14:00:00Z",
  })
}

function request(
  id: string,
  patch: Partially<ObservebaseRequest> = {}
): ObservebaseRequest {
  return fixture(componentSchemas.AgentRequest, {
    id,
    kind: "build",
    prompt: "Why is checkout slow?",
    investigation: false,
    chat_id: "c1",
    status: "succeeded",
    state: "succeeded",
    result_kind: "answer",
    dashboard_id: null,
    proposal_id: null,
    steps: [],
    usage: null,
    error: null,
    finding: null,
    read_only: false,
    redacted: false,
    requested_by: { kind: "user", id: editor.id, name: editor.name },
    started_at: "2026-11-25T14:00:00Z",
    finished_at: "2026-11-25T14:02:10Z",
    from: "2026-11-25T13:00:00Z",
    to: "2026-11-25T14:00:00Z",
    as_of: null,
    scope: null,
    ...patch,
  })
}

function finding(id: string, text: string): Answer {
  return fixture(componentSchemas.Finding, {
    id: `f-${id}`,
    agent_request_id: id,
    observation_id: null,
    title: text,
    markdown: text,
    evidence: [],
    from: "2026-11-25T13:00:00Z",
    to: "2026-11-25T14:00:00Z",
    as_of: null,
    suggested_change: null,
    ask_on: null,
    claims: [{ text, figures: [], evidence: [], inferred: true }],
  })
}

const threeRuns = [version("r1"), version("r2"), version("r3")]

function serve(routes: Record<string, unknown>) {
  return fakeApi({
    "GET /agent": agent,
    "GET /datasources": pageOf("datasources", []),
    "GET /chats/c1": fixture(componentSchemas.ChatDetail, { turns: [] }),
    "GET /chats/c1/pins": { pins: [] },
    "GET /chats/c1/messages": chatMessages([
      chatMessage({
        id: "m2",
        kind: "run",
        run: { id: "r3", kind: "ask", state: "succeeded" },
      }),
    ]),
    ...routes,
  })
}

function threeAnswers(versions: RunVersion[] | undefined) {
  return {
    "GET /runs/r1": {
      request: request("r1", { finding: finding("r1", "First answer.") }),
    },
    "GET /runs/r2": {
      request: request("r2", { finding: finding("r2", "Second answer.") }),
    },
    "GET /runs/r3": {
      request: request("r3", {
        finding: finding("r3", "Third answer."),
        ...(versions === undefined ? {} : { versions }),
      }),
    },
  }
}

describe("AnswerVersionSwitcher", () => {
  it("opens on the newest answer and flips through each run", async () => {
    serve(threeAnswers(threeRuns))
    const { user } = await renderSignedIn(<ChatPage chatId="c1" />, {
      url: "/chats/c1",
    })
    expect(await screen.findByText("Third answer.")).toBeVisible()
    expect(screen.getByText("3 of 3")).toBeVisible()

    await user.click(screen.getByRole("button", { name: "Earlier answer" }))
    expect(await screen.findByText("Second answer.")).toBeVisible()
    expect(screen.getByText("2 of 3")).toBeVisible()
    expect(screen.queryByText("Third answer.")).not.toBeInTheDocument()

    await user.click(screen.getByRole("button", { name: "Earlier answer" }))
    expect(await screen.findByText("First answer.")).toBeVisible()
    expect(screen.getByText("1 of 3")).toBeVisible()

    await user.click(screen.getByRole("button", { name: "Later answer" }))
    expect(await screen.findByText("Second answer.")).toBeVisible()
  })

  it("disables the arrows at either end", async () => {
    serve(threeAnswers(threeRuns))
    const { user } = await renderSignedIn(<ChatPage chatId="c1" />, {
      url: "/chats/c1",
    })
    await screen.findByText("Third answer.")
    expect(screen.getByRole("button", { name: "Later answer" })).toBeDisabled()
    expect(screen.getByRole("button", { name: "Earlier answer" })).toBeEnabled()

    await user.click(screen.getByRole("button", { name: "Earlier answer" }))
    await user.click(screen.getByRole("button", { name: "Earlier answer" }))
    await screen.findByText("First answer.")
    expect(
      screen.getByRole("button", { name: "Earlier answer" })
    ).toBeDisabled()
    expect(screen.getByRole("button", { name: "Later answer" })).toBeEnabled()
  })

  it("opens the run that is shown", async () => {
    serve(threeAnswers(threeRuns))
    const { user, router } = await renderSignedIn(<ChatPage chatId="c1" />, {
      url: "/chats/c1",
    })
    await screen.findByText("Third answer.")
    await user.click(screen.getByRole("button", { name: "Earlier answer" }))
    await screen.findByText("Second answer.")
    await user.click(screen.getByTitle("Open the run"))
    await waitFor(() =>
      expect(router.state.location.search).toMatchObject({ run: "r2" })
    )
  })

  it.each([
    ["empty", []],
    ["absent", undefined],
    ["one run", [version("r3")]],
  ])("shows no switcher when versions are %s", async (_name, versions) => {
    serve(threeAnswers(versions))
    await renderSignedIn(<ChatPage chatId="c1" />, { url: "/chats/c1" })
    expect(await screen.findByText("Third answer.")).toBeVisible()
    expect(
      screen.queryByRole("button", { name: "Earlier answer" })
    ).not.toBeInTheDocument()
    expect(screen.queryByText(/ of /)).not.toBeInTheDocument()
  })

  it("shows the live line of a working newest run beside the switcher", async () => {
    serve({
      ...threeAnswers([version("r1"), version("r2"), version("r3", "running")]),
      "GET /runs/r3": {
        request: request("r3", {
          state: "running",
          status: "running",
          finished_at: null,
          versions: [version("r1"), version("r2"), version("r3", "running")],
        }),
      },
    })
    const { user } = await renderSignedIn(<ChatPage chatId="c1" />, {
      url: "/chats/c1",
    })
    expect(await screen.findByText("3 of 3")).toBeVisible()
    expect(screen.getAllByRole("status").length).toBeGreaterThan(0)

    await user.click(screen.getByRole("button", { name: "Earlier answer" }))
    expect(await screen.findByText("Second answer.")).toBeVisible()
  })
})
