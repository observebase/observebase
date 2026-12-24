import { screen, waitFor } from "@testing-library/react"
import { describe, expect, it } from "vitest"

import { editor, fakeApi, renderSignedIn } from "@/test/signed-in"

import { DashboardNotFound } from "./not-found"

describe("DashboardNotFound", () => {
  it("leads back to the dashboards list and offers no account actions", async () => {
    fakeApi({})
    await renderSignedIn(<DashboardNotFound />, {
      principal: { ...editor, role: "admin" },
    })
    expect(await screen.findByText("Dashboard not found")).toBeVisible()
    expect(
      screen.getByRole("link", { name: "Back to dashboards" })
    ).toHaveAttribute("href", "/dashboards")
    expect(screen.queryByRole("button", { name: "Sign out" })).toBeNull()
    expect(screen.queryByRole("link", { name: "API keys" })).toBeNull()
    await waitFor(() =>
      expect(document.title).toBe("Dashboard not found - Observebase")
    )
  })
})
