import { act, screen, waitFor, within } from "@testing-library/react"
import { describe, expect, it } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture, type Partially } from "@/test/api-fixtures"
import { asRole, problem, renderApp, type Routes } from "@/test/web-app"
import { pickAction } from "@/test/menus"

import {
  changesOf,
  choicesFor,
  draftErrors,
  draftOf,
  parseKnowledgeFilter,
  parseServices,
} from "./entry"
import type { KnowledgeEntry, KnowledgeProposal } from "./queries"

const entryId = "0a1b2c3d-0000-4000-8000-0000000000a1"
const proposalId = "0a1b2c3d-0000-4000-8000-0000000000b1"

const content = {
  kind: "runbook" as const,
  title: "Pool is full",
  services: ["checkout"],
  body: "Raise the **limit**.\n\n![chart](https://example.com/x.png)",
}

function entry(patch: Partially<KnowledgeEntry> = {}) {
  return fixture(componentSchemas.KnowledgeEntry, {
    ...content,
    id: entryId,
    version: 1,
    author: { label: "Ada Lovelace" },
    approved_by: "Grace Hopper",
    source_path: null,
    source_gone: false,
    allowed_actions: ["edit", "delete", "suggest"],
    ...patch,
  })
}

function suggestion(patch: Partially<KnowledgeProposal> = {}) {
  return fixture(componentSchemas.KnowledgeProposal, {
    id: proposalId,
    kind: "knowledge",
    knowledge_id: null,
    entry_kind: "runbook",
    state: "open",
    title: content.title,
    summary: content.title,
    revision: 1,
    base_version: null,
    latest_version: null,
    close_reason: null,
    closed_by: null,
    entry: content,
    base: null,
    current: null,
    changed: ["kind", "title", "body", "services"],
    conflicts: [],
    allowed_actions: ["merge", "discard"],
    ...patch,
  })
}

const merged = suggestion({ state: "merged", knowledge_id: entryId })

function list(entries: unknown[], may: { create: boolean; suggest: boolean }) {
  return {
    knowledge: entries,
    next_cursor: null,
    can_create: may.create,
    can_suggest: may.suggest,
  }
}

const editor = { create: true, suggest: true }

function app(url: string, routes: Routes = {}) {
  return renderApp(url, {
    principal: asRole("editor"),
    routes: {
      "GET /knowledge": list([entry()], editor),
      "GET /knowledge/proposals": { proposals: [], next_cursor: null },
      [`GET /knowledge/${entryId}`]: entry(),
      ...routes,
    },
  })
}

describe("Knowledge page", () => {
  it("lists entries and what waits for review", async () => {
    app("/knowledge", {
      "GET /knowledge/proposals": {
        proposals: [suggestion({ title: "Drain the queue" })],
        next_cursor: null,
      },
    })
    const entries = await screen.findByRole("list", {
      name: "Runbooks and lessons",
    })
    expect(within(entries).getByRole("link")).toHaveAttribute(
      "href",
      `/knowledge/${entryId}`
    )
    const waiting = await screen.findByRole("list", {
      name: "Suggestions waiting for review",
    })
    expect(within(waiting).getByRole("link")).toHaveTextContent(
      "Drain the queueNew runbook"
    )
    expect(screen.getByRole("link", { name: "New entry" })).toBeInTheDocument()
  })

  it("offers a Commenter to suggest and a Viewer nothing", async () => {
    const first = app("/knowledge", {
      "GET /knowledge": list([], { create: false, suggest: true }),
    })
    await screen.findByRole("link", { name: "Suggest an entry" })
    first.unmount()
    app("/knowledge", {
      "GET /knowledge": list([], { create: false, suggest: false }),
    })
    await screen.findByText("No knowledge yet.")
    expect(screen.queryByRole("link", { name: /entry/ })).toBeNull()
  })

  it("sends the filters of the address", async () => {
    const { calls } = app("/knowledge?kind=lesson&service=checkout&q=pool", {
      "GET /knowledge": list([], editor),
    })
    await screen.findByText("Nothing matches these filters.")
    const search = calls("GET", "/knowledge")[0]?.search
    expect(search?.get("kind")).toBe("lesson")
    expect(search?.get("service")).toBe("checkout")
    expect(search?.get("q")).toBe("pool")
  })
})

