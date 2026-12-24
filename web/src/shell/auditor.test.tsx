import { screen, waitFor, within } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { afterEach, describe, expect, it, vi } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { heldRoles, roleAtLeast } from "@/lib/roles"
import { fixture } from "@/test/api-fixtures"
import { asRole, renderApp } from "@/test/web-app"

const readable = [
  "/audit/events",
  "/audit/facets",
  "/audit/fields",
  "/audit/histogram",
  "/auth/session",
  "/instance",
  "/me",
  "/me/workspaces",
  "/workspace/settings",
]

function open(url: string) {
  return renderApp(url, {
    principal: asRole("auditor"),
    routes: {
      "GET /workspace/settings": fixture(componentSchemas.WorkspaceSettings, {
        name: "Payments",
        settings: [
          {
            key: "public_links",
            value: "off",
            default: "on",
            source: "workspace",
            environment: null,
          },
        ],
      }),
    },
  })
}

afterEach(() => {
  vi.unstubAllGlobals()
})

describe("an auditor", () => {
  it("passes no role check of the app", () => {
    expect(heldRoles.filter((min) => roleAtLeast("auditor", min))).toEqual([])
  })

  it.each(["/", "/dashboards", "/users", "/audit/dashboards", "/preferences"])(
    "lands on the audit log from %s",
    async (url) => {
      const app = open(url)
      await screen.findByRole("heading", { name: "Audit log" })
      expect(app.router.state.location.pathname).toBe("/audit")
    }
  )

  it("finds only the audit log and the settings, and asks for nothing it may not read", async () => {
    const app = open("/audit")
    await screen.findByRole("heading", { name: "Audit log" })
    const nav = screen.getByRole("navigation", { name: "Main" })
    expect(
      within(nav)
        .getAllByRole("link")
        .map((link) => link.textContent)
    ).toEqual(["Audit", "Settings"])
    expect(screen.queryByRole("link", { name: "Open in Logs" })).toBeNull()
    await waitFor(() =>
      expect(app.calls("GET", "/audit/events")).not.toHaveLength(0)
    )
    expect(app.sent.filter((call) => !readable.includes(call.path))).toEqual([])
  })

  it("picks a time range and is offered no time zone or model to save", async () => {
    const app = open("/audit")
    await userEvent.click(
      await screen.findByRole("button", { name: /^Time range/ })
    )
    expect(await screen.findByLabelText("From")).toBeInTheDocument()
    expect(screen.queryByText("Time zone")).toBeNull()
    expect(screen.queryByRole("combobox", { name: /model/i })).toBeNull()
    expect(app.sent.filter((call) => call.method !== "GET")).toEqual([])
  })

  it("reads the workspace settings and changes none", async () => {
    const app = open("/settings")
    expect(await screen.findByText("Payments")).toBeInTheDocument()
    expect(screen.getByText("Public links")).toBeInTheDocument()
    expect(screen.getByText("Set in this workspace")).toBeInTheDocument()
    expect(screen.queryByRole("switch")).toBeNull()
    expect(screen.queryByRole("textbox")).toBeNull()
    expect(screen.queryByText("Time zone")).toBeNull()
    expect(app.sent.filter((call) => !readable.includes(call.path))).toEqual([])
  })
})
