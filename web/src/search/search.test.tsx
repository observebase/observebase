import { screen, waitFor } from "@testing-library/react"
import { afterEach, describe, expect, it, vi } from "vitest"

import { problem, serveApi } from "@/test/api-routes"
import { renderWithProviders } from "@/test/render"

import { plainSegments, plainText } from "./plain-text"
import { parseSearchKind } from "./queries"
import { SearchPage } from "./search-page"

const route = { path: "/", url: "/" }

function result(kind: string, id: string, title: string, url: string | null) {
  return {
    kind,
    id,
    title,
    url,
    snippet: [
      { text: "## The ", match: false },
      { text: "checkout", match: true },
    ],
    folder: { id: "f1", title: "Payments" },
    updated_at: "2026-11-30T10:00:00Z",
  }
}

afterEach(() => {
  vi.unstubAllGlobals()
})

describe("plainText", () => {
  it.each([
    ["[the docs](https://x.io/a_(b))", "the docs"],
    ["![chart](img.png)", "chart"],
    ["**bold** ~~gone~~ `code`", "bold gone code"],
    ["an *emphasis* and _under_ word", "an emphasis and under word"],
    ["snake_case_name stays", "snake_case_name stays"],
    ["# Title\n> quote\n- item\n1. first", "Title\nquote\nitem\nfirst"],
  ])("strips Markdown from %j", (text, plain) => {
    expect(plainText(text)).toBe(plain)
  })

  it("keeps a leading marker when the text does not start a line", () => {
    expect(plainText("- not a list\n- item", false)).toBe("- not a list\nitem")
  })

  it("treats only the first segment as starting a line", () => {
    expect(
      plainSegments([
        { text: "# a", match: false },
        { text: "# b", match: true },
      ])
    ).toEqual([
      { text: "a", match: false },
      { text: "# b", match: true },
    ])
  })
})

describe("parseSearchKind", () => {
  it.each([
    ["dashboard", "dashboard"],
    ["saved_search", "saved_search"],
    ["folder", undefined],
    [3, undefined],
  ])("reads %j as %j", (value, kind) => {
    expect(parseSearchKind(value)).toBe(kind)
  })
})

describe("SearchPage", () => {
  it("explains search and sends nothing before a query", async () => {
    const api = serveApi({})
    renderWithProviders(<SearchPage q="" kind={null} onChange={() => {}} />, {
      route,
    })
    expect(
      await screen.findByText("Search everything you can see")
    ).toBeInTheDocument()
    expect(api.sent).toHaveLength(0)
    expect(document.title).toBe("Search - Observebase")
  })

  it("submits the trimmed words and keeps the chosen kind", async () => {
    serveApi({ "GET /search": { results: [], next_cursor: null } })
    const onChange = vi.fn()
    const { user } = renderWithProviders(
      <SearchPage q="" kind="comment" onChange={onChange} />,
      { route }
    )
    await user.type(
      await screen.findByRole("searchbox", { name: "Search" }),
      "  latency  "
    )
    await user.click(screen.getByRole("button", { name: "Search" }))
    expect(onChange).toHaveBeenCalledWith({ q: "latency", kind: "comment" })
  })

  it("lists results with plain snippets and pages on", async () => {
    const api = serveApi({
      "GET /search": (request: Request) =>
        new URL(request.url).searchParams.has("cursor")
          ? {
              results: [
                result(
                  "annotation",
                  "44444444-4444-4444-8444-444444444444",
                  "Deploy",
                  null
                ),
              ],
              next_cursor: null,
            }
          : {
              results: [
                result(
                  "dashboard",
                  "11111111-1111-4111-8111-111111111111",
                  "Checkout",
                  "/d/11111111-1111-4111-8111-111111111111/checkout"
                ),
                result(
                  "comment",
                  "22222222-2222-4222-8222-222222222222",
                  "Checkout",
                  "/d/11111111-1111-4111-8111-111111111111/checkout"
                ),
              ],
              next_cursor: "c2",
            },
    })
    const onChange = vi.fn()
    const { user } = renderWithProviders(
      <SearchPage q="checkout" kind={null} onChange={onChange} />,
      { route }
    )
    expect(await screen.findByText("2 results so far")).toBeInTheDocument()
    expect(document.title).toBe("checkout - Search - Observebase")
    expect(
      screen.getByRole("link", { name: /Comment on Checkout/ })
    ).toBeInTheDocument()
    expect(screen.getAllByText("checkout")[0]?.tagName).toBe("MARK")
    expect(screen.queryByText(/##/)).not.toBeInTheDocument()
    await user.click(screen.getByRole("button", { name: "Show more" }))
    expect(await screen.findByText("3 results")).toBeInTheDocument()
    expect(
      screen.getByText("On every dashboard, no page of its own")
    ).toBeInTheDocument()
    expect(api.calls("GET", "/search")[1]?.search).toContain("cursor=c2")

    await user.click(screen.getByRole("button", { name: "Comments" }))
    expect(onChange).toHaveBeenCalledWith({ q: "checkout", kind: "comment" })
  })

  it("asks only for the chosen kind and can clear it", async () => {
    const api = serveApi({ "GET /search": { results: [], next_cursor: null } })
    const onChange = vi.fn()
    const { user } = renderWithProviders(
      <SearchPage q="zzz" kind="dashboard" onChange={onChange} />,
      { route }
    )
    expect(
      await screen.findByText('Nothing matches "zzz".')
    ).toBeInTheDocument()
    expect(api.sent[0]?.search).toContain("kind=dashboard")
    expect(screen.getByRole("button", { name: "Dashboards" })).toHaveAttribute(
      "aria-pressed",
      "true"
    )
    await user.click(screen.getByRole("button", { name: "All" }))
    expect(onChange).toHaveBeenCalledWith({ q: "zzz", kind: null })
  })

  it("shows why a query the server refuses cannot run", async () => {
    serveApi({
      "GET /search": problem(400, "invalid_query", "Too many words."),
    })
    renderWithProviders(
      <SearchPage q="a b" kind={null} onChange={() => {}} />,
      { route }
    )
    expect(
      await screen.findByText("That search cannot run")
    ).toBeInTheDocument()
    expect(screen.getByText("Too many words.")).toBeInTheDocument()
  })

  it("offers a retry when the search fails", async () => {
    let fail = true
    serveApi({
      "GET /search": () =>
        fail ? problem(500, "internal") : { results: [], next_cursor: null },
    })
    const { user } = renderWithProviders(
      <SearchPage q="x" kind={null} onChange={() => {}} />,
      { route }
    )
    expect(await screen.findByText("Could not search")).toBeInTheDocument()
    fail = false
    await user.click(screen.getByRole("button", { name: /Try again|Retry/ }))
    await waitFor(() =>
      expect(screen.getByText('Nothing matches "x".')).toBeInTheDocument()
    )
  })
})
