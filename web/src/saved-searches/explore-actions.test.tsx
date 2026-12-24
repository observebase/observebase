import { useState, type ReactNode } from "react"
import {
  act,
  renderHook,
  screen,
  waitFor,
  within,
} from "@testing-library/react"
import { afterEach, describe, expect, it, vi } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { ActionsHostContext } from "@/shell/top-row-actions"
import { fixture } from "@/test/api-fixtures"
import { problem, renderPage, type Routes } from "@/test/web-app"

import type { SearchDraft } from "./draft"
import { ExploreActions } from "./explore-actions"
import { OpenSavedSearch } from "./open-saved-search"
import { useLeaveAskOnSavedOpen, useSavedOpens } from "./saved-open"
import { SaveSearchDialog } from "./save-search-dialog"

const payments = fixture(componentSchemas.Folder, {
  id: "f1",
  title: "Payments",
  personal: false,
  general: false,
  permissions: { manage: false, edit: true, comment: true, create: true },
})
const mine = fixture(componentSchemas.Folder, {
  id: "f3",
  title: "ada@example.com",
  personal: true,
  own: true,
  permissions: { manage: true, edit: true, comment: true, create: true },
})

function savedSearch(id: string, title: string, edit = true) {
  return fixture(componentSchemas.SavedSearch, {
    id,
    kind: "logs",
    title,
    datasource_uid: "loki",
    query: '{app="cart"}',
    filters: {},
    from: "now-1h",
    to: "now",
    folder: { id: "f1", title: "Payments", personal: false },
    permissions: { edit },
  })
}

const draft: SearchDraft = {
  kind: "logs",
  datasource_uid: "loki",
  query: '{app="cart"} |= "error"',
  from: "now-1h",
  to: "now",
}

function Host({ children }: { children: ReactNode }) {
  return (
    <ActionsHostContext value={document.body}>{children}</ActionsHostContext>
  )
}

function Actions({ saveBlocked }: { saveBlocked?: string }) {
  const [saving, setSaving] = useState(false)
  const trigger = { current: null }
  return (
    <Host>
      <ExploreActions
        kind="logs"
        range={{ from: "now-1h", to: "now" }}
        onRangeChange={() => undefined}
        tail={{ on: false, blocked: undefined, toggle: () => undefined }}
        saveBlocked={saveBlocked}
        saveTrigger={trigger}
        onSave={() => setSaving(true)}
        shareHref="http://localhost/logs/loki?q=x"
      />
      <SaveSearchDialog
        draft={draft}
        open={saving}
        onOpenChange={setSaving}
        finalFocus={() => true}
      />
    </Host>
  )
}

function renderActions(routes: Routes = {}, saveBlocked?: string) {
  return renderPage(
    <Actions {...(saveBlocked === undefined ? {} : { saveBlocked })} />,
    {
      routes: {
        "GET /folders": { folders: [payments, mine] },
        "GET /saved-searches": {
          saved_searches: [savedSearch("s1", "Checkout errors")],
          next_cursor: null,
        },
        ...routes,
      },
    }
  )
}

function phone(matches: boolean) {
  const real = window.matchMedia.bind(window)
  vi.spyOn(window, "matchMedia").mockImplementation((query) =>
    Object.defineProperty(real(query), "matches", { value: matches })
  )
}

afterEach(() => {
  vi.unstubAllGlobals()
  vi.restoreAllMocks()
})

