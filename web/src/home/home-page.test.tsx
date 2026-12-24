import { screen, within } from "@testing-library/react"
import { afterEach, describe, expect, it, vi } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture } from "@/test/api-fixtures"
import { pageOf } from "@/test/paged"
import { asRole, renderApp } from "@/test/web-app"

afterEach(() => {
  vi.unstubAllGlobals()
})

function home(builtinAgent: boolean, url = "/") {
  return renderApp(url, {
    principal: asRole("editor"),
    routes: {
      "GET /me": fixture(componentSchemas.Me, {
        ...asRole("editor"),
        builtin_agent: builtinAgent,
        studio: builtinAgent,
      }),
    },
  })
}

describe("Home with the built-in agent", () => {
  it("offers a new observation and no All chats while it is on", async () => {
    home(true)
    expect(
      await screen.findByRole("button", { name: "New observation" })
    ).toBeInTheDocument()
    const scope = screen.getByRole("region", { name: "Scope of this chat" })
    expect(within(scope).queryByRole("link", { name: "All chats" })).toBeNull()
  })

  it("offers no new observation and no All chats in the scope row while it is off", async () => {
    home(false)
    const scope = await screen.findByRole("region", {
      name: "Scope of this chat",
    })
    await screen.findByRole("heading", { name: "What do you want to see?" })
    expect(within(scope).queryByRole("link", { name: "All chats" })).toBeNull()
    expect(screen.queryByRole("button", { name: "New observation" })).toBeNull()
  })

  it("opens no observation panel from the address while it is off", async () => {
    home(false, "/?tab=observe")
    const scope = await screen.findByRole("region", {
      name: "Scope of this chat",
    })
    await screen.findByRole("heading", { name: "What do you want to see?" })
    expect(within(scope).queryByRole("link", { name: "All chats" })).toBeNull()
    expect(
      screen.queryByRole("complementary", { name: "New observation" })
    ).toBeNull()
  })

  it("opens the observation panel from the address while it is on", async () => {
    home(true, "/?tab=observe")
    expect(
      await screen.findByRole("complementary", { name: "New observation" })
    ).toBeInTheDocument()
  })
})

describe("Home of an Admin with only the built-in audit trail", () => {
  const audit = fixture(componentSchemas.DatasourceStatus, {
    uid: "observebase-audit",
    type: "opensearch",
    name: "Audit trail",
    source: "builtin",
    healthy: true,
  })
  const prom = fixture(componentSchemas.DatasourceStatus, {
    uid: "prom",
    type: "prometheus",
    name: "Prometheus",
    healthy: true,
  })

  function adminHome(datasources: object[]) {
    return renderApp("/", {
      principal: asRole("admin"),
      routes: {
        "GET /agent": fixture(componentSchemas.AgentInfo, { available: true }),
        "GET /datasources": pageOf("datasources", datasources),
      },
    })
  }

  it("leads to adding a datasource and keeps the box open for the audit trail", async () => {
    adminHome([audit])
    expect(await screen.findByText("Nothing to observe yet")).toBeVisible()
    expect(
      screen.getByRole("link", { name: "Add a datasource" })
    ).toHaveAttribute("href", "/datasources")
    expect(screen.queryByPlaceholderText(/^Add a datasource to ask/)).toBeNull()
  })

  it("drops the card once a datasource is added", async () => {
    adminHome([audit, prom])
    expect(
      await screen.findByRole("button", { name: /^Choose datasources/ })
    ).toBeVisible()
    expect(screen.queryByText("Nothing to observe yet")).toBeNull()
  })
})
