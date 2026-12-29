import { screen, waitFor, within } from "@testing-library/react"
import { describe, expect, it, vi } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { Toaster } from "@/components/ui/sonner"
import { fixture, type Partially } from "@/test/api-fixtures"
import { editor, fakeApi, problem, renderSignedIn } from "@/test/signed-in"

import type { BlockVersion } from "../page-history-queries"
import type { Observation } from "../queries"
import PageHistory from "./page-history"

const actor = {
  kind: "user" as const,
  id: editor.id,
  name: editor.name,
  origin: "web" as const,
  run_id: null,
  client: null,
  label: editor.name,
}

function version(
  id: string,
  number: number,
  hour: number,
  patch: Partially<BlockVersion> = {}
): BlockVersion {
  return fixture(componentSchemas.ObservationBlockVersion, {
    block_id: id,
    version: number,
    kind: "text",
    state: "live",
    position: 0,
    width: "full",
    snapshot_id: null,
    run_id: null,
    agent_text: false,
    removed: false,
    author: actor,
    created_at: new Date(Date.UTC(2026, 11, 4, hour)).toISOString(),
    ...patch,
  })
}

const now = "2026-12-04T13:00:00Z"

const observation: Observation = fixture(componentSchemas.Observation, {
  id: "o1",
  title: "Checkout",
  findings: [],
  blocks: [
    fixture(componentSchemas.ObservationBlock, {
      id: "a",
      kind: "text",
      state: "live",
      position: 0,
      version: 2,
      body: { markdown: "Errors fell at noon" },
    }),
  ],
})

const versions = [
  version("s", 2, 12, {
    kind: "snapshot",
    position: 1,
    removed: true,
    body: { snapshot_id: "snap1" },
    snapshot_id: "snap1",
  }),
  version("a", 2, 11, { body: { markdown: "Errors fell at noon" } }),
  version("s", 1, 10, {
    kind: "snapshot",
    position: 1,
    body: { snapshot_id: "snap1" },
    snapshot_id: "snap1",
  }),
  version("a", 1, 9, { body: { markdown: "Errors rose at noon" } }),
]

async function open(extra: Record<string, unknown> = {}, canRestore = true) {
  const api = fakeApi({
    "GET /observations/o1/history": {
      versions,
      updated_at: now,
      next_cursor: null,
    },
    ...extra,
  })
  const onClose = vi.fn()
  const view = await renderSignedIn(
    <>
      <Toaster />
      <PageHistory
        observation={observation}
        canRestore={canRestore}
        onClose={onClose}
      />
    </>,
    { url: "/o/o1" }
  )
  const list = await screen.findByRole("list", { name: "Versions" })
  return { ...view, api, onClose, list }
}

describe("the version history", () => {
  it("shows the page after the latest change, and a removed snapshot without its picture", async () => {
    const { list, api } = await open()
    expect(
      screen.getByText("Green was added and red was removed")
    ).toBeVisible()
    expect(screen.getByText(/^A snapshot was here/)).toBeVisible()
    expect(screen.getByText("Errors fell at noon")).toBeVisible()
    expect(
      within(list).getByRole("button", { current: true })
    ).toHaveAccessibleDescription("Removed a snapshot")
    expect(
      screen.queryByRole("button", { name: "Restore the page to this time" })
    ).toBeNull()
    expect(api.sent("GET", "/snapshots/snap1")).toEqual([])
  })

  it("brings the first change of a version into view", async () => {
    const scrolled = vi
      .spyOn(Element.prototype, "scrollIntoView")
      .mockImplementation(() => undefined)
    const { user, list } = await open()
    const [, words] = within(list).getAllByRole("button")
    scrolled.mockClear()
    await user.click(words!)
    await waitFor(() => expect(scrolled).toHaveBeenCalled())
    expect(scrolled.mock.contexts[0]).toHaveTextContent(/Errors/)
    scrolled.mockRestore()
  })

  it("marks the words that an earlier entry added and removed", async () => {
    const { user, list } = await open()
    const [, edited] = within(list).getAllByRole("button", { name: /Ada/ })
    if (edited === undefined) throw new Error("no second entry")
    await user.click(edited)
    expect((await screen.findByText("rose")).tagName).toBe("DEL")
    expect(screen.getByText("fell").tagName).toBe("INS")
  })

  it("restores the page to the time of an entry", async () => {
    const { user, list, api, onClose } = await open({
      "POST /observations/o1/history/restore": fixture(
        componentSchemas.ObservationEnvelope,
        {}
      ),
    })
    const entries = within(list).getAllByRole("button", { name: /Ada/ })
    const oldest = entries.at(-1)
    if (oldest === undefined) throw new Error("no entries")
    await user.click(oldest)
    await user.click(
      await screen.findByRole("button", {
        name: "Restore the page to this time",
      })
    )
    await waitFor(() => expect(onClose).toHaveBeenCalled())
    expect(
      api.sent("POST", "/observations/o1/history/restore")[0]?.body
    ).toEqual({ at: "2026-12-04T09:00:00.000Z", updated_at: now })
  })

  it("restores one block, and says when the page changed meanwhile", async () => {
    const { user, list, api, onClose } = await open({
      "POST /blocks/a/restore": problem(409, "version_conflict"),
    })
    const oldest = within(list).getAllByRole("button", { name: /Ada/ }).at(-1)
    if (oldest === undefined) throw new Error("no entries")
    await user.click(oldest)
    await user.click(
      await screen.findByRole("button", { name: /^Restore this block/ })
    )
    expect(
      await screen.findByText(/^The page changed in the meantime/)
    ).toBeInTheDocument()
    expect(api.sent("POST", "/blocks/a/restore")[0]?.body).toEqual({
      version: 2,
      to_version: 1,
    })
    expect(onClose).not.toHaveBeenCalled()
  })

  it("lets a reader look without restoring", async () => {
    const { user, list } = await open({}, false)
    const oldest = within(list).getAllByRole("button", { name: /Ada/ }).at(-1)
    if (oldest === undefined) throw new Error("no entries")
    await user.click(oldest)
    expect(await screen.findByText("Errors rose at noon")).toBeVisible()
    expect(screen.queryByRole("button", { name: /^Restore/ })).toBeNull()
  })
})
