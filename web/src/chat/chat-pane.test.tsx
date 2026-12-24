import { screen, within } from "@testing-library/react"
import { describe, expect, it } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import type { ObservebaseRequest } from "@/observebase/queries"
import { fixture, type Partially } from "@/test/api-fixtures"
import { chatMessage, chatMessages } from "@/test/chat-messages"
import { editor, fakeApi, renderSignedIn } from "@/test/signed-in"

import { ChatPane } from "./chat-pane"

const prompt = "Build a checkout dashboard"

function serve(patch: Partially<ObservebaseRequest>) {
  const request = fixture(componentSchemas.AgentRequest, {
    id: "r1",
    chat_id: "c1",
    kind: "build",
    prompt,
    requested_by: { kind: "user", id: editor.id, name: editor.name },
    dashboard_id: null,
    can_cancel: true,
    ...patch,
  })
  return fakeApi({
    "GET /agent": fixture(componentSchemas.AgentInfo, { available: true }),
    "GET /runs/r1": { request },
    "GET /chats/c1": fixture(componentSchemas.ChatDetail, {
      chat: { id: "c1" },
      turns: [request],
    }),
    "GET /chats/c1/messages": chatMessages([
      chatMessage({
        body: prompt,
        run: { id: "r1", kind: "build", state: request.state },
      }),
    ]),
  })
}

describe("ChatPane", () => {
  it("keeps the chat as it was while the dashboard is built beside it", async () => {
    serve({
      state: "running",
      status: "running",
      finished_at: null,
      steps: [
        fixture(componentSchemas.AgentStep, {
          status: "ok",
          message: "Saved panel 1 of 3: Request rate",
        }),
      ],
    })
    await renderSignedIn(<ChatPane requestId="r1" />)
    const chat = await screen.findByRole("region", { name: "Conversation" })
    expect(await within(chat).findByText(prompt)).toBeVisible()
    expect(
      await within(chat).findByText("Saved panel 1 of 3: Request rate")
    ).toBeVisible()
    expect(
      await screen.findByRole("button", { name: "Stop the run" })
    ).toBeVisible()
    expect(screen.getAllByRole("button", { name: /^Stop/ })).toHaveLength(1)
  })

  it("shows what went wrong and a way on when the build fails", async () => {
    serve({
      state: "failed",
      status: "failed",
      can_cancel: false,
      error: "the model did not answer",
    })
    await renderSignedIn(<ChatPane requestId="r1" />)
    expect(await screen.findByText(/model did not answer/i)).toBeVisible()
    expect(
      screen.getByRole("link", { name: "Open the chat page" })
    ).toBeVisible()
  })
})
