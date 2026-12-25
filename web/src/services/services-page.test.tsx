import { screen, waitFor, within } from "@testing-library/react"
import { describe, expect, it } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture } from "@/test/api-fixtures"
import { asRole, problem, renderApp, type Routes } from "@/test/web-app"

const checkoutId = "0a1b2c3d-0000-4000-8000-0000000000a1"
const cartId = "0a1b2c3d-0000-4000-8000-0000000000a2"
const group = {
  kind: "user_group" as const,
  id: "0a1b2c3d-0000-4000-8000-0000000000b1",
  name: "Payments",
}
const seen = "2026-12-20T10:00:00Z"

const checkout = fixture(componentSchemas.Service, {
  id: checkoutId,
  name: "checkout",
  owner: group,
  links: [{ title: "Runbook", url: "https://wiki.example.com/checkout" }],
  last_seen_at: seen,
})
const cart = fixture(componentSchemas.Service, {
  id: cartId,
  name: "cart",
  owner: null,
  links: [],
  last_seen_at: null,
})

function list(services = [checkout, cart]) {
  return fixture(componentSchemas.ServiceList, {
    services,
    next_cursor: null,
    total_count: services.length,
  })
}

const call = {
  datasource_uids: ["tempo"],
  first_seen_at: "2026-12-01T10:00:00Z",
  last_seen_at: seen,
}

const detail = fixture(componentSchemas.ServiceDetail, {
  ...checkout,
  sources: [
    {
      datasource_uid: "tempo",
      signal: "traces",
      first_seen_at: "2026-12-01T10:00:00Z",
      last_seen_at: seen,
    },
  ],
  calls: [{ id: cartId, name: "cart", owner: null, ...call }],
  called_by: [],
  truncated: false,
})

function app(url = "/services", routes: Routes = {}) {
  return renderApp(url, {
    principal: asRole("viewer"),
    routes: {
      "GET /services": list(),
      [`GET /services/${checkoutId}`]: detail,
      ...routes,
    },
  })
}

function rowOf(grid: HTMLElement, text: string): HTMLElement {
  const row = within(grid).getByText(text).closest<HTMLElement>('[role="row"]')
  if (row === null) throw new Error(`no row for ${text}`)
  return row
}

describe("Services page", () => {
  it("lists each service with its owner, links and when it was last seen", async () => {
    app()
    const grid = await screen.findByRole("grid", { name: "Services" })
    const row = rowOf(grid, "checkout")
    expect(row).toHaveTextContent("Payments")
    expect(within(row).getByRole("link", { name: "Runbook" })).toHaveAttribute(
      "href",
      "https://wiki.example.com/checkout"
    )
    expect(row.querySelector(`time[datetime="${seen}"]`)).not.toBeNull()
    expect(rowOf(grid, "cart")).toHaveTextContent("No owner")
    expect(rowOf(grid, "cart")).toHaveTextContent("Not seen yet")
  })

  it("filters by the owner in the address and names them", async () => {
    const { calls, user, router } = app(
      `/services?owner=user_group:${group.id}`,
      { "GET /services": list([checkout]) }
    )
    expect(await screen.findByText("Owner: Payments")).toBeInTheDocument()
    expect(calls("GET", "/services").at(-1)?.search.get("owner")).toBe(
      `user_group:${group.id}`
    )
    await user.click(screen.getByRole("button", { name: "Clear filters" }))
    await waitFor(() =>
      expect(router.state.location.search).not.toHaveProperty("owner")
    )
  })

  it("says where services come from when there are none", async () => {
    app("/services", { "GET /services": list([]) })
    expect(await screen.findByText("No services yet.")).toBeInTheDocument()
  })

  it("says that a filter matches nothing", async () => {
    app("/services?q=nope", { "GET /services": list([]) })
    expect(
      await screen.findByText("No services match these filters.")
    ).toBeInTheDocument()
  })

  it("offers a retry when the list fails", async () => {
    app("/services", { "GET /services": problem(400, "invalid_request") })
    expect(
      await screen.findByText("Could not load services")
    ).toBeInTheDocument()
  })
})

describe("Service page", () => {
  const url = `/services/${checkoutId}`

  it("shows the owner, links, calls and where it was seen", async () => {
    app(url)
    const calls = await screen.findByRole("grid", { name: "Calls" })
    expect(within(calls).getByRole("link", { name: "cart" })).toHaveAttribute(
      "href",
      `/services/${cartId}`
    )
    expect(
      screen.getByRole("link", { name: "Services owned by Payments" })
    ).toBeInTheDocument()
    expect(
      screen.getByText("No calls from other services seen.")
    ).toBeInTheDocument()
    expect(screen.getByRole("grid", { name: "Seen in" })).toHaveTextContent(
      "Traces"
    )
  })

  it("says that an unknown service is not found", async () => {
    app(url, { [`GET ${url}`]: problem(404, "not_found") })
    expect(
      await screen.findByRole("heading", { name: "Service not found" })
    ).toBeInTheDocument()
  })
})