describe("An entry", () => {
  it("shows its text without loading an image", async () => {
    app(`/knowledge/${entryId}`)
    expect(await screen.findByText("limit")).toBeInTheDocument()
    expect(screen.queryByRole("img", { name: "chart" })).toBeNull()
    expect(screen.getByRole("link", { name: /chart/ })).toBeInTheDocument()
    expect(screen.getByText("Approved by Grace Hopper")).toBeInTheDocument()
  })

  it("warns of each change by someone else before it goes over it", async () => {
    let version = 1
    const { user, calls, queryClient } = app(`/knowledge/${entryId}`, {
      [`GET /knowledge/${entryId}`]: () => entry({ version }),
      [`PATCH /knowledge/${entryId}`]: () =>
        calls("PATCH", `/knowledge/${entryId}`).length < 3
          ? problem(409, "knowledge_changed")
          : entry({ version: 4, title: "Pool full" }),
    })
    const save = () => user.click(screen.getByRole("button", { name: "Save" }))
    await user.click(await screen.findByRole("button", { name: "Edit" }))
    const title = screen.getByRole("textbox", { name: "Title" })
    await user.clear(title)
    await user.type(title, "Pool full")
    for (version of [2, 3]) {
      await act(() => queryClient.invalidateQueries())
      await save()
      await screen.findByText(/Someone changed this entry/)
    }
    await save()
    await screen.findByRole("button", { name: "Edit" })
    expect(
      calls("PATCH", `/knowledge/${entryId}`).map((call) => call.body)
    ).toEqual([
      { version: 1, title: "Pool full" },
      { version: 2, title: "Pool full" },
      { version: 3, title: "Pool full" },
    ])
  })

  it("names its file, and warns when that is gone", async () => {
    const first = app(`/knowledge/${entryId}`, {
      [`GET /knowledge/${entryId}`]: entry({
        source_path: "runbooks/pool.md",
        approved_by: null,
        allowed_actions: [],
      }),
    })
    await screen.findByText("From the file runbooks/pool.md")
    expect(screen.queryByRole("button", { name: "Delete" })).toBeNull()
    first.unmount()
    app(`/knowledge/${entryId}`, {
      [`GET /knowledge/${entryId}`]: entry({
        source_path: "runbooks/pool.md",
        source_gone: true,
      }),
    })
    await screen.findByText(/This file is gone/)
  })

  it("is deleted only after a confirmation", async () => {
    const { user, calls, router } = app(`/knowledge/${entryId}`, {
      [`DELETE /knowledge/${entryId}`]: () =>
        new Response(null, { status: 204 }),
    })
    await pickAction(user, "Delete entry")
    expect(calls("DELETE", `/knowledge/${entryId}`)).toHaveLength(0)
    await user.click(
      await screen.findByRole("button", { name: "Delete entry" })
    )
    await waitFor(() =>
      expect(router.state.location.pathname).toBe("/knowledge")
    )
  })

  it("reads as unknown when it cannot be seen", async () => {
    app(`/knowledge/${entryId}`, {
      [`GET /knowledge/${entryId}`]: problem(404, "not_found"),
    })
    await screen.findByText("This entry does not exist or you cannot see it.")
  })
})

describe("A new entry", () => {
  it("names what is missing, then adds it", async () => {
    const { user, calls, router } = app("/knowledge/new", {
      "POST /knowledge": entry(),
    })
    await user.click(await screen.findByRole("button", { name: "Add entry" }))
    expect(
      await screen.findByText(/Title must not be empty/)
    ).toBeInTheDocument()
    await user.type(screen.getByRole("textbox", { name: "Title" }), "Pool")
    await user.type(
      screen.getByRole("textbox", { name: "Services (optional)" }),
      "checkout, Checkout , cart"
    )
    await user.type(screen.getByRole("textbox", { name: "Text" }), "Raise it")
    await user.click(screen.getByRole("button", { name: "Add entry" }))
    await waitFor(() =>
      expect(router.state.location.pathname).toBe(`/knowledge/${entryId}`)
    )
    expect(calls("POST", "/knowledge")[0]?.body).toEqual({
      kind: "runbook",
      title: "Pool",
      services: ["checkout", "cart"],
      body: "Raise it",
    })
  })
})

