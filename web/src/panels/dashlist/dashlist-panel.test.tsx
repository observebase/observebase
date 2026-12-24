import { screen } from "@testing-library/react"
import { describe, expect, it, vi } from "vitest"

import type { StaticPanelProps } from "@/panels/types"
import { completing } from "@/test/api-fixtures"
import { renderStatic } from "@/test/panel-render"

import { dashlistOptions, dashlistSearch } from "./dashlist-links"

function dashlist(
  display: Record<string, unknown> = {}
): StaticPanelProps["panel"] {
  return {
    id: "l1",
    type: "dashlist",
    title: "Dashboards",
    gridPos: { x: 0, y: 0, w: 6, h: 6 },
    display,
  }
}

function serve(status: number, body: unknown) {
  const fetch = completing(() => Response.json(body, { status }))
  vi.stubGlobal("fetch", fetch)
  return fetch
}

describe("dashboard list panel", () => {
  it("lists matching dashboards with their tags and carries the time and variables", async () => {
    const fetch = serve(200, {
      dashboards: [{ id: "d1", title: "Checkout", tags: ["shop", "prod"] }],
      next_cursor: null,
      total_count: 1,
    })
    await renderStatic(
      dashlist({
        query: " check ",
        tags: ["shop"],
        limit: 500,
        keepTime: true,
        includeVars: true,
      }),
      {
        vars: { env: ["prod"] },
        from: "now-6h",
        to: "now",
      }
    )
    const link = await screen.findByRole("link", { name: "Checkout" })
    expect(link).toHaveAttribute(
      "href",
      "/d/d1/checkout?from=now-6h&to=now&var-env=prod"
    )
    expect(screen.getByText("prod")).toBeInTheDocument()
    const query = new URL((fetch.mock.calls[0]?.[0] as Request).url)
      .searchParams
    expect([query.get("q"), query.getAll("tag"), query.get("limit")]).toEqual([
      "check",
      ["shop"],
      "100",
    ])
  })

  it.each([
    [
      200,
      { dashboards: [], next_cursor: null, total_count: 0 },
      "No dashboards match.",
    ],
    [
      500,
      { error: "Database is down.", code: "internal" },
      "Database is down.",
    ],
  ])("explains a %d answer", async (status, body, text) => {
    serve(status, body)
    await renderStatic(dashlist())
    expect(await screen.findByText(text)).toBeInTheDocument()
  })

  it("reads options with limits and builds the search", () => {
    expect(dashlistOptions({ limit: 0, tags: ["a", 1] })).toEqual({
      query: "",
      tags: ["a"],
      limit: 1,
      keepTime: false,
      includeVars: false,
    })
    expect(
      dashlistSearch(
        { keepTime: false, includeVars: false },
        { from: "a", to: "b" },
        { x: ["1"] }
      )
    ).toEqual({})
  })
})
