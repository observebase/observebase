import { act, screen, waitFor, within } from "@testing-library/react"
import { describe, expect, it } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture, type Partially } from "@/test/api-fixtures"
import { asRole, problem, renderApp, type Routes } from "@/test/web-app"

import {
  changesOf,
  draftErrors,
  draftOf,
  parseKnowledgeFilter,
  parseServices,
} from "./entry"
import type { KnowledgeEntry } from "./queries"

const entryId = "0a1b2c3d-0000-4000-8000-0000000000a1"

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
      [`GET /knowledge/${entryId}`]: entry(),
      ...routes,
    },
  })
}

describe("Knowledge page", () => {
  it("lists entries", async () => {
    app("/knowledge")
    const entries = await screen.findByRole("list", {
      name: "Runbooks and lessons",
    })
    expect(within(entries).getByRole("link")).toHaveAttribute(
      "href",
      `/knowledge/${entryId}`
    )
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
    await user.click(await screen.findByRole("button", { name: "Delete" }))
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
  })

  it("refuses too many services", () => {
    const services = Array.from({ length: 11 }, (_, i) => `s${i}`).join(",")
    expect(draftErrors({ ...draftOf(content), services }).services).toBe(
      "Name at most 10 services."
    )
  })
})
