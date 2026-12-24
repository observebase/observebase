import { screen } from "@testing-library/react"
import { describe, expect, it } from "vitest"

import { appAdmin, appViewer, renderApp } from "@/test/app-router"
import { pageOf } from "@/test/paged"

const pages = [
  ["logs", "/logs/loki"],
  ["metrics", "/explore/metrics/prom"],
  ["traces", "/traces/tempo"],
  ["traces", "/t/4bf92f3577b34da6a3ce929d0e0e4736"],
] as const

const routes = { "GET /datasources": pageOf("datasources", []) }

describe.each(pages)("no %s datasource at %s", (kind, url) => {
  const title = `No ${kind} datasource is configured.`

  it("links an Admin to add one", async () => {
    renderApp(url, { principal: appAdmin, routes })
    expect(await screen.findByText(title)).toBeInTheDocument()
    expect(
      screen.getByRole("link", { name: "Add a datasource" })
    ).toHaveAttribute("href", "/datasources")
    expect(screen.queryByText("Only an Admin can add one.")).toBeNull()
  })

  it("tells a Viewer who can add one, with no link", async () => {
    renderApp(url, { principal: appViewer, routes })
    expect(await screen.findByText(title)).toBeInTheDocument()
    expect(screen.getByText("Only an Admin can add one.")).toBeInTheDocument()
    expect(screen.queryByRole("link", { name: "Add a datasource" })).toBeNull()
  })
})
