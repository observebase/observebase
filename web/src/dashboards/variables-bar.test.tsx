import { screen, waitFor, within } from "@testing-library/react"
import { describe, expect, it } from "vitest"

import type { Dashboard } from "@/spec"
import {
  envelopeFixture,
  fakeServer,
  problem,
  renderRoute,
  session,
  type Sent,
} from "@/test/dashboard-app"
import { pageOf } from "@/test/paged"

const spec: Dashboard = {
  specVersion: "0",
  title: "Services",
  time: { from: "now-1h", to: "now" },
  variables: [
    {
      name: "ds",
      type: "datasource",
      datasourceType: "prometheus",
      default: "prom",
    },
    {
      name: "job",
      type: "query",
      datasource: "${ds}",
      query: "label_values(up, job)",
    },
    {
      name: "env",
      type: "custom",
      options: ["prod", "staging"],
      multi: true,
      includeAll: true,
      default: ["prod"],
    },
    { name: "team", type: "constant", value: "payments" },
    {
      name: "window",
      type: "interval",
      options: ["1m", "5m"],
      auto: true,
      default: "5m",
    },
    { name: "filter", type: "textbox", label: "Search", default: "" },
    {
      name: "adhoc",
      type: "adhoc",
      label: "Filters",
      datasource: "prom",
      keys: ["service", "pod"],
      default: [
        {
          key: "service",
          operator: "=",
          value: "checkout",
          valueLabel: "Checkout",
        },
      ],
    },
    {
      name: "by",
      type: "groupby",
      label: "Group by",
      datasource: "prom",
      keys: ["pod", "node"],
      default: ["pod"],
    },
    { name: "secret", type: "custom", options: ["a", "b"], skipUrlSync: true },
    { name: "quiet", type: "custom", options: ["x"], hide: "variable" },
  ],
  panels: [
    {
      id: "s1",
      type: "stat",
      title: "Up in $env",
      gridPos: { x: 0, y: 0, w: 12, h: 4 },
      datasource: "${ds}",
      queries: [{ query: "up" }],
    },
  ],
}

type Routes = Parameters<typeof fakeServer>[0]

const values: Record<string, string[]> = {
  ds: ["prom", "prom2"],
  job: ["api", "web"],
}

function open(routes: Routes = {}, url = "/d/dash1/services") {
  const server = fakeServer({
    "GET /auth/session": session("editor"),
    "GET /dashboards/{id}": envelopeFixture(spec),
    "GET /datasources": pageOf("datasources", [
      { uid: "prom", name: "Prometheus", type: "prometheus" },
      { uid: "prom2", name: "Backup", type: "prometheus" },
    ]),
    "GET /dashboards/{id}/versions/{v}/variables/{name}/values": (
      _,
      [, , name]
    ) => ({
      values: values[name ?? ""] ?? [],
      truncated: false,
      cached: false,
    }),
    "GET /dashboards/{id}/versions/{v}/panels/{p}/data": {
      frames: [{ fields: [{ name: "v", type: "number", values: [1] }] }],
    },
    ...routes,
  })
  return { ...renderRoute(url), server }
}

function lastData(server: ReturnType<typeof fakeServer>) {
  const calls = server.calls("GET", /\/panels\/s1\/data$/)
  return Object.fromEntries(
    [...new URLSearchParams(calls.at(-1)?.search)].reduce<
      Map<string, string[]>
    >((all, [key, value]) => {
      all.set(key, [...(all.get(key) ?? []), value])
      return all
    }, new Map())
  )
}

function addressed(
  router: ReturnType<typeof renderRoute>["router"],
  name: string
) {
  const search: Record<string, unknown> = router.state.location.search
  return [search[`var-${name}`]].flat()
}

function valuesCalls(
  server: ReturnType<typeof fakeServer>,
  name: string
): Sent[] {
  return server.calls("GET", new RegExp(`/variables/${name}/values$`))
}

