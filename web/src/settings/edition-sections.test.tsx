import { screen, within } from "@testing-library/react"
import { afterEach, expect, it, vi } from "vitest"

import type { Edition } from "@/edition/slots"
import { ada, renderApp } from "@/test/web-app"

vi.mock("@/edition", (): { edition: Edition } => ({
  edition: {
    settingsSections: [
      {
        id: "license",
        label: "License",
        shownTo: (principal) => principal.manages_install === true,
        Component: () => <h2>Your license</h2>,
      },
    ],
  },
}))

async function openLicense(managesInstall: boolean) {
  renderApp("/settings#license", {
    principal: { ...ada, manages_install: managesInstall },
  })
  return within(
    await screen.findByRole("navigation", { name: "Settings sections" })
  )
}

afterEach(() => {
  vi.unstubAllGlobals()
  localStorage.clear()
})

it("opens an edition's section by its address and lists it before About", async () => {
  const nav = await openLicense(true)
  expect(
    await screen.findByRole("heading", { name: "Your license", level: 2 })
  ).toBeInTheDocument()
  const labels = nav.getAllByRole("link").map((link) => link.textContent)
  expect(labels.slice(-2)).toEqual(["License", "About this server"])
  expect(nav.getByRole("link", { name: "License" })).toHaveAttribute(
    "aria-current",
    "page"
  )
})

it("leaves out an edition's section for someone it is not shown to", async () => {
  const nav = await openLicense(false)
  expect(
    await screen.findByText(/Settings has no section named "license"/)
  ).toBeInTheDocument()
  expect(nav.queryByRole("link", { name: "License" })).not.toBeInTheDocument()
  expect(
    screen.queryByRole("heading", { name: "Your license" })
  ).not.toBeInTheDocument()
})