describe("Save search", () => {
  it("saves the search into the personal folder under its query", async () => {
    const { user, calls } = renderActions({
      "POST /saved-searches": savedSearch("s2", '{app="cart"} |= "error"'),
    })
    await user.click(await screen.findByRole("button", { name: "Save search" }))
    const dialog = await screen.findByRole("dialog", { name: "Save search" })
    expect(within(dialog).getByLabelText("Title")).toHaveValue(
      '{app="cart"} |= "error"'
    )
    await waitFor(() => {
      expect(within(dialog).getByRole("combobox")).toHaveTextContent(
        "ada@example.com"
      )
    })
    await user.click(within(dialog).getByRole("button", { name: "Save" }))
    expect(
      await screen.findByText(
        `Saved "{app="cart"} |= "error"" in ada@example.com`
      )
    ).toBeInTheDocument()
    expect(calls("POST", "/saved-searches")[0]?.body).toEqual({
      ...draft,
      title: '{app="cart"} |= "error"',
      folder_id: "f3",
    })
  })

  it("saves under a new title into the chosen folder", async () => {
    const { user, calls } = renderActions({
      "POST /saved-searches": savedSearch("s2", "Cart errors"),
    })
    await user.click(await screen.findByRole("button", { name: "Save search" }))
    const dialog = await screen.findByRole("dialog")
    const title = within(dialog).getByLabelText("Title")
    await user.clear(title)
    expect(
      within(dialog).getByRole("button", { name: "Save" })
    ).toHaveAttribute("aria-disabled", "true")
    expect(within(dialog).getByRole("alert")).toHaveTextContent(
      "Name the search."
    )
    expect(title).toHaveAttribute("aria-invalid", "true")
    await user.type(title, " Cart errors ")
    expect(within(dialog).queryByRole("alert")).not.toBeInTheDocument()
    await user.click(await within(dialog).findByRole("combobox"))
    await user.click(await screen.findByRole("option", { name: "Payments" }))
    await user.click(within(dialog).getByRole("button", { name: "Save" }))
    expect(
      await screen.findByText('Saved "Cart errors" in Payments')
    ).toBeInTheDocument()
    expect(calls("POST", "/saved-searches")[0]?.body).toMatchObject({
      title: "Cart errors",
      folder_id: "f1",
    })
  })

  it("keeps the dialog open with the problem when saving fails", async () => {
    const { user } = renderActions({
      "POST /saved-searches": problem(400, "invalid", "Query too long"),
    })
    await user.click(await screen.findByRole("button", { name: "Save search" }))
    const dialog = await screen.findByRole("dialog")
    await waitFor(() => {
      expect(within(dialog).getByRole("combobox")).toHaveTextContent(
        "ada@example.com"
      )
    })
    await user.click(within(dialog).getByRole("button", { name: "Save" }))
    expect(
      await within(dialog).findByText(/Query too long/)
    ).toBeInTheDocument()
    await user.click(within(dialog).getByRole("button", { name: "Cancel" }))
    await waitFor(() => {
      expect(screen.queryByRole("dialog")).not.toBeInTheDocument()
    })
  })

  it("disables saving with the reason", async () => {
    renderActions({}, "You cannot create in any folder.")
    const save = await screen.findByRole("button", { name: "Save search" })
    expect(save).toBeDisabled()
    expect(save).toHaveAttribute("title", "You cannot create in any folder.")
  })
})

describe("Explore actions", () => {
  it("opens a saved search from the saved searches list", async () => {
    const { user, router } = renderActions()
    const before = useSavedOpens.getState().count
    await user.click(
      await screen.findByRole("button", { name: "Show saved searches" })
    )
    await user.click(
      await screen.findByRole("option", { name: /Checkout errors/ })
    )
    await waitFor(() => {
      expect(router.state.location.pathname).toBe("/logs/loki")
    })
    expect(router.state.location.search).toMatchObject({
      saved: "s1",
      from: "now-1h",
    })
    expect(useSavedOpens.getState().count).toBe(before + 1)
    await waitFor(() => {
      expect(
        screen.getByRole("combobox", { name: "Saved searches" })
      ).toHaveValue("Checkout errors")
    })
  })

  it.each([
    [{ saved_searches: [], next_cursor: null }, "No saved searches yet."],
    [problem(500, "internal", "Store down"), /Store down/],
  ])("says what the saved searches list holds", async (answer, text) => {
    const { user } = renderActions({ "GET /saved-searches": answer })
    const input = await screen.findByRole("combobox", {
      name: "Saved searches",
    })
    await waitFor(() => {
      expect(screen.queryByText("Loading...")).not.toBeInTheDocument()
    })
    await user.click(input)
    expect(await screen.findByText(text)).toBeInTheDocument()
  })

  it("filters saved searches by title or folder", async () => {
    const { user } = renderActions()
    await user.type(
      await screen.findByRole("combobox", { name: "Saved searches" }),
      "zzz"
    )
    expect(
      await screen.findByText("No saved searches match.")
    ).toBeInTheDocument()
    await user.clear(screen.getByRole("combobox", { name: "Saved searches" }))
    await user.type(
      screen.getByRole("combobox", { name: "Saved searches" }),
      "payments"
    )
    expect(
      await screen.findByRole("option", { name: /Checkout errors/ })
    ).toBeInTheDocument()
  })

  it("puts every action in one menu on a phone", async () => {
    phone(true)
    const { user, router } = renderActions()
    await user.click(
      await screen.findByRole("button", { name: "More actions" })
    )
    expect(
      await screen.findByRole("menuitem", { name: "Save search" })
    ).toBeInTheDocument()
    expect(
      screen.getByRole("menuitem", { name: "Copy link" })
    ).toBeInTheDocument()
    await user.click(screen.getByRole("menuitem", { name: "Saved searches" }))
    const item = await screen.findByRole("menuitem", {
      name: "Checkout errors",
    })
    act(() => {
      item.focus()
    })
    await user.keyboard("{Enter}")
    await waitFor(() => {
      expect(router.state.location.pathname).toBe("/logs/loki")
    })
  })

  it("copies the link from the phone menu", async () => {
    phone(true)
    const { user } = renderActions()
    await user.click(
      await screen.findByRole("button", { name: "More actions" })
    )
    await user.click(await screen.findByRole("menuitem", { name: "Copy link" }))
    expect(await screen.findByText("Link copied")).toBeInTheDocument()
    expect(await navigator.clipboard.readText()).toBe(
      "http://localhost/logs/loki?q=x"
    )
  })

  it("says when the link cannot be copied", async () => {
    phone(true)
    const { user } = renderActions()
    vi.spyOn(navigator.clipboard, "writeText").mockRejectedValue(
      new Error("denied")
    )
    await user.click(
      await screen.findByRole("button", { name: "More actions" })
    )
    await user.click(await screen.findByRole("menuitem", { name: "Copy link" }))
    expect(await screen.findByText(/Could not copy/)).toBeInTheDocument()
  })

  it.each([
    [{ saved_searches: [], next_cursor: null }, "No saved searches yet."],
    [problem(500, "internal", "Store down"), /Store down/],
  ])("says what the phone's saved searches hold", async (answer, text) => {
    phone(true)
    const { user } = renderActions({ "GET /saved-searches": answer })
    await user.click(
      await screen.findByRole("button", { name: "More actions" })
    )
    await user.click(screen.getByRole("menuitem", { name: "Saved searches" }))
    expect(await screen.findByText(text)).toBeInTheDocument()
  })
})

