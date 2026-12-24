import { screen, waitFor } from "@testing-library/react"
import { describe, expect, it } from "vitest"

import type { components } from "@/api/schema.gen"
import { componentSchemas } from "@/api/schema.zod.gen"
import type { ObservebaseRequest } from "@/observebase/queries"
import { fixture, type Partially } from "@/test/api-fixtures"
import { appProblem, renderApp } from "@/test/app-router"

import { placeOfRun } from "./run-thread"

function run(patch: Partially<ObservebaseRequest>) {
  return fixture(componentSchemas.AgentRequest, {
    id: "r1",
    chat_id: "c1",
    message_id: null,
    thread_id: null,
    shared_chat: null,
    ...patch,
  })
}

describe("placeOfRun", () => {
  it("opens the thread a run works in", () => {
    expect(placeOfRun(run({ message_id: "m1", thread_id: "m1" }))).toEqual({
      kind: "thread",
      chatId: "c1",
      threadId: "m1",
    })
  })

  it("opens an inline answer's message in the chat", () => {
    expect(placeOfRun(run({ message_id: "m2" }))).toEqual({
      kind: "message",
      chatId: "c1",
      messageId: "m2",
    })
  })

  it("opens the chat when the run names no message", () => {
    expect(placeOfRun(run({}))).toEqual({ kind: "chat", chatId: "c1" })
  })

  it("opens the thread of a dashboard's shared chat the run works in", () => {
    expect(
      placeOfRun(
        run({
          chat_id: null,
          message_id: "m3",
          shared_chat: { id: "s1", thread_id: "m1", custom_agent_id: null },
        })
      )
    ).toEqual({ kind: "thread", chatId: "s1", threadId: "m1" })
  })

  it("opens a custom agent's run on its page", () => {
    expect(
      placeOfRun(
        run({
          chat_id: null,
          shared_chat: { id: "s1", thread_id: "m1", custom_agent_id: "a1" },
        })
      )
    ).toEqual({ kind: "agent", customAgentId: "a1", threadId: "m1" })
  })

  it("never takes the run's own id as a chat when it names none", () => {
    expect(
      placeOfRun(
        run({
          id: "r5",
          chat_id: null,
          message_id: "m2",
          thread_id: "m1",
          shared_chat: null,
        })
      )
    ).toEqual({ kind: "none" })
  })
})

