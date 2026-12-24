import { screen, within } from "@testing-library/react"
import { describe, expect, it, vi } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture, type Partially } from "@/test/api-fixtures"
import { fakeApi, renderSignedIn } from "@/test/signed-in"

import { ChatsPage } from "./chats-page"
import type { Chat } from "./chats-queries"

const user = {
  kind: "user" as const,
  id: "u1",
  name: "Priya Rao",
  agent_kind: null,
  client: null,
}
const observer = {
  kind: "agent" as const,
  id: "a1",
  name: "Observer",
  agent_kind: "builtin" as const,
  client: null,
}

function chat(patch: Partially<Chat>): Chat {
  return fixture(componentSchemas.Chat, {
    visibility: "private",
    subject: { kind: "home", id: null },
    dashboard_id: null,
    dashboard_title: null,
    observation_id: null,
    pinned_at: null,
    last_turn_at: "2026-11-25T09:05:00Z",
    last_turn: null,
    owner: { kind: "user", name: "Priya Rao" },
    read_only: false,
    queued_turn: null,
    threads: { total: 0, running: 0, open: 0, resolved: 0 },
    participants: [user],
    ...patch,
  })
}

function serve(chats: Chat[]) {
  fakeApi({
    "GET /chats": fixture(componentSchemas.ChatList, {
      chats,
      next_cursor: null,
      total_count: chats.length,
    }),
  })
}

function rowOf(title: string): HTMLElement {
  const row = screen.getByRole("link", { name: title }).closest("[role=row]")
  if (!(row instanceof HTMLElement)) throw new Error(`no row for ${title}`)
  return row
}

describe("ChatsPage rows", () => {
  it("writes each chat's threads by their state", async () => {
    serve([
      chat({
        id: "c1",
        title: "Checkout incident",
        threads: { total: 4, running: 1, open: 3, resolved: 1 },
      }),
      chat({
        id: "c2",
        title: "Checkout 5xx",
        visibility: "shared",
        subject: { kind: "observation", id: "o1" },
        observation_id: "o1",
        threads: { total: 3, running: 0, open: 1, resolved: 2 },
      }),
      chat({
        id: "c3",
        title: "Add 5xx panel",
        visibility: "shared",
        subject: { kind: "proposal", id: "p1" },
        threads: { total: 1, running: 0, open: 0, resolved: 1 },
      }),
      chat({
        id: "c4",
        title: "Cart cache",
        threads: { total: 2, running: 0, open: 2, resolved: 0 },
      }),
    ])
    await renderSignedIn(<ChatsPage search={{}} onSearch={vi.fn()} />)
    await screen.findByRole("link", { name: "Checkout incident" })

    expect(screen.getByText("Threads")).toBeVisible()
    expect(screen.queryByText("Turns")).toBeNull()
    expect(
      within(rowOf("Checkout incident")).getByText("4 · 1 running")
    ).toBeVisible()
    expect(within(rowOf("Checkout 5xx")).getByText("3 · 1 open")).toBeVisible()
    expect(
      within(rowOf("Add 5xx panel")).getByText("1 · resolved")
    ).toBeVisible()
    expect(within(rowOf("Cart cache")).getByText("2 · 2 open")).toBeVisible()
  })

  it("shows who wrote in a chat beside its last message", async () => {
    serve([
      chat({
        id: "c1",
        title: "Checkout incident",
        participants: [user, observer],
      }),
      chat({ id: "c2", title: "Cart cache", participants: [] }),
    ])
    await renderSignedIn(<ChatsPage search={{}} onSearch={vi.fn()} />)
    await screen.findByRole("link", { name: "Checkout incident" })

    expect(
      within(rowOf("Checkout incident")).getByRole("img", {
        name: "Wrote here: Priya Rao, Observer",
      })
    ).toBeVisible()
    expect(within(rowOf("Cart cache")).queryByRole("img")).toBeNull()
  })

  it("offers no custom agent to be about", async () => {
    serve([chat({ id: "c1", title: "Cart cache" })])
    const { user } = await renderSignedIn(
      <ChatsPage search={{}} onSearch={vi.fn()} />
    )
    await screen.findByRole("link", { name: "Cart cache" })
    await user.click(screen.getByRole("combobox", { name: "About" }))
    const options = await screen.findAllByRole("option")
    expect(options.map((option) => option.textContent)).toEqual([
      "About: anything",
      "About: home",
      "About: dashboard",
      "About: observation",
    ])
  })

  it("starts a new chat with a plus button and explains nothing when empty", async () => {
    serve([])
    await renderSignedIn(<ChatsPage search={{}} onSearch={vi.fn()} />)
    expect(await screen.findByText("No chats yet.")).toBeVisible()
    expect(screen.queryByText(/Ask for a dashboard/)).toBeNull()
  })
})
