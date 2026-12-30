import { useState } from "react"
import { screen, waitFor } from "@testing-library/react"
import { beforeEach, expect, it, vi } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture } from "@/test/api-fixtures"
import { renderAuthed } from "@/test/authed-render"
import { fakeServer } from "@/test/fake-server"

import { QueuedTurnRow } from "./queued-row"

const queued = fixture(componentSchemas.QueuedTurn, {
  thread_id: null,
  prompt: "And the cart?",
  kind: "ask",
  state: "waiting",
  context: [],
})

const running = {
  request: fixture(componentSchemas.AgentRequest, {
    id: "r1",
    state: "running",
    can_cancel: true,
  }),
}

beforeEach(() => {
  fakeServer({
    "GET /runs/r1": () => running,
    "POST /runs/r1/cancel": () => running,
  })
})

function Row({ onHandBack }: { onHandBack: (text: string) => void }) {
  const [waits, setWaits] = useState(true)
  return (
    <>
      <button onMouseDown={() => setWaits(false)}>Start it</button>
      {waits ? (
        <QueuedTurnRow
          chatId="c1"
          queued={queued}
          onHandBack={onHandBack}
          runningId="r1"
        />
      ) : null}
    </>
  )
}

it("hands over an unsaved edit when the message starts", async () => {
  const onHandBack = vi.fn()
  const { user } = renderAuthed(<Row onHandBack={onHandBack} />)
  await user.click(await screen.findByRole("button", { name: "Edit" }))
  await user.keyboard(" With counts")
  await user.click(screen.getByRole("button", { name: "Start it" }))
  expect(onHandBack.mock.calls).toEqual([["And the cart? With counts"]])
})

it("drops an edit that the person cancels", async () => {
  const onHandBack = vi.fn()
  const { user } = renderAuthed(<Row onHandBack={onHandBack} />)
  await user.click(await screen.findByRole("button", { name: "Edit" }))
  await user.keyboard(" With counts")
  await user.click(screen.getByRole("button", { name: "Cancel" }))
  await user.click(screen.getByRole("button", { name: "Start it" }))
  expect(onHandBack).not.toHaveBeenCalled()
})

it("gives the message box the focus back after Send now", async () => {
  const onHandBack = vi.fn()
  const { user } = renderAuthed(<Row onHandBack={onHandBack} />)
  await user.click(await screen.findByRole("button", { name: "Send now" }))
  await user.click(screen.getByRole("button", { name: "Start it" }))
  expect(onHandBack.mock.calls).toEqual([[""]])
})

it("saves an edit with Enter and drops it with Escape, like a comment", async () => {
  const saved = fakeServer({
    "GET /runs/r1": () => running,
    "PUT /chats/c1/queued-turn": () =>
      fixture(componentSchemas.Chat, { id: "c1" }),
  })
  const { user } = renderAuthed(<Row onHandBack={vi.fn()} />)
  await user.click(await screen.findByRole("button", { name: "Edit" }))
  await user.keyboard(" Never mind{Escape}")
  expect(screen.queryByRole("textbox")).toBeNull()
  expect(saved.calls("PUT", "/chats/c1/queued-turn")).toHaveLength(0)

  await user.click(screen.getByRole("button", { name: "Edit" }))
  await user.keyboard(" With counts{Enter}")
  await waitFor(() =>
    expect(saved.calls("PUT", "/chats/c1/queued-turn")).toHaveLength(1)
  )
  expect(saved.calls("PUT", "/chats/c1/queued-turn")[0]?.body).toMatchObject({
    prompt: "And the cart? With counts",
  })
})