describe("the variables bar", () => {
  it("sends a resolved value for every declared variable", async () => {
    const { server } = open()
    await screen.findByText("Up in prod")
    await waitFor(() =>
      expect(lastData(server)).toMatchObject({
        "var-ds": ["prom"],
        "var-job": ["api"],
        "var-env": ["prod"],
        "var-team": ["payments"],
        "var-window": ["5m"],
        "var-filter": [""],
        "var-adhoc": ["service|=|checkout"],
        "var-by": ["pod"],
        "var-secret": ["a"],
        "var-quiet": ["x"],
      })
    )
    expect(
      new URLSearchParams(valuesCalls(server, "job")[0]?.search).get("var-ds")
    ).toBe("prom")
    expect(screen.queryByText("team")).toBeNull()
    expect(screen.queryByText("quiet")).toBeNull()
    expect(screen.getByText("service = Checkout")).toBeInTheDocument()
  })

  it("commits a typed text on Enter", async () => {
    const { user, router } = open()
    const box = await screen.findByRole("textbox", { name: "Search" })
    await user.type(box, "api{Enter}")
    await waitFor(() => expect(addressed(router, "filter")).toEqual(["api"]))
  })

  it("adds and removes ad hoc filters", async () => {
    const { user, router } = open()
    const filters = await screen.findByRole("group", { name: "Filters" })
    await user.click(
      within(filters).getByRole("button", { name: "Add filter" })
    )
    await user.type(await screen.findByLabelText("Key"), "pod")
    await user.type(screen.getByLabelText("Value"), "a-1")
    await user.click(screen.getByRole("button", { name: "Add" }))
    await waitFor(() =>
      expect(addressed(router, "adhoc")).toEqual([
        "service|=|checkout",
        "pod|=|a-1",
      ])
    )
    await user.click(
      await screen.findByRole("button", {
        name: "Remove filter service = Checkout",
      })
    )
    await waitFor(() =>
      expect(addressed(router, "adhoc")).toEqual(["pod|=|a-1"])
    )
    await user.click(
      screen.getByRole("button", { name: "Remove filter pod = a-1" })
    )
    await waitFor(() => expect(addressed(router, "adhoc")).toEqual([""]))
  })

  it("rejects a key that is not a label name", async () => {
    const { user } = open()
    const filters = await screen.findByRole("group", { name: "Filters" })
    await user.click(
      within(filters).getByRole("button", { name: "Add filter" })
    )
    await user.type(await screen.findByLabelText("Key"), "a-b")
    expect(screen.getByText("Use a label name.")).toBeInTheDocument()
  })

  it("adds and removes group by labels", async () => {
    const { user, router } = open()
    const group = await screen.findByRole("group", { name: "Group by" })
    await user.click(within(group).getByRole("button", { name: "Add label" }))
    await user.type(await screen.findByLabelText("Label"), "node{Enter}")
    await waitFor(() =>
      expect(addressed(router, "by")).toEqual(["pod", "node"])
    )
    await user.click(
      screen.getByRole("button", { name: "Remove pod from Group by" })
    )
    await waitFor(() => expect(addressed(router, "by")).toEqual(["node"]))
  })

  it("switches the datasource and reloads the values that depend on it", async () => {
    const { user, server, router } = open()
    await user.click(await screen.findByRole("combobox", { name: "ds" }))
    await user.click(await screen.findByRole("option", { name: "prom2" }))
    await waitFor(() => expect(addressed(router, "ds")).toEqual(["prom2"]))
    await waitFor(() =>
      expect(
        valuesCalls(server, "job").map((call) =>
          new URLSearchParams(call.search).get("var-ds")
        )
      ).toContain("prom2")
    )
  })

  it("keeps a variable that skips the address out of it", async () => {
    const { user, server, router } = open()
    await user.click(await screen.findByRole("combobox", { name: "secret" }))
    await user.click(await screen.findByRole("option", { name: "b" }))
    await waitFor(() =>
      expect(lastData(server)).toMatchObject({ "var-secret": ["b"] })
    )
    expect(router.state.location.search).not.toHaveProperty("var-secret")
  })

  it("says when a value from the address is not one of the options", async () => {
    open({}, "/d/dash1/services?var-env=qa")
    expect(
      await screen.findByText(
        '"qa" is not one of the values of env, so its panels may show no data.'
      )
    ).toBeInTheDocument()
  })

  it("offers a retry when values fail to load", async () => {
    let failures = 0
    const { user } = open({
      "GET /dashboards/{id}/versions/{v}/variables/{name}/values": (
        _,
        [, , name]
      ) =>
        name === "job" && failures++ === 0
          ? problem(500, "internal")
          : {
              values: values[name ?? ""] ?? [],
              truncated: false,
              cached: false,
            },
    })
    await user.click(
      await screen.findByRole("button", { name: "Retry loading job" })
    )
    expect(
      await screen.findByRole("combobox", { name: "job" })
    ).toHaveTextContent("api")
  })
})
