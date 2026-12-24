import { screen } from "@testing-library/react"
import { afterEach, describe, expect, it, vi } from "vitest"

import { serveApi } from "@/test/api-routes"
import { renderWithProviders } from "@/test/render"

import { NewFolderDialog } from "./new-folder-dialog"

afterEach(() => {
  vi.unstubAllGlobals()
})

describe("New folder", () => {
  it("asks for a name when Create folder is pressed with none", async () => {
    const { calls } = serveApi({})
    const { user } = renderWithProviders(
      <NewFolderDialog open onOpenChange={() => {}} onCreated={() => {}} />
    )
    const create = screen.getByRole("button", { name: "Create folder" })
    expect(create).toBeEnabled()
    await user.click(create)
    const name = screen.getByRole("textbox", { name: "Name" })
    expect(name).toHaveAttribute("aria-invalid", "true")
    expect(name).toHaveAccessibleDescription("Enter a folder name.")
    expect(calls("POST", "/folders")).toHaveLength(0)
    await user.type(name, "Payments")
    expect(name).not.toHaveAttribute("aria-invalid")
  })
})