describe("OpenSavedSearch", () => {
  function renderOpen(
    current: SearchDraft | undefined,
    edit = true,
    routes: Routes = {},
    savedId = "s1"
  ) {
    const onClose = vi.fn()
    const app = renderPage(
      <OpenSavedSearch
        kind="logs"
        uid="loki"
        savedId={savedId}
        draft={current}
        onClose={onClose}
      />,
      {
        routes: {
          "GET /saved-searches": {
            saved_searches: [savedSearch("s1", "Checkout errors", edit)],
            next_cursor: null,
          },
          ...routes,
        },
      }
    )
    return { ...app, onClose }
  }

  const unchanged: SearchDraft = {
    kind: "logs",
    datasource_uid: "loki",
    query: '{app="cart"}',
    from: "now-1h",
    to: "now",
  }

  it("names the open saved search and its folder", async () => {
    const { user, onClose } = renderOpen(unchanged)
    const status = await screen.findByRole("status")
    expect(status).toHaveTextContent("Saved search Checkout errors in Payments")
    expect(status).not.toHaveTextContent("You changed it")
    await user.click(
      within(status).getByRole("button", { name: "Close the saved search" })
    )
    expect(onClose).toHaveBeenCalledOnce()
  })

  it("shows nothing for a saved search that is not listed", async () => {
    const { calls } = renderOpen(unchanged, true, {}, "gone")
    await waitFor(() => {
      expect(calls("GET", "/saved-searches")).toHaveLength(1)
    })
    expect(screen.queryByRole("status")).not.toBeInTheDocument()
  })

  it("updates the saved search with the changed draft", async () => {
    const { user, calls } = renderOpen(draft, true, {
      "PATCH /saved-searches/s1": savedSearch("s1", "Checkout errors"),
    })
    const status = await screen.findByRole("status")
    expect(status).toHaveTextContent("You changed it.")
    await user.click(
      within(status).getByRole("button", { name: "Update saved search" })
    )
    expect(
      await screen.findByText("Updated Checkout errors")
    ).toBeInTheDocument()
    expect(calls("PATCH", "/saved-searches/s1")[0]?.body).toEqual({
      query: draft.query,
      filters: null,
      from: "now-1h",
      to: "now",
    })
  })

  it("says when an update fails", async () => {
    const { user } = renderOpen(draft, true, {
      "PATCH /saved-searches/s1": problem(500, "internal", "Store down"),
    })
    await user.click(
      await screen.findByRole("button", { name: "Update saved search" })
    )
    expect(await screen.findByText(/Store down/)).toBeInTheDocument()
  })

  it("offers only a new save when the user cannot edit it", async () => {
    renderOpen(draft, false)
    const status = await screen.findByRole("status")
    expect(status).toHaveTextContent("You changed it.")
    expect(
      within(status).queryByRole("button", { name: "Update saved search" })
    ).not.toBeInTheDocument()
  })
})

describe("useLeaveAskOnSavedOpen", () => {
  it.each([
    ["ask", [["code", false]]],
    ["code", []],
  ] as const)(
    "in %s mode moves to code when a saved search opens",
    (mode, moves) => {
      const setMode = vi.fn()
      const { rerender } = renderHook(() => {
        useLeaveAskOnSavedOpen(mode, setMode)
      })
      expect(setMode).not.toHaveBeenCalled()
      act(() => {
        useSavedOpens.getState().bump()
      })
      rerender()
      expect(setMode.mock.calls).toEqual(moves)
    }
  )
})
