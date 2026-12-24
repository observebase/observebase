import { cleanup, screen, waitFor } from "@testing-library/react"
import { afterEach, describe, expect, it } from "vitest"

import { useLayoutStore } from "@/dashboards/edit/layout-store"
import { invalidateSession, refreshSession } from "@/lib/auth"
import type { Dashboard } from "@/spec"
import {
  envelopeFixture,
  fakeServer,
  renderRoute,
  session,
} from "@/test/dashboard-app"

const key = "observebase-panel-draft:dash1:t1"

function specWith(panel: { title: string; content: string }): Dashboard {
  return {
    specVersion: "0",
    title: "Checkout",
    time: { from: "now-1h", to: "now" },
    panels: [
      {
        id: "t1",
        type: "text",
        gridPos: { x: 0, y: 0, w: 12, h: 4 },
        ...panel,
      },
    ],
  }
}

const base = { title: "Notes", content: "Read me" }

function keep(stored: string) {
  sessionStorage.setItem(key, stored)
}

function keepDraft(title: string) {
  const [panel] = specWith(base).panels
  keep(JSON.stringify({ base: panel, panel: { ...panel, title } }))
}

async function open(current = base) {
  invalidateSession()
  let signedIn = true
  fakeServer({
    "GET /auth/session": () =>
      signedIn ? session("editor") : { authenticated: false },
    "GET /dashboards/{id}": envelopeFixture(specWith(current)),
    "GET /datasources": { datasources: [] },
  })
  const app = renderRoute("/d/dash1/checkout?panel=t1&edit=query")
  const title = await screen.findByLabelText("Title")
  async function endSession() {
    signedIn = false
    await refreshSession()
  }
  return { ...app, title, endSession }
}

const offer = "Your unsaved changes were kept."

afterEach(() => {
  useLayoutStore.getState().end()
  localStorage.clear()
})

describe("a draft kept when the session ended", () => {
  it("is laid over the panel as it is now", async () => {
    keepDraft("My title")
    const { user, title } = await open({ title: "Notes", content: "Changed" })
    expect(screen.getByText(offer)).toBeInTheDocument()
    expect(title).toHaveValue("Notes")
    await user.click(screen.getByRole("button", { name: "Restore my changes" }))
    expect(title).toHaveValue("My title")
    expect(screen.queryByText(offer)).not.toBeInTheDocument()
    expect(screen.getByLabelText("Content")).toHaveValue("Changed")
  })

  it("is gone for good once discarded", async () => {
    keepDraft("My title")
    const { user, title } = await open()
    await user.click(screen.getByRole("button", { name: "Discard them" }))
    expect(screen.queryByText(offer)).not.toBeInTheDocument()
    expect(title).toHaveValue("Notes")
    expect(sessionStorage.getItem(key)).toBeNull()
  })

  it.each([
    ["is not JSON", "{"],
    [
      "is of another panel",
      JSON.stringify({
        base: { id: "x", title: "Theirs" },
        panel: { id: "x", title: "Mine" },
      }),
    ],
  ])("is not offered when what was stored %s", async (_, stored) => {
    keep(stored)
    await open()
    expect(screen.queryByText(offer)).not.toBeInTheDocument()
  })
})

describe("keeping a draft", () => {
  it("stores an edit, and nothing once it is undone", async () => {
    const { user, title } = await open()
    await user.type(title, "!")
    await waitFor(() =>
      expect(sessionStorage.getItem(key)).toContain('"title":"Notes!"')
    )
    await user.type(title, "{Backspace}")
    expect(screen.getByText("No changes")).toBeInTheDocument()
    expect(sessionStorage.getItem(key)).toBeNull()
  })

  it("keeps the edit when the editor closes because the session ended", async () => {
    const { user, title, endSession } = await open()
    await user.type(title, "!")
    await endSession()
    cleanup()
    const again = await open()
    await again.user.click(
      screen.getByRole("button", { name: "Restore my changes" })
    )
    expect(again.title).toHaveValue("Notes!")
  })

  it("forgets the edit when the editor closes with the session still open", async () => {
    const { user, title } = await open()
    await user.type(title, "!")
    await waitFor(() => expect(sessionStorage.getItem(key)).not.toBeNull())
    cleanup()
    expect(sessionStorage.getItem(key)).toBeNull()
  })
})
