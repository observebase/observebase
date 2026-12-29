import { useState } from "react"
import { act, screen, waitFor } from "@testing-library/react"
import type { Editor } from "@tiptap/core"
import { EditorView } from "@tiptap/pm/view"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { Toaster } from "@/components/ui/sonner"
import { getSession, invalidateSession, type Principal } from "@/lib/auth"
import { catchUpWithSession } from "@/lib/session-sync"
import { fixture } from "@/test/api-fixtures"
import {
  ActionsHost,
  editor as ada,
  fakeApi,
  problem,
  renderSignedIn,
  type SentRequest,
} from "@/test/signed-in"

import { ObservationPage } from "./observation-page"
import { useUnsent } from "./unsent-text"

const dev: Principal = { ...ada, id: "u2", name: "Dev Patel" }
const words = "Errors rose"
const notice = /Your latest changes to "Checkout" are not saved/

function server({ canEdit = true } = {}) {
  const held = { person: ada, savesFail: true }
  const savedBy: string[] = []
  let version = 1
  let markdown = words
  const blocks = () => [
    fixture(componentSchemas.ObservationBlock, {
      id: "b1",
      observation_id: "o1",
      kind: "text",
      state: "live",
      width: "full",
      height: null,
      position: 0,
      version,
      run_id: null,
      agent_text: false,
      body: { markdown },
      allowed_actions: canEdit ? ["update", "remove"] : [],
    }),
  ]
  const api = fakeApi({
    "GET /auth/session": () => ({
      authenticated: true,
      principal: held.person,
    }),
    "GET /observations/o1": () =>
      fixture(componentSchemas.ObservationEnvelope, {
        chat_id: null,
        observation: fixture(componentSchemas.Observation, {
          id: "o1",
          title: "Checkout",
          state: "open",
          findings: [],
          allowed_actions: canEdit ? ["update"] : [],
          blocks: blocks(),
        }),
        permissions: {
          comment: true,
          edit: canEdit,
          manage: false,
          create: canEdit,
        },
      }),
    "GET /observations/o1/rcas": { rcas: [] },
    "GET /observations/o1/timeline": { entries: [], next_cursor: null },
    "GET /observations/o1/follow-ups": { follow_ups: [] },
    "GET /observations/o1/suggestions": { suggestions: [] },
    "GET /agent": fixture(componentSchemas.AgentInfo, { available: true }),
    "GET /threads": {
      threads: [],
      messages: [],
      next_cursor: null,
      can_comment: true,
    },
    "POST /observations/o1/edits": ({ body }: SentRequest) => {
      savedBy.push(held.person.id)
      if (held.savesFail) return problem(503, "unavailable", "try later")
      const { changes } = body as {
        changes: { body: { markdown: string } }[]
      }
      markdown = changes[0]?.body.markdown ?? markdown
      version += 1
      return { blocks: blocks(), ids: {}, updated_at: "2026-12-04T12:00:00Z" }
    },
  })
  return { api, held, savedBy }
}

function Tab() {
  const [isOpen, setIsOpen] = useState(true)
  return (
    <>
      <Toaster />
      <button type="button" onClick={() => setIsOpen(!isOpen)}>
        {isOpen ? "Leave" : "Open"}
      </button>
      {isOpen ? (
        <ActionsHost>
          <ObservationPage
            observationId="o1"
            onThreadChange={vi.fn()}
            rca={{ open: false, onOpenChange: vi.fn() }}
          />
        </ActionsHost>
      ) : null}
    </>
  )
}

async function openTab(held: { person: Principal }) {
  invalidateSession()
  const view = await renderSignedIn(<Tab />, {
    url: "/o/o1",
    asksSession: true,
  })
  return {
    ...view,
    signIn: async (person: Principal) => {
      held.person = person
      await act(async () => {
        catchUpWithSession(view.router, view.queryClient)
        await vi.waitFor(async () => {
          const session = await getSession()
          expect(session).toMatchObject({ principal: { id: person.id } })
        })
      })
    },
  }
}

async function pageField() {
  return await screen.findByRole("textbox", { name: "Page" })
}

async function typeOnPage(text: string) {
  const field = (await pageField()) as HTMLElement & { editor: Editor }
  const { editor } = field
  act(() => {
    editor.view.dispatch(editor.state.tr.insertText(text, 2 + words.length))
  })
}

async function nextRetry() {
  await act(async () => {
    window.dispatchEvent(new Event("online"))
    await new Promise((done) => setTimeout(done, 2_500))
  })
}

beforeEach(() => {
  vi.spyOn(EditorView.prototype, "coordsAtPos").mockReturnValue({
    left: 40,
    right: 40,
    top: 100,
    bottom: 120,
  })
})

afterEach(() => {
  vi.unstubAllGlobals()
  vi.restoreAllMocks()
  useUnsent.setState({ drafts: {}, opened: null })
})

describe("when another person signs in in the same tab", () => {
  it("keeps the text of a failed save for its writer, and never sends it", async () => {
    const { held, savedBy } = server()
    const { user, signIn, unmount } = await openTab(held)
    await typeOnPage(" at noon")
    await user.click(screen.getByRole("button", { name: "Leave" }))
    expect(await screen.findByText(notice)).toBeVisible()
    expect(new Set(savedBy)).toEqual(new Set([ada.id]))

    held.savesFail = false
    await signIn(dev)
    await waitFor(() =>
      expect(screen.queryByText(notice)).not.toBeInTheDocument()
    )
    await user.click(screen.getByRole("button", { name: "Open" }))
    expect(await pageField()).toHaveTextContent(words)
    await nextRetry()
    expect(await pageField()).not.toHaveTextContent("at noon")
    expect(savedBy).not.toContain(dev.id)

    await user.click(screen.getByRole("button", { name: "Leave" }))
    await signIn(ada)
    await user.click(screen.getByRole("button", { name: "Open" }))
    await waitFor(async () =>
      expect(await pageField()).toHaveTextContent("Errors rose at noon")
    )
    await waitFor(() => expect(savedBy.at(-1)).toBe(ada.id))
    expect(savedBy).not.toContain(dev.id)
    unmount()
  })

  it("shows the text of the server while the page stays open", async () => {
    const { held, savedBy } = server()
    const { signIn, unmount } = await openTab(held)
    await typeOnPage(" at noon")
    await waitFor(() => expect(savedBy).toHaveLength(1), { timeout: 3000 })
    held.savesFail = false
    await signIn(dev)
    await waitFor(async () =>
      expect(await pageField()).not.toHaveTextContent("at noon")
    )
    await nextRetry()
    expect(savedBy).toEqual([ada.id])
    expect(screen.queryByText(notice)).not.toBeInTheDocument()

    await signIn(ada)
    await waitFor(async () =>
      expect(await pageField()).toHaveTextContent("Errors rose at noon")
    )
    await waitFor(() => expect(savedBy).toEqual([ada.id, ada.id]))
    unmount()
  })

  it("hides an unsent suggestion while the page stays open", async () => {
    const { held } = server({ canEdit: false })
    const { user, signIn, unmount } = await openTab(held)
    await user.click(await screen.findByText(words))
    const name = /Your change to/
    expect(await screen.findByRole("textbox", { name })).toBeVisible()
    await signIn(dev)
    await waitFor(() =>
      expect(screen.queryByRole("textbox", { name })).not.toBeInTheDocument()
    )
    await signIn(ada)
    expect(await screen.findByRole("textbox", { name })).toBeVisible()
    unmount()
  })
})
