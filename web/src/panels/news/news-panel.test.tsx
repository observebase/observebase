import { screen } from "@testing-library/react"
import { describe, expect, it, vi } from "vitest"

import { ApiError } from "@/api/errors"
import type { StaticPanelProps } from "@/panels/types"
import { completing } from "@/test/api-fixtures"
import { renderStatic } from "@/test/panel-render"

import { isNotAllowed, newsHref, retryNews } from "./news-model"

function news(feedUrl?: string): StaticPanelProps["panel"] {
  return {
    id: "n1",
    type: "news",
    title: "News",
    gridPos: { x: 0, y: 0, w: 6, h: 6 },
    ...(feedUrl === undefined ? {} : { display: { feedUrl } }),
  }
}

function serve(status: number, body: unknown) {
  const fetch = completing(() => Response.json(body, { status }))
  vi.stubGlobal("fetch", fetch)
  return fetch
}

describe("news panel", () => {
  it("lists a feed's items with safe links", async () => {
    const fetch = serve(200, {
      title: "Status",
      fetched_at: "2026-11-21T10:00:00Z",
      items: [
        {
          title: "Outage resolved",
          link: "https://status.io/1",
          published: "2026-11-21T09:00:00Z",
          summary: "All good.",
        },
        {
          title: "Sneaky",
          link: "javascript:alert(1)",
          published: null,
          summary: "",
        },
      ],
    })
    await renderStatic(news("https://status.io/feed"))
    expect(
      await screen.findByRole("link", { name: "Outage resolved" })
    ).toHaveAttribute("href", "https://status.io/1")
    expect(screen.getByText("Sneaky").closest("a")).toBeNull()
    expect(screen.getByText("All good.")).toBeInTheDocument()
    const request = fetch.mock.calls[0]?.[0] as Request
    expect(new URL(request.url).searchParams.get("url")).toBe(
      "https://status.io/feed"
    )
  })

  it("asks for a feed URL", async () => {
    await renderStatic(news())
    expect(
      screen.getByText("Set a feed URL in the panel settings.")
    ).toBeInTheDocument()
  })

  it("says when the feed is empty", async () => {
    serve(200, { title: "x", fetched_at: "2026-11-21T10:00:00Z", items: [] })
    await renderStatic(news("https://status.io/feed"))
    expect(
      await screen.findByText("The feed has no items.")
    ).toBeInTheDocument()
  })

  it("points to Settings when the feed's host is not allowed", async () => {
    serve(403, {
      error: "status.io is not allowed",
      code: "outbound_domain_not_allowed",
    })
    await renderStatic(news("https://status.io/feed"))
    expect(
      await screen.findByRole("link", { name: "Allow it in Settings" })
    ).toHaveAttribute("href", "/settings#outbound-access")
  })

  it("offers a retry when the feed fails", async () => {
    serve(400, { error: "bad feed", code: "invalid_feed" })
    await renderStatic(news("https://status.io/feed"))
    expect(await screen.findByText("Feed unavailable")).toBeInTheDocument()
  })
})

describe("news model", () => {
  it.each([
    ["https://a.io", "https://a.io"],
    ["http://a.io", "http://a.io"],
    ["ftp://a.io", null],
    ["not a url", null],
    [null, null],
  ])("links %s as %s", (link, href) => {
    expect(newsHref(link)).toBe(href)
  })

  it("retries only server failures, twice", () => {
    const client = new ApiError(404, "not_found", "gone")
    const server = new ApiError(502, "bad_gateway", "down")
    expect(retryNews(0, client)).toBe(false)
    expect(retryNews(1, server)).toBe(true)
    expect(retryNews(2, server)).toBe(false)
    expect(isNotAllowed(server)).toBe(false)
  })
})