describe("the /c/$requestId redirect", () => {
  it("opens the thread the run works in", async () => {
    const app = renderApp("/c/r1", {
      routes: {
        "GET /runs/r1": {
          request: run({ message_id: "m1", thread_id: "m1" }),
        },
      },
    })
    await waitFor(() =>
      expect(app.router.state.location.pathname).toBe("/chats/c1/t/m1")
    )
  })

  it("opens the chat with an inline answer picked out", async () => {
    const app = renderApp("/c/r1", {
      routes: { "GET /runs/r1": { request: run({ message_id: "m2" }) } },
    })
    await waitFor(() =>
      expect(app.router.state.location.pathname).toBe("/chats/c1")
    )
    expect(app.router.state.location.search).toEqual({ message: "m2" })
  })

  it("opens the chat when the run names no message", async () => {
    const app = renderApp("/c/r1", {
      routes: { "GET /runs/r1": { request: run({}) } },
    })
    await waitFor(() =>
      expect(app.router.state.location.pathname).toBe("/chats/c1")
    )
    expect(app.router.state.location.search).toEqual({})
  })

  it("says a deleted agent's run is listed in its observation and in Audit", async () => {
    renderApp("/c/r1", {
      routes: {
        "GET /runs/r1": {
          request: run({
            chat_id: null,
            title: "Checkout errors doubled",
            deleted_agent: { name: "Checkout watcher" },
          }),
        },
      },
    })
    expect(
      await screen.findByText(
        "Checkout watcher was deleted. Its runs are listed in its observation and in Audit."
      )
    ).toBeVisible()
    expect(
      screen.queryByText("This run has no chat you can open.")
    ).not.toBeInTheDocument()
  })

  it("shows a run on its own page when its chat was deleted and reads Chat not found", async () => {
    const app = renderApp("/c/r1", {
      routes: {
        "GET /runs/r1": {
          request: run({
            message_id: "m1",
            thread_id: "m1",
            title: "Why did request rate dip?",
          }),
        },
        "GET /chats/c1": appProblem(404, "not_found"),
      },
    })
    expect(
      await screen.findByRole("heading", { name: "Why did request rate dip?" })
    ).toBeVisible()
    expect(screen.getByText("This run has no chat you can open.")).toBeVisible()
    expect(app.router.state.location.pathname).toBe("/c/r1")
  })

  it("opens the thread of the shared chat a run works in", async () => {
    const app = renderApp("/c/r1", {
      routes: {
        "GET /runs/r1": {
          request: run({
            chat_id: null,
            shared_chat: { id: "s1", thread_id: "m1", custom_agent_id: null },
          }),
        },
      },
    })
    await waitFor(() =>
      expect(app.router.state.location.pathname).toBe("/chats/s1/t/m1")
    )
  })

  it("opens a custom agent's run page", async () => {
    const app = renderApp("/c/r1", {
      routes: {
        "GET /me": fixture(componentSchemas.Me, { studio: true }),
        "GET /runs/r1": {
          request: run({
            chat_id: null,
            shared_chat: { id: "s1", thread_id: "m1", custom_agent_id: "a1" },
          }),
        },
      },
    })
    await waitFor(() =>
      expect(app.router.state.location.pathname).toBe(
        "/agents/custom/a1/runs/m1"
      )
    )
  })

  it("shows a run with no chat to open on its own page with its trace", async () => {
    const app = renderApp("/c/r1", {
      routes: {
        "GET /runs/r1": {
          request: run({
            chat_id: null,
            shared_chat: null,
            title: "Why did checkout slow down?",
            status: "succeeded",
            state: "succeeded",
            steps: [
              fixture(componentSchemas.AgentStep, {
                message: "Queried checkout latency by route",
                status: "ok",
              }),
            ],
          }),
        },
      },
    })
    expect(
      await screen.findByRole("heading", {
        name: "Why did checkout slow down?",
      })
    ).toBeVisible()
    expect(screen.getByText("This run has no chat you can open.")).toBeVisible()
    expect(screen.getByText("Finished")).toBeVisible()
    expect(
      await screen.findByText("Queried checkout latency by route")
    ).toBeVisible()
    expect(app.router.state.location.pathname).toBe("/c/r1")
  })

  it.each([
    [
      "an agent's investigation linked by View the run",
      { kind: "investigate" as const, observation_id: "o1" },
    ],
    [
      "an Observer run in Recent work with no observation",
      { kind: "investigate" as const, observation_id: null },
    ],
    [
      "a failed run in the Inbox whose agent was deleted",
      {
        kind: "investigate" as const,
        observation_id: "o1",
        status: "failed" as const,
        state: "failed" as const,
        failure_code: "agent_deleted",
      },
    ],
  ])("opens %s at /c/<run id> on its own page", async (_, patch) => {
    const app = renderApp("/c/r1", {
      routes: {
        "GET /runs/r1": {
          request: run({
            ...patch,
            chat_id: null,
            message_id: null,
            thread_id: null,
            shared_chat: null,
            title: "Cart service health",
          }),
        },
      },
    })
    expect(
      await screen.findByRole("heading", { name: "Cart service health" })
    ).toBeVisible()
    expect(screen.queryByText("Chat not found")).toBeNull()
    expect(app.router.state.location.pathname).toBe("/c/r1")
  })

  it("explains a run the viewer cannot open", async () => {
    renderApp("/c/r7", {
      routes: { "GET /runs/r7": appProblem(404, "not_found") },
    })
    expect(
      await screen.findByRole("heading", { name: "You can't open this chat" })
    ).toBeVisible()
  })
})

describe("the /findings/$findingId redirect", () => {
  const finding = (patch: Partially<components["schemas"]["Finding"]>) => ({
    finding: fixture(componentSchemas.Finding, {
      id: "f1",
      observation_id: null,
      agent_request_id: null,
      ...patch,
    }),
  })

  it("opens the run that wrote the answer", async () => {
    const app = renderApp("/findings/f1", {
      routes: {
        "GET /runs/f1/answer": finding({ agent_request_id: "r1" }),
        "GET /runs/r1": { request: run({ message_id: "m2" }) },
      },
    })
    await waitFor(() =>
      expect(app.router.state.location.pathname).toBe("/chats/c1")
    )
  })

  it("says it cannot be opened when no run wrote it, instead of opening the answer id as a run", async () => {
    const app = renderApp("/findings/f1", {
      routes: { "GET /runs/f1/answer": finding({}) },
    })
    expect(
      await screen.findByRole("heading", { name: "You can't open this chat" })
    ).toBeVisible()
    expect(app.router.state.location.pathname).toBe("/findings/f1")
    expect(app.requests.some((sent) => sent.path === "/runs/f1")).toBe(false)
  })
})
