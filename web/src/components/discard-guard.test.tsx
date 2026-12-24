import { useState } from "react"
import { screen, waitFor } from "@testing-library/react"
import { describe, expect, it, vi } from "vitest"

import { renderWithProviders } from "@/test/render"
import { must } from "@/test/must"

import { leavesPage, useDiscardGuard } from "./discard-guard"

describe("leavesPage", () => {
  it("holds a new path and a hash-only move, and lets a search change through", () => {
    expect(
      leavesPage({ pathname: "/a", search: {} }, { pathname: "/b", search: {} })
    ).toBe(true)
    expect(
      leavesPage({ pathname: "/a", search: {} }, { pathname: "/a", search: {} })
    ).toBe(true)
    expect(
      leavesPage(
        { pathname: "/a", search: {} },
        { pathname: "/a", search: { page: 2 } }
      )
    ).toBe(false)
  })
})

function Form({ onClose }: { onClose: () => void }) {
  const [text, setText] = useState("")
  const guard = useDiscardGuard({
    unsaved: text !== "",
    title: "Discard this note?",
  })
  return (
    <>
      <input
        aria-label="Note"
        value={text}
        onChange={(event) => setText(event.target.value)}
      />
      <button type="button" onClick={() => guard.confirm(onClose)}>
        Cancel
      </button>
      <button type="button" onClick={() => guard.leave(onClose)}>
        Save
      </button>
      {guard.dialog}
    </>
  )
}

const route = { path: "/form", url: "/form" }

describe("useDiscardGuard", () => {
  it("closes at once when nothing changed", async () => {
    const onClose = vi.fn()
    const { user } = renderWithProviders(<Form onClose={onClose} />, { route })
    await user.click(await screen.findByRole("button", { name: "Cancel" }))
    expect(onClose).toHaveBeenCalledOnce()
    expect(screen.queryByRole("alertdialog")).toBeNull()
  })

  it("asks before throwing away an edit and closes only on Discard", async () => {
    const onClose = vi.fn()
    const { user } = renderWithProviders(<Form onClose={onClose} />, { route })
    await user.type(await screen.findByRole("textbox", { name: "Note" }), "x")
    await user.click(screen.getByRole("button", { name: "Cancel" }))
    const dialog = await screen.findByRole("alertdialog")
    expect(dialog).toHaveTextContent("Discard this note?")
    await user.click(screen.getByRole("button", { name: "Keep editing" }))
    expect(onClose).not.toHaveBeenCalled()
    await user.click(screen.getByRole("button", { name: "Cancel" }))
    await user.click(await screen.findByRole("button", { name: "Discard" }))
    expect(onClose).toHaveBeenCalledOnce()
  })

  it("holds a navigation away until the edit is discarded", async () => {
    const { user, router } = renderWithProviders(
      <Form onClose={() => undefined} />,
      { route }
    )
    const app = must(router ?? undefined)
    await user.type(await screen.findByRole("textbox", { name: "Note" }), "x")
    void app.navigate({ to: "/users" })
    await user.click(await screen.findByRole("button", { name: "Discard" }))
    await waitFor(() => expect(app.state.location.pathname).toBe("/users"))
  })

  it("lets a save leave without asking", async () => {
    const { user, router } = renderWithProviders(
      <Form
        onClose={() =>
          void must(router ?? undefined).navigate({ to: "/settings" })
        }
      />,
      { route }
    )
    await user.type(await screen.findByRole("textbox", { name: "Note" }), "x")
    await user.click(screen.getByRole("button", { name: "Save" }))
    await waitFor(() =>
      expect(must(router ?? undefined).state.location.pathname).toBe(
        "/settings"
      )
    )
    expect(screen.queryByRole("alertdialog")).toBeNull()
  })
})
