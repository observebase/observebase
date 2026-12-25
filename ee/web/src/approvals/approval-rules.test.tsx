import { screen, waitFor, within } from "@testing-library/react"
import { afterEach, describe, expect, it, vi } from "vitest"

import { asRole, problem, renderApp, type Routes } from "@/test/web-app"

const group = "5b8f3c62-0f4e-4a53-9a36-2f6f3f6f2a11"
const rule = {
  source: "ops",
  only_destructive: true,
  approvers: 2,
  user_group_ids: [group],
  not_requester: true,
}
const stored = {
  revision: 3,
  rules: [rule],
  updated_by: "Ada",
  updated_at: "2026-12-01T10:00:00Z",
}
const none = { revision: 0, rules: [], updated_by: null, updated_at: null }
const teams = {
  teams: [
    {
      id: group,
      name: "SRE",
      created_by: "Ada",
      created_at: "2026-12-01T10:00:00Z",
      members: [],
    },
  ],
  next_cursor: null,
  total_count: 1,
}

function open(
  routes: Routes,
  role: "admin" | "editor" | "superuser" = "admin"
) {
  return renderApp("/settings#action-approvals", {
    principal: asRole(role),
    routes: {
      "GET /instance": { workspace_mode: "single" },
      "GET /teams": teams,
      "GET /mcp-sources": {
        mcp_sources: [],
        next_cursor: null,
        total_count: 0,
      },
      ...routes,
    },
  })
}

afterEach(() => {
  vi.unstubAllGlobals()
  localStorage.clear()
})

describe("the action approvals section", () => {
  it("shows the rules to a Superuser", async () => {
    open({ "GET /action-approval-rules": stored }, "superuser")
    expect(await screen.findByRole("group", { name: "Rule 1" })).toBeVisible()
  })

  it("shows the stored rules to an Admin, and names a deleted user group", async () => {
    open({
      "GET /action-approval-rules": {
        ...stored,
        rules: [rule, { ...rule, user_group_ids: [crypto.randomUUID()] }],
      },
    })
    const first = within(await screen.findByRole("group", { name: "Rule 1" }))
    expect(await first.findByText("SRE")).toBeInTheDocument()
    expect(
      first.getByRole("combobox", { name: "MCP source" })
    ).toHaveTextContent("ops")
    expect(
      first.getByRole("combobox", { name: "Approvals needed" })
    ).toHaveTextContent("2 users")
    expect(first.getByRole("checkbox")).toBeChecked()
    expect(screen.getByText("Deleted user group")).toBeInTheDocument()
    expect(screen.getByText(/Changed by Ada on/)).toBeInTheDocument()
    expect(screen.getByRole("button", { name: "Save rules" })).toHaveAttribute(
      "aria-disabled",
      "true"
    )
  })

  it("saves the whole list with the revision that it read", async () => {
    const app = open({
      "GET /action-approval-rules": none,
      "PUT /action-approval-rules": stored,
    })
    await app.user.click(
      await screen.findByRole("button", { name: "Add a rule" })
    )
    expect(
      screen.getByRole("combobox", { name: "MCP source" })
    ).toHaveTextContent("Every MCP source")
    await app.user.click(screen.getByRole("checkbox"))
    await app.user.click(screen.getByRole("button", { name: "Save rules" }))
    expect(await screen.findByText(/Changed by Ada on/)).toBeInTheDocument()
    expect(
      app.calls("PUT", "/action-approval-rules").map((call) => call.body)
    ).toEqual([
      {
        revision: 0,
        rules: [
          {
            source: null,
            only_destructive: false,
            approvers: 2,
            user_group_ids: [],
            not_requester: true,
          },
        ],
      },
    ])
  })

  it("keeps the changes until the user loads the rules that someone else saved", async () => {
    let current: typeof stored = stored
    const app = open({
      "GET /action-approval-rules": () => current,
      "PUT /action-approval-rules": () =>
        problem(409, "rules_changed", "the approval rules changed"),
    })
    await app.user.click(
      await screen.findByRole("button", { name: "Remove rule 1" })
    )
    current = { ...stored, revision: 4, updated_by: "Kim" }
    await app.user.click(screen.getByRole("button", { name: "Save rules" }))
    const load = await screen.findByRole("button", {
      name: "Load the current rules",
    })
    expect(screen.queryByRole("group", { name: "Rule 1" })).toBeNull()
    await app.user.click(load)
    expect(await screen.findByText(/Changed by Kim on/)).toBeInTheDocument()
    expect(screen.getByRole("group", { name: "Rule 1" })).toBeInTheDocument()
  })

  it("says that a license does not allow a change", async () => {
    const app = open({
      "GET /action-approval-rules": stored,
      "PUT /action-approval-rules": () =>
        problem(409, "not_licensed", "Stored rules stay in force."),
    })
    await app.user.click(
      await screen.findByRole("button", { name: "Remove rule 1" })
    )
    await app.user.click(screen.getByRole("button", { name: "Save rules" }))
    expect(
      await screen.findByText("Stored rules stay in force.")
    ).toBeInTheDocument()
  })

  it("is not shown to an Editor", async () => {
    const app = open({}, "editor")
    await screen.findByRole("heading", { name: "Settings" })
    await waitFor(() =>
      expect(app.calls("GET", "/action-approval-rules")).toHaveLength(0)
    )
    expect(screen.queryByText("Action approvals")).toBeNull()
  })
})
