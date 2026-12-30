import { screen, waitFor, within } from "@testing-library/react"
import { describe, expect, it } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import type { Answer } from "@/answers/queries"
import type { ObservebaseRequest } from "@/observebase/queries"
import type { RunResult } from "@/signals/result-model"
import { fixture, type Partially } from "@/test/api-fixtures"
import { chatMessage, chatMessages } from "@/test/chat-messages"
import { pageOf } from "@/test/paged"
import { editor, fakeApi, renderSignedIn } from "@/test/signed-in"

import { ChatPage } from "./chat-page"

const agent = fixture(componentSchemas.AgentInfo, {
  available: true,
  model: "m1",
  effort: null,
})

function card(query: string): RunResult {
  return fixture(componentSchemas.RunResult, {
    signal: "logs",
    datasource_uid: "loki",
    language: "logql",
    query,
    from: "2026-11-25T13:00:00Z",
    to: "2026-11-25T14:00:00Z",
    summary: "418 lines · 1 pattern",
    snapshot: {
      histogram: [],
      patterns: [{ pattern: `pattern of ${query}`, count: 9, new: false }],
      lines: [],
    },
  })
}

function answer(): Answer {
  return fixture(componentSchemas.Finding, {
    id: "f1",
    agent_request_id: "r1",
    observation_id: null,
    title: "Deploy raised latency",
    markdown: "The deploy raised latency.",
    evidence: [],
    from: "2026-11-25T13:00:00Z",
    to: "2026-11-25T14:00:00Z",
    as_of: null,
    suggested_change: null,
    ask_on: null,
    claims: [
      {
        text: "The deploy raised latency.",
        figures: [],
        evidence: [],
        inferred: true,
      },
    ],
  })
}

function request(
  patch: Partially<ObservebaseRequest> = {}
): ObservebaseRequest {
  return fixture(componentSchemas.AgentRequest, {
    id: "r1",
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

function answered(kind: string) {
  return chatMessage({
    id: "m1",
    kind: "run",
    body: "Here is what matched.",
    run: { id: "r1", kind, state: "succeeded" },
  })
}

function serve(run: ObservebaseRequest, kind: string) {
  return fakeApi({
    "GET /agent": agent,
    "GET /datasources": pageOf("datasources", []),
    "GET /chats/c1": fixture(componentSchemas.ChatDetail, { turns: [] }),
    "GET /chats/c1/pins": { pins: [] },
    "GET /chats/c1/messages": chatMessages([answered(kind)]),
    "GET /runs/r1": { request: run },
  })
}

describe("result cards in a chat", () => {
  it("shows every card under an answer", async () => {
    serve(
      request({
        finding: answer(),
        results: [card("a"), card("b"), card("c")],
      }),
      "ask"
    )
    await renderSignedIn(<ChatPage chatId="c1" />)
    const cards = await screen.findAllByRole("region", { name: "LogQL result" })
    expect(cards).toHaveLength(3)
    const prose = await screen.findByText("The deploy raised latency.")
    expect(
      prose.compareDocumentPosition(cards[0] as HTMLElement) &
        Node.DOCUMENT_POSITION_FOLLOWING
    ).toBeTruthy()
  })

  it("shows every card of a search with its one-line reply", async () => {
    serve(
      request({ finding: null, results: [card("a"), card("b"), card("c")] }),
      "search"
    )
    await renderSignedIn(<ChatPage chatId="c1" />)
    expect(
      await screen.findAllByRole("region", { name: "LogQL result" })
    ).toHaveLength(3)
    const row = screen.getByText("Here is what matched.").closest("article")
    expect(row).toHaveTextContent("Search")
  })

  it("says once that nothing matched", async () => {
    const empty = {
      ...card("a"),
      snapshot: { histogram: [], patterns: [], lines: [] },
    }
    serve(request({ finding: null, results: [empty] }), "search")
    await renderSignedIn(<ChatPage chatId="c1" />)
    expect(await screen.findByText(/^No matches in /)).toBeVisible()
    expect(screen.queryByText("Here is what matched.")).toBeNull()
  })

  it("keeps the words of a run that did more than search", async () => {
    const empty = {
      ...card("a"),
      snapshot: { histogram: [], patterns: [], lines: [] },
    }
    serve(request({ finding: null, results: [empty] }), "ask")
    await renderSignedIn(<ChatPage chatId="c1" />)
    expect(await screen.findByText(/^No matches in /)).toBeVisible()
    expect(screen.getByText("Here is what matched.")).toBeVisible()
  })

  it("opens the explorer with the chat and the message the card came from", async () => {
    serve(request({ finding: null, results: [card("a")] }), "search")
    await renderSignedIn(<ChatPage chatId="c1" />)
    const link = await screen.findByRole("link", {
      name: "Open in Logs · 418 lines",
    })
    const target = new URL(link.getAttribute("href") ?? "", "http://x")
    expect(target.pathname).toBe("/logs/loki")
    expect(target.searchParams.get("chat")).toBe("c1")
    expect(target.searchParams.get("message")).toBe("m1")
  })

  it("shows no card for a run that saved none", async () => {
    serve(request({ finding: answer() }), "ask")
    await renderSignedIn(<ChatPage chatId="c1" />)
    await waitFor(() =>
      expect(screen.getByText("The deploy raised latency.")).toBeVisible()
    )
    expect(screen.queryByRole("region", { name: "LogQL result" })).toBeNull()
    expect(within(document.body).queryByText("Open in Logs")).toBeNull()
  })
})
