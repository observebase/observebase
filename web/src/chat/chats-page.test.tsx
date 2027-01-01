import { fireEvent, screen, waitFor, within } from "@testing-library/react"
import { describe, expect, it, vi } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import type { RequestSummary } from "@/observebase/queries"
import { fixture, type Partially } from "@/test/api-fixtures"
import { editor, fakeApi, problem, renderSignedIn } from "@/test/signed-in"

import { ChatsPage } from "./chats-page"
import type { Chat } from "./chats-queries"
import type { ChatsSearch } from "./chats-search"

const uuid = "0b0e5c9e-1111-4a6b-8c7d-9e0f1a2b3c4d"

function chat(patch: Partially<Chat> = {}): Chat {
  return fixture(componentSchemas.Chat, {
    id: "c1",
    title: "Slow checkout",
    visibility: "private",
    subject: { kind: "dashboard", id: uuid },
    dashboard_id: uuid,
    dashboard_title: "Checkout",
    observation_id: null,
    pinned_at: null,
    created_at: "2026-11-25T09:00:00Z",
    last_turn_at: "2026-11-25T09:05:00Z",
    turns: 3,
    last_turn: null,
    owner: { kind: "user", name: "Grace" },
    read_only: false,
    queued_turn: null,
    ...patch,
  })
}

function list(chats: Chat[], total = chats.length) {
  return fixture(componentSchemas.ChatList, {
    chats,
    next_cursor: null,
    total_count: total,
  })
}

function summary(patch: Partially<RequestSummary> = {}): RequestSummary {
  return fixture(componentSchemas.RequestSummary, {
    id: "c1",
    kind: "investigate",
    state: "succeeded",
    status: "succeeded",
    result_kind: "observation",
    observation_id: "o1",
    observation_title: "Slow checkout",
    dashboard_id: null,
    dashboard_title: null,
    pinned_at: null,
    ...patch,
  })
}

function page(search: ChatsSearch = {}, onSearch = vi.fn()) {
  return { ui: <ChatsPage search={search} onSearch={onSearch} />, onSearch }
}

