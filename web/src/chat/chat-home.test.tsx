import { screen, waitFor, within } from "@testing-library/react"
import { describe, expect, it, vi } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture } from "@/test/api-fixtures"
import { editor, fakeApi, renderSignedIn } from "@/test/signed-in"

import { ChatHome } from "./chat-home"
import { DashboardChat } from "./dashboard-chat"

const agentOn = fixture(componentSchemas.AgentInfo, {
  available: true,
  model: "m1",
  models: ["m1"],
  effort: null,
})

const datasources = {
  datasources: [
    fixture(componentSchemas.DatasourceStatus, {
      uid: "prom",
      type: "prometheus",
      name: "Prometheus",
      healthy: true,
    }),
  ],
}

const dashboards = {
  dashboards: [
    fixture(componentSchemas.DashboardListItem, {
      id: "d1",
      title: "Checkout",
      permissions: { comment: true, edit: true, manage: false, create: false },
      updated_by: { id: editor.id, name: editor.name },
    }),
  ],
  next_cursor: null,
  total_count: 1,
}

function observed() {
  return {
    request: fixture(componentSchemas.AgentRequest, {
      id: "r9",
      status: "queued",
    }),
  }
}

describe("the full composer in place", () => {
  it("asks about the dashboard named on Home and lets the user drop it", async () => {
    const api = fakeApi({
      "GET /agent": agentOn,
      "GET /models": fixture(componentSchemas.ModelCatalogue, {
        default_model: "anthropic/m1",
        models: [
          fixture(componentSchemas.ModelEntry, {
            id: "anthropic/m1",
            provider: "anthropic",
            model: "m1",
            label: "M1",
            efforts: [],
            default_effort: null,
            priced: true,
          }),
        ],
      }),
      "GET /datasources": datasources,
      "GET /dashboards": dashboards,
      "GET /chats": { chats: [], next_cursor: null },
      "POST /runs": observed(),
    })
    const { user } = await renderSignedIn(
      <ChatHome dashboardId="d1" initialPrompt="Why is checkout slow?" />
    )
    const form = await screen.findByRole("form", { name: "Message the agent" })
    expect(form).toHaveAttribute("data-size", "full")
    const chips = await within(form).findByRole("list", { name: "Context" })
    expect(within(chips).getByText("Dashboard: Checkout")).toBeVisible()
    expect(
      within(chips).getByRole("button", { name: "Remove Dashboard: Checkout" })
    ).toBeVisible()
    expect(within(form).queryByRole("combobox")).toBeNull()
    expect(
      within(form).queryByRole("link", { name: /Import from Grafana/ })
    ).toBeNull()
    await waitFor(() => expect(api.sent("GET", "/models")).toHaveLength(1))
    expect(within(form).queryByRole("button", { name: /^Model/ })).toBeNull()

    const field = within(form).getByRole("textbox", {
      name: "Message the agent",
    })
    await waitFor(() => expect(field).not.toBeDisabled())
    await user.click(field)
    await user.keyboard("{Enter}")
    await waitFor(() =>
      expect(api.sent("POST", "/runs")[0]?.body).toMatchObject({
        prompt: "Why is checkout slow?",
        dashboard_id: "d1",
      })
    )
  })

  it("lists only the private chats of a dashboard on its Chat tab", async () => {
    const api = fakeApi({
      "GET /agent": agentOn,
      "GET /chats": { chats: [], next_cursor: null },
    })
    await renderSignedIn(
      <DashboardChat
        dashboardId="d1"
        dashboardTitle="Checkout"
        chatId="new"
        onOpenChat={vi.fn()}
      />
    )
    await waitFor(() => expect(api.sent("GET", "/chats")).toHaveLength(1))
    expect(
      Object.fromEntries(api.sent("GET", "/chats")[0]?.search ?? [])
    ).toMatchObject({ dashboard_id: "d1", visibility: "private" })
  })

  it("starts a new chat from a dashboard's Chat tab", async () => {
    const api = fakeApi({
      "GET /agent": agentOn,
      "GET /chats": { chats: [], next_cursor: null },
      "POST /runs": observed(),
    })
    const onOpenChat = vi.fn()
    const { user } = await renderSignedIn(
      <DashboardChat
        dashboardId="d1"
        dashboardTitle="Checkout"
        chatId="new"
        onOpenChat={onOpenChat}
      />
    )
    const form = await screen.findByRole("form", { name: "Message the agent" })
    expect(form).toHaveAttribute("data-size", "line")
    expect(within(form).getByText("Checkout")).toBeVisible()
    const field = within(form).getByRole("textbox", {
      name: "Message the agent",
    })
    expect(field).toHaveFocus()
    await user.type(field, "What changed?{Enter}")
    await waitFor(() =>
      expect(api.sent("POST", "/runs")[0]?.body).toMatchObject({
        prompt: "What changed?",
        dashboard_id: "d1",
      })
    )
  })
})
