import { screen, waitFor, within } from "@testing-library/react"
import { describe, expect, it } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture } from "@/test/api-fixtures"
import {
  asRole,
  problem,
  renderApp,
  type Routes,
  type Sent,
} from "@/test/web-app"
import { pickAction } from "@/test/menus"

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

const map = fixture(componentSchemas.SavedServiceMap, {
  services: [checkout, cart],
  dependencies: [{ caller_id: checkoutId, callee_id: cartId, ...call }],
  truncated: false,
})

const owners = fixture(componentSchemas.ServiceOwnerChoices, {
  owners: [
    group,
    {
      kind: "user",
      id: "0a1b2c3d-0000-4000-8000-0000000000b2",
      name: "Grace Hopper",
      email: "grace@example.com",
    },
  ],
})

function app(
  url = "/services",
  routes: Routes = {},
  role: "viewer" | "editor" = "editor"
) {
  return renderApp(url, {
    principal: asRole(role),
    routes: {
      "GET /services": list(),
      "GET /services/map": map,
      "GET /services/owners": owners,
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

  it("names the chosen owner when the search matches none of their services", async () => {
    app(`/services?q=nope&owner=user_group:${group.id}`, {
      "GET /services": ({ search }: Sent) =>
        list(search.has("search") ? [] : [checkout]),
    })
    expect(await screen.findByText("Owner: Payments")).toBeInTheDocument()
    expect(
      screen.getByText("No services match these filters.")
    ).toBeInTheDocument()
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

  it("adds a service with an owner and a link, then opens it", async () => {
    const { calls, user, router } = app("/services", {
      "POST /services": detail,
    })
    await user.click(await screen.findByRole("button", { name: "Add service" }))
    const dialog = await screen.findByRole("dialog")
    await user.type(within(dialog).getByLabelText("Name"), "checkout")
    await user.click(within(dialog).getByLabelText("Owner"))
    await user.click(await screen.findByRole("option", { name: /Payments/ }))
    await user.click(within(dialog).getByRole("button", { name: "Add link" }))
    await user.type(within(dialog).getByLabelText("Title of link 1"), "Runbook")
    await user.type(
      within(dialog).getByLabelText("Address of link 1"),
      "https://wiki.example.com/checkout"
    )
    await user.click(within(dialog).getByRole("button", { name: "Add link" }))
    await user.click(
      within(dialog).getByRole("button", { name: "Add service" })
    )
    await waitFor(() =>
      expect(router.state.location.pathname).toBe(`/services/${checkoutId}`)
    )
    expect(calls("POST", "/services")[0]?.body).toEqual({
      name: "checkout",
      owner: { kind: "user_group", id: group.id },
      links: [{ title: "Runbook", url: "https://wiki.example.com/checkout" }],
    })
  })

  it("keeps the form open and says why a name is refused", async () => {
    const { user } = app("/services", {
      "POST /services": problem(409, "service_exists"),
    })
    await user.click(await screen.findByRole("button", { name: "Add service" }))
    const dialog = await screen.findByRole("dialog")
    await user.type(within(dialog).getByLabelText("Name"), "checkout")
    await user.click(
      within(dialog).getByRole("button", { name: "Add service" })
    )
    expect(
      await within(dialog).findByText(
        "A service with this name already exists."
      )
    ).toBeInTheDocument()
  })

  it("lets a viewer read but not add", async () => {
    app("/services", {}, "viewer")
    await screen.findByRole("grid", { name: "Services" })
    expect(screen.queryByRole("button", { name: "Add service" })).toBeNull()
  })
})

describe("Service map", () => {
  it("draws saved calls, with when each was seen and a way to open a service", async () => {
    const { user } = app("/services?view=map")
    await user.click(
      await screen.findByRole("button", { name: "Connection checkout to cart" })
    )
    const call = await screen.findByRole("region", { name: "Details" })
    expect(call).toHaveTextContent("Last seen")
    expect(call).toHaveTextContent("tempo")
    await user.click(screen.getByRole("button", { name: "Service checkout" }))
    expect(
      await screen.findByRole("link", { name: "Open service" })
    ).toHaveAttribute("href", `/services/${checkoutId}`)
  })

  it("says when no calls are saved", async () => {
    app("/services?view=map", {
      "GET /services/map": fixture(componentSchemas.SavedServiceMap, {
        services: [],
        dependencies: [],
        truncated: false,
      }),
    })
    expect(
      await screen.findByText("No calls between services yet.")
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

  it("sends only the owner when only the owner changed", async () => {
    const { calls, user } = app(url, { [`PATCH ${url}`]: detail })
    await user.click(await screen.findByRole("button", { name: "Edit" }))
    const dialog = await screen.findByRole("dialog")
    await user.click(
      within(dialog).getByRole("button", { name: "Remove the owner" })
    )
    await user.click(within(dialog).getByRole("button", { name: "Save" }))
    await waitFor(() => expect(calls("PATCH", url)).toHaveLength(1))
    expect(calls("PATCH", url)[0]?.body).toEqual({ owner: null })
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull())
  })

  it("sends only the links when another editor changed the owner meanwhile", async () => {
    let current = detail
    const { calls, queryClient, user } = app(url, {
      [`GET ${url}`]: () => current,
      [`PATCH ${url}`]: detail,
    })
    await user.click(await screen.findByRole("button", { name: "Edit" }))
    const dialog = await screen.findByRole("dialog")
    current = { ...detail, owner: null }
    await queryClient.invalidateQueries()
    await user.click(
      within(dialog).getByRole("button", { name: "Remove link 1" })
    )
    await user.click(within(dialog).getByRole("button", { name: "Save" }))
    await waitFor(() => expect(calls("PATCH", url)).toHaveLength(1))
    expect(calls("PATCH", url)[0]?.body).toEqual({ links: [] })
  })

  it("closes without a request when nothing changed", async () => {
    const { calls, user } = app(url)
    await user.click(await screen.findByRole("button", { name: "Edit" }))
    const dialog = await screen.findByRole("dialog")
    await user.click(within(dialog).getByRole("button", { name: "Save" }))
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull())
    expect(calls("PATCH", url)).toHaveLength(0)
  })

  it("deletes after a confirmation and returns to the list", async () => {
    const { calls, queryClient, user, router } = app(url, {
      [`DELETE ${url}`]: null,
    })
    const forgottenAt: string[] = []
    queryClient.getQueryCache().subscribe(({ type, query }) => {
      if (type === "removed" && query.queryHash.includes(checkoutId)) {
        forgottenAt.push(router.state.location.pathname)
      }
    })
    await pickAction(user, "Delete service")
    await user.click(
      await screen.findByRole("button", { name: "Delete service" })
    )
    await waitFor(() =>
      expect(router.state.location.pathname).toBe("/services")
    )
    expect(calls("DELETE", url)).toHaveLength(1)
    await waitFor(() => expect(forgottenAt).toEqual(["/services"]))
  })

  it("hides the changes from a viewer", async () => {
    app(url, {}, "viewer")
    await screen.findByRole("grid", { name: "Calls" })
    expect(screen.queryByRole("button", { name: "Edit" })).toBeNull()
    expect(screen.queryByRole("button", { name: "Delete" })).toBeNull()
  })

  it("says that an unknown service is not found", async () => {
    app(url, { [`GET ${url}`]: problem(404, "not_found") })
    expect(
      await screen.findByRole("heading", { name: "Service not found" })
    ).toBeInTheDocument()
  })
})