describe("ChatsPage", () => {
  it("lists one's chats with their subject and turns", async () => {
    const api = fakeApi({
      "GET /chats": list([
        chat(),
        chat({
          id: "c2",
          title: "Pinned one",
          pinned_at: "2026-11-25T10:00:00Z",
          subject: { kind: "home", id: null },
          dashboard_id: null,
          dashboard_title: null,
        }),
      ]),
    })
    const { ui } = page()
    await renderSignedIn(ui)

    expect(
      await screen.findByRole("link", { name: "Slow checkout" })
    ).toHaveAttribute("href", "/chats/c1")
    expect(
      screen.getByRole("link", { name: "Pinned Pinned one" })
    ).toBeInTheDocument()
    expect(screen.getByRole("link", { name: "Checkout" })).toHaveAttribute(
      "href",
      `/d/${uuid}/checkout`
    )
    expect(screen.getByText("Home")).toBeInTheDocument()
    expect(screen.getByText("1-2 of 2 chats")).toBeInTheDocument()
    expect(screen.queryByRole("tablist", { name: "Whose chats" })).toBeNull()
    expect(Object.fromEntries(api.requests[0]?.search ?? [])).toEqual({
      started_at_home: "true",
      limit: "50",
      offset: "0",
    })
  })

  it("offers an Admin only their own chats", async () => {
    fakeApi({ "GET /chats": list([chat()]) })
    const { ui } = page({ scope: "all" })
    await renderSignedIn(ui, { principal: { ...editor, role: "admin" } })

    expect(await screen.findByText("Slow checkout")).toBeInTheDocument()
    expect(screen.queryByRole("tab", { name: "Everyone" })).toBeNull()
    expect(screen.queryByText("Grace")).toBeNull()
  })

  it("lets a Superuser read everyone's chats", async () => {
    const api = fakeApi({ "GET /chats": list([chat()]) })
    const { ui, onSearch } = page({ scope: "all", q: "slow" })
    const { user } = await renderSignedIn(ui, {
      principal: { ...editor, role: "superuser" },
    })

    expect(await screen.findByText("Grace")).toBeInTheDocument()
    expect(screen.getByRole("tab", { name: "Everyone" })).toHaveAttribute(
      "aria-selected",
      "true"
    )
    expect(Object.fromEntries(api.requests[0]?.search ?? [])).toEqual({
      q: "slow",
      scope: "all",
      started_at_home: "true",
      limit: "50",
      offset: "0",
    })
    await user.click(screen.getByRole("tab", { name: "Mine" }))
    expect(onSearch).toHaveBeenLastCalledWith({
      q: "slow",
      scope: undefined,
      page: undefined,
    })
  })

  it("lets a Superuser switch to everyone's chats", async () => {
    fakeApi({ "GET /chats": list([chat()]) })
    const { ui, onSearch } = page({ q: "slow" })
    const { user } = await renderSignedIn(ui, {
      principal: { ...editor, role: "superuser" },
    })
    await screen.findByRole("link", { name: "Slow checkout" })
    expect(screen.getByRole("tab", { name: "Mine" })).toHaveAttribute(
      "aria-selected",
      "true"
    )
    await user.click(screen.getByRole("tab", { name: "Everyone" }))
    expect(onSearch).toHaveBeenLastCalledWith({
      q: "slow",
      scope: "all",
      page: undefined,
    })
  })

  it("commits a search once typing pauses", async () => {
    fakeApi({ "GET /chats": list([chat()]) })
    const { ui, onSearch } = page()
    const { user } = await renderSignedIn(ui)
    await user.type(
      screen.getByRole("searchbox", { name: "Search chats" }),
      " slow "
    )
    await waitFor(() =>
      expect(onSearch).toHaveBeenCalledWith({ q: "slow", page: undefined })
    )
  })

  it("lists only archived chats, which still open, and goes back to the open ones", async () => {
    const api = fakeApi({
      "GET /chats": list([chat()]),
    })
    const { ui, onSearch } = page({ state: "archived" })
    const { user } = await renderSignedIn(ui)

    expect(await screen.findByText("Slow checkout")).toBeInTheDocument()
    expect(screen.getByRole("link", { name: "Slow checkout" })).toHaveAttribute(
      "href",
      "/chats/c1"
    )
    expect(Object.fromEntries(api.requests[0]?.search ?? [])).toEqual({
      visibility: "private",
      archived: "true",
      limit: "50",
      offset: "0",
    })
    expect(screen.getByRole("tab", { name: "Archived" })).toHaveAttribute(
      "aria-selected",
      "true"
    )
    await user.click(screen.getByRole("tab", { name: "Open" }))
    expect(onSearch).toHaveBeenLastCalledWith({
      state: undefined,
      page: undefined,
    })
  })

  it("asks for archived chats from the Archived tab", async () => {
    const api = fakeApi({ "GET /chats": list([chat()]) })
    const { ui, onSearch } = page()
    const { user } = await renderSignedIn(ui)
    await screen.findByRole("link", { name: "Slow checkout" })
    expect(api.requests[0]?.search.has("archived")).toBe(false)
    await user.click(screen.getByRole("tab", { name: "Archived" }))
    expect(onSearch).toHaveBeenLastCalledWith({
      state: "archived",
      page: undefined,
    })
  })

  it("says when nothing is archived", async () => {
    fakeApi({ "GET /chats": list([]) })
    const { ui } = page({ state: "archived" })
    await renderSignedIn(ui)
    expect(await screen.findByText("No archived chats.")).toBeInTheDocument()
  })

  it("unarchives a chat from its row menu, which offers nothing else", async () => {
    const api = fakeApi({
      "GET /chats": list([chat()]),
      "PUT /chats/c1/state": fixture(componentSchemas.ChatState, {
        id: "c1",
        archived_at: null,
      }),
    })
    const { ui } = page({ state: "archived" })
    const { user } = await renderSignedIn(ui)
    await user.click(
      await screen.findByRole("button", { name: "Chat actions: Slow checkout" })
    )
    expect(
      (await screen.findAllByRole("menuitem")).map((item) => item.textContent)
    ).toEqual(["Unarchive"])
    await user.click(screen.getByRole("menuitem", { name: "Unarchive" }))
    await waitFor(() =>
      expect(api.sent("PUT", "/chats/c1/state")[0]?.body).toEqual({
        archived: false,
      })
    )
  })

  it("offers no Unarchive on another user's archived chat a Superuser reads", async () => {
    fakeApi({ "GET /chats": list([chat({ read_only: true })]) })
    const { ui } = page({ state: "archived", scope: "all" })
    await renderSignedIn(ui, { principal: { ...editor, role: "superuser" } })
    expect(await screen.findByText("Slow checkout")).toBeInTheDocument()
    expect(
      screen.queryByRole("button", { name: "Chat actions: Slow checkout" })
    ).toBeNull()
  })

  it("invites a first chat when there are none", async () => {
    fakeApi({ "GET /chats": list([]) })
    await renderSignedIn(page().ui)
    expect(await screen.findByText("No chats yet.")).toBeVisible()
    expect(screen.queryByRole("button", { name: "Clear filters" })).toBeNull()
    expect(screen.getAllByRole("link", { name: "New chat" })).toHaveLength(1)
  })

  it("clears filters that match no chats once, keeping whose chats are shown", async () => {
    fakeApi({ "GET /chats": list([]) })
    const { ui, onSearch } = page({ q: "nothing", scope: "all" })
    const { user } = await renderSignedIn(ui)
    expect(
      await screen.findByText("No chats match these filters.")
    ).toBeVisible()
    await user.click(screen.getByRole("button", { name: "Clear filters" }))
    expect(onSearch).toHaveBeenCalledWith({
      scope: "all",
      state: undefined,
    })
  })

  it("offers to retry a list that could not load", async () => {
    let calls = 0
    fakeApi({
      "GET /chats": () =>
        ++calls === 1 ? problem(500, "internal") : list([chat()]),
    })
    const { ui } = page()
    const { user } = await renderSignedIn(ui)
    expect(await screen.findByText("Could not load chats")).toBeVisible()
    await user.click(screen.getByRole("button", { name: /Retry|Try again/ }))
    expect(
      await screen.findByRole("link", { name: "Slow checkout" })
    ).toBeVisible()
  })

  it("asks for the page and page size in the address", async () => {
    const api = fakeApi({
      "GET /chats": list([chat({ id: "c101", title: "Chat 101" })], 230),
    })
    await renderSignedIn(page({ page: 2, page_size: 100 }).ui)
    expect(
      await screen.findByRole("link", { name: "Chat 101" })
    ).toBeInTheDocument()
    expect(Object.fromEntries(api.requests[0]?.search ?? [])).toEqual({
      started_at_home: "true",
      limit: "100",
      offset: "100",
    })
    expect(screen.getByText("101-200 of 230 chats")).toBeInTheDocument()
    expect(screen.getByRole("link", { name: "Next page" })).toHaveAttribute(
      "href",
      "/?page=3&page_size=100"
    )
    expect(screen.getByRole("link", { name: "Previous page" })).toHaveAttribute(
      "href",
      "/?page_size=100"
    )
  })

  it("keeps the filters in the page links", async () => {
    fakeApi({ "GET /chats": list([chat()], 120) })
    await renderSignedIn(page({ q: "slow", state: "archived" }).ui)
    expect(
      await screen.findByRole("link", { name: "Next page" })
    ).toHaveAttribute("href", "/?q=slow&state=archived&page=2")
  })

  it("says when a page has no rows and links to the last one", async () => {
    fakeApi({ "GET /chats": list([], 120) })
    await renderSignedIn(page({ page: 9 }).ui)
    expect(await screen.findByText("Page 9 has no rows.")).toBeVisible()
    expect(screen.getByRole("link", { name: "Go to page 3" })).toHaveAttribute(
      "href",
      "/?page=3"
    )
  })

  it("renames and pins a chat from its menu", async () => {
    const api = fakeApi({
      "GET /chats": list([chat()]),
      "PATCH /runs/c1": {
        request: fixture(componentSchemas.AgentRequest, {
          id: "c1",
          observation_rename: "kept",
        }),
      },
    })
    const { ui } = page()
    const { user } = await renderSignedIn(ui)
    await user.click(
      await screen.findByRole("button", { name: "Chat actions: Slow checkout" })
    )
    await user.click(await screen.findByRole("menuitem", { name: "Rename" }))
    const title = screen.getByRole("textbox", { name: "Chat title" })
    await user.clear(title)
    await user.type(title, "Checkout errors{Enter}")
    await waitFor(() =>
      expect(api.sent("PATCH", "/runs/c1")[0]?.body).toEqual({
        title: "Checkout errors",
      })
    )

    await user.click(
      await screen.findByRole("button", { name: "Chat actions: Slow checkout" })
    )
    await user.click(await screen.findByRole("menuitem", { name: "Pin" }))
    await waitFor(() =>
      expect(api.sent("PATCH", "/runs/c1").at(-1)?.body).toEqual({
        pinned: true,
      })
    )
  })

  it("leaves a rename unchanged on Escape", async () => {
    const api = fakeApi({ "GET /chats": list([chat()]) })
    const { ui } = page()
    const { user } = await renderSignedIn(ui)
    await user.click(
      await screen.findByRole("button", { name: "Chat actions: Slow checkout" })
    )
    await user.click(await screen.findByRole("menuitem", { name: "Rename" }))
    fireEvent.keyDown(screen.getByRole("textbox", { name: "Chat title" }), {
      key: "Escape",
    })
    expect(
      await screen.findByRole("link", { name: "Slow checkout" })
    ).toBeInTheDocument()
    expect(api.sent("PATCH", "/runs/c1")).toEqual([])
  })

  it("deletes a chat with the observation it saved", async () => {
    const api = fakeApi({
      "GET /chats": list([chat()]),
      "GET /runs": {
        requests: [summary()],
        next_cursor: null,
        summary: null,
      },
      "GET /observations/o1": fixture(componentSchemas.ObservationEnvelope, {
        observation: { id: "o1", allowed_actions: ["delete"] },
      }),
      "DELETE /observations/o1": undefined,
      "POST /chats/c1/archive": undefined,
    })
    const { ui } = page()
    const { user } = await renderSignedIn(ui)
    await user.click(
      await screen.findByRole("button", { name: "Chat actions: Slow checkout" })
    )
    await user.click(await screen.findByRole("menuitem", { name: "Archive" }))

    const dialog = await screen.findByRole("alertdialog", {
      name: "Archive this chat?",
    })
    expect(
      await within(dialog).findByText(
        /The answer stays in the observation "Slow checkout"/
      )
    ).toBeVisible()
    await user.click(
      await within(dialog).findByRole("checkbox", {
        name: 'Also delete the observation "Slow checkout"',
      })
    )
    await user.click(
      within(dialog).getByRole("button", {
        name: "Archive chat and delete observation",
      })
    )
    await waitFor(() =>
      expect(api.sent("POST", "/chats/c1/archive")).toHaveLength(1)
    )
    expect(api.sent("DELETE", "/observations/o1")).toHaveLength(1)
  })

  it.each([
    [
      "DELETE /observations/o1",
      /The observation could not be deleted, so the chat was kept/,
    ],
    ["POST /chats/c1/archive", /Refused\./],
  ])("keeps the dialog open when %s fails", async (failing, text) => {
    const api = fakeApi({
      "GET /chats": list([chat()]),
      "GET /runs": {
        requests: [summary()],
        next_cursor: null,
        summary: null,
      },
      "GET /observations/o1": fixture(componentSchemas.ObservationEnvelope, {
        observation: { id: "o1", allowed_actions: ["delete"] },
      }),
      "DELETE /observations/o1": undefined,
      "POST /chats/c1/archive": undefined,
      [failing]: problem(403, "forbidden"),
    })
    const { ui } = page()
    const { user } = await renderSignedIn(ui)
    await user.click(
      await screen.findByRole("button", { name: "Chat actions: Slow checkout" })
    )
    await user.click(await screen.findByRole("menuitem", { name: "Archive" }))
    const dialog = await screen.findByRole("alertdialog")
    await user.click(await within(dialog).findByRole("checkbox"))
    await user.click(
      within(dialog).getByRole("button", { name: /Archive chat/ })
    )
    expect(await within(dialog).findByText(text)).toBeVisible()
    await user.click(within(dialog).getByRole("button", { name: "Cancel" }))
    await waitFor(() => expect(screen.queryByRole("alertdialog")).toBeNull())
    expect(api.sent("POST", "/chats/c1/archive").length).toBeLessThanOrEqual(1)
  })
})
