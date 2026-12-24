import { screen, waitFor, within } from "@testing-library/react"
import { toast } from "sonner"
import { afterEach, describe, expect, it } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture, type Partially } from "@/test/api-fixtures"
import { appProblem, type AppRequest } from "@/test/app-router"
import { asRole, renderApp, type Routes } from "@/test/web-app"

import type { ConnectedAgent } from "./rows"

function agent(
  id: string,
  name: string,
  patch: Partially<ConnectedAgent> = {}
): ConnectedAgent {
  return fixture(componentSchemas.ConnectedAgent, {
    id,
    client: { name, redirect_host: "localhost:3000" },
    user: { name: "Ada", email: "ada@example.com" },
    mode: "direct",
    last_used_at: null,
    ...patch,
  })
}

function open(url: string, routes: Routes) {
  return renderApp(url, {
    principal: asRole("admin"),
    routes: {
      "GET /instance": fixture(componentSchemas.Instance, {
        mcp_url: "https://observebase.example.com/mcp",
      }),
      "GET /model-providers": { environment: null, providers: [] },
      ...routes,
    },
  })
}

function served(agents: ConnectedAgent[]) {
  return ({ search }: AppRequest) => {
    const offset = Number(search.get("offset"))
    const limit = Number(search.get("limit"))
    return {
      grants: agents.slice(offset, offset + limit),
      next_cursor: null,
      total_count: agents.length,
    }
  }
}

afterEach(() => {
  toast.dismiss()
})

describe("connected agents", () => {
  it("goes back a page when the last agent on it is disconnected", async () => {
    const agents = Array.from({ length: 51 }, (_, index) =>
      agent(`g${index}`, `Agent ${index}`)
    )
    const { user } = open("/preferences#connected-agents", {
      "GET /me/grants": served(agents),
      "DELETE /me/grants/g50": () => {
        agents.pop()
        return null
      },
    })
    await user.click(await screen.findByRole("button", { name: "Next page" }))
    await user.click(
      await screen.findByRole("button", { name: "Disconnect Agent 50" })
    )
    await user.click(
      within(await screen.findByRole("alertdialog")).getByRole("button", {
        name: "Disconnect",
      })
    )
    expect(await screen.findByText("1-50 of 50 agents")).toBeInTheDocument()
    expect(await screen.findByText("Agent 0")).toBeInTheDocument()
  })

  it("shows a saved mode on its own agent when the list cannot reload", async () => {
    let failing = false
    const list = served([agent("g1", "Claude Code"), agent("g2", "Cursor")])
    const { user } = open("/preferences#connected-agents", {
      "GET /me/grants": (request: AppRequest) =>
        failing ? appProblem(500, "internal") : list(request),
      "PATCH /me/grants/g2": () => {
        failing = true
        return agent("g2", "Cursor", { mode: "propose" })
      },
    })
    await user.click(
      await screen.findByRole("combobox", { name: "Mode for Cursor" })
    )
    await user.click(await screen.findByRole("option", { name: "Propose" }))
    await waitFor(() =>
      expect(
        screen.getByRole("combobox", { name: "Mode for Cursor" })
      ).toHaveTextContent("Propose")
    )
    expect(
      screen.getByRole("combobox", { name: "Mode for Claude Code" })
    ).toHaveTextContent("Direct")
  })

  it("shows another user's mode to an Admin without offering to change it", async () => {
    open("/settings#agents-and-models", {
      "GET /grants": served([
        agent("g1", "Claude Code", {
          mode: "propose",
          last_used_at: "2026-12-01T10:00:00Z",
        }),
      ]),
    })
    const grid = within(
      await screen.findByRole("grid", { name: "Everyone's connected agents" })
    )
    expect(await grid.findByText("Propose")).toBeInTheDocument()
    expect(grid.queryByRole("combobox")).not.toBeInTheDocument()
    expect(grid.queryByText("Not used yet")).not.toBeInTheDocument()
  })

  it("keeps the dialog open while an agent is being disconnected", async () => {
    let finish: (value: null) => void = () => {}
    const agents = [agent("g1", "Claude Code")]
    const { user } = open("/preferences#connected-agents", {
      "GET /me/grants": served(agents),
      "DELETE /me/grants/g1": () =>
        new Promise((resolve) => {
          finish = resolve
        }),
    })
    await user.click(
      await screen.findByRole("button", { name: "Disconnect Claude Code" })
    )
    const dialog = within(await screen.findByRole("alertdialog"))
    await user.click(dialog.getByRole("button", { name: "Disconnect" }))
    await user.click(dialog.getByRole("button", { name: "Cancel" }))
    expect(screen.getByRole("alertdialog")).toBeInTheDocument()
    agents.pop()
    finish(null)
    expect(await screen.findByText("No agents connected.")).toBeInTheDocument()
  })
})
