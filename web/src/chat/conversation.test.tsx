import { screen, waitFor } from "@testing-library/react"
import { afterEach, describe, expect, it, vi } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import type { Subject } from "@/conversation/send-plan"
import { fixture } from "@/test/api-fixtures"
import { pageOf } from "@/test/paged"
import { fakeApi, renderSignedIn } from "@/test/signed-in"

import { ConversationComposer } from "./conversation"

afterEach(() => {
  sessionStorage.clear()
})

function serve() {
  return fakeApi({
    "GET /agent": fixture(componentSchemas.AgentInfo, { available: true }),
    "GET /datasources": pageOf("datasources", []),
    "POST /runs": {
      request: fixture(componentSchemas.AgentRequest, {
        id: "r4",
        chat_id: "c1",
        state: "queued",
        status: "queued",
      }),
    },
  })
}

function composer(
  subject: Subject | null,
  dashboardTitle: string | undefined,
  onSent = vi.fn(() => Promise.resolve())
) {
  return (
    <ConversationComposer
      chatId="c1"
      subject={subject}
      dashboardTitle={dashboardTitle}
      panel={null}
      state={{
        active: false,
        replaying: false,
        afterFinding: false,
        scoped: false,
        queued: false,
      }}
      onSent={onSent}
    />
  )
}

describe("ConversationComposer", () => {
  it("sends a follow-up into the same chat", async () => {
    const api = serve()
    const onSent = vi.fn(() => Promise.resolve())
    const { user } = await renderSignedIn(composer(null, undefined, onSent))
    const field = await screen.findByRole("textbox", {
      name: "Message the agent",
    })
    expect(field).toHaveAttribute(
      "placeholder",
      "Ask about your services, or describe what you need"
    )
    await user.type(field, "Fourth question{Enter}")
    await waitFor(() =>
      expect(onSent).toHaveBeenCalledWith(
        expect.objectContaining({ id: "r4" }),
        "same"
      )
    )
    expect(api.sent("POST", "/runs")[0]?.body).toMatchObject({
      prompt: "Fourth question",
      chat_id: "c1",
    })
  })

  it("names the dashboard a chat is about", async () => {
    serve()
    await renderSignedIn(
      composer({ kind: "dashboard", id: "d1" }, "Checkout board")
    )
    expect(
      await screen.findByRole("textbox", { name: "Message the agent" })
    ).toHaveAttribute(
      "placeholder",
      "Ask about Checkout board, or describe a change"
    )
  })
})