describe("A suggestion", () => {
  it("opens from the shared proposal address and merges into an entry", async () => {
    const { user, calls, router } = app(`/proposals/${proposalId}`, {
      [`GET /proposals/${proposalId}`]: suggestion(),
      [`POST /proposals/${proposalId}/merge`]: () => Response.json(merged),
    })
    await screen.findByText(/New runbook, waiting for review/)
    expect(router.state.location.pathname).toBe(
      `/knowledge/proposals/${proposalId}`
    )
    await user.click(screen.getByRole("button", { name: "Merge" }))
    await waitFor(() =>
      expect(router.state.location.pathname).toBe(`/knowledge/${entryId}`)
    )
    expect(calls("POST", `/proposals/${proposalId}/merge`)[0]?.body).toEqual({
      revision: 1,
    })
  })

  it("asks for a side of each conflict before it merges", async () => {
    let version = 2
    const { user, calls, queryClient } = app(
      `/knowledge/proposals/${proposalId}`,
      {
        [`GET /proposals/${proposalId}`]: () =>
          suggestion({
            knowledge_id: entryId,
            base_version: 1,
            latest_version: version,
            entry: { ...content, body: "Raise it to 50." },
            base: { ...content, body: "Raise it." },
            current: { ...content, body: "Raise it to 20." },
            changed: ["body"],
            conflicts: ["body"],
          }),
        [`POST /proposals/${proposalId}/merge`]: () => Response.json(merged),
      }
    )
    expect(await screen.findByText(/^\+ Raise it to 50/)).toBeInTheDocument()
    expect(screen.getByText("Raise it to 20.")).toBeInTheDocument()
    await user.click(screen.getByRole("button", { name: "Merge" }))
    expect(calls("POST", `/proposals/${proposalId}/merge`)).toHaveLength(0)
    const take = () =>
      user.click(screen.getByRole("radio", { name: "Take this suggestion's" }))
    await take()
    version = 3
    await act(() => queryClient.invalidateQueries())
    await user.click(screen.getByRole("button", { name: "Merge" }))
    expect(calls("POST", `/proposals/${proposalId}/merge`)).toHaveLength(0)
    await take()
    await user.click(screen.getByRole("button", { name: "Merge" }))
    await waitFor(() =>
      expect(calls("POST", `/proposals/${proposalId}/merge`)[0]?.body).toEqual({
        revision: 1,
        choices: [{ kind: "field", id: "body", take: "theirs" }],
      })
    )
  })

  it("names the version it started from", async () => {
    const { user, calls } = app(`/knowledge/${entryId}`, {
      [`GET /knowledge/${entryId}`]: entry({ allowed_actions: ["suggest"] }),
      "POST /knowledge/proposals": suggestion(),
      [`GET /proposals/${proposalId}`]: suggestion(),
    })
    await user.click(await screen.findByRole("button", { name: /^Suggest/ }))
    await user.type(screen.getByRole("textbox", { name: "Title" }), "!")
    await user.click(screen.getByRole("button", { name: "Suggest change" }))
    await screen.findByText(/New runbook, waiting for review/)
    expect(calls("POST", "/knowledge/proposals")[0]?.body).toEqual({
      knowledge_id: entryId,
      version: 1,
      title: "Pool is full!",
    })
  })

  it("leaves merging to a user who can edit", async () => {
    app(`/knowledge/proposals/${proposalId}`, {
      [`GET /proposals/${proposalId}`]: suggestion({
        allowed_actions: ["discard"],
      }),
    })
    await screen.findByText(/Only a user who can edit knowledge/)
    expect(screen.queryByRole("button", { name: "Merge" })).toBeNull()
    expect(screen.getByRole("button", { name: "Discard" })).toBeInTheDocument()
  })
})

describe("the filters of the address", () => {
  it("drop what is not known or empty", () => {
    expect(
      parseKnowledgeFilter({ kind: "note", service: " ", q: " pool " })
    ).toEqual({ kind: undefined, service: undefined, q: "pool" })
  })
})

describe("the entry rules", () => {
  it("read services and changes", () => {
    expect(parseServices("a, A,, b ")).toEqual(["a", "b"])
    expect(changesOf(content, { ...content, services: [] })).toEqual({
      services: [],
    })
    expect(choicesFor(["body"], {})).toBeNull()
    expect(choicesFor(["body"], { body: "ours" })).toEqual([
      { field: "body", take: "ours" },
    ])
  })

  it("refuses too many services", () => {
    const services = Array.from({ length: 11 }, (_, i) => `s${i}`).join(",")
    expect(draftErrors({ ...draftOf(content), services }).services).toBe(
      "Name at most 10 services."
    )
  })
})
