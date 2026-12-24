import { screen, within } from "@testing-library/react"
import { describe, expect, it, vi } from "vitest"

import type { PageState } from "@/lib/paging"
import { renderWithProviders } from "@/test/render"

import { Pager, type PagerNavigation } from "./pager"

const state: PageState = {
  page: 5,
  pageSize: 50,
  rows: 50,
  total: 1000,
  totalRelation: "eq",
  hasNext: true,
  hasPrev: true,
  byOffset: true,
}

function buttons(patch: Partial<PageState> = {}) {
  const onPage = vi.fn()
  const onPageSize = vi.fn()
  const navigation: PagerNavigation = { kind: "buttons", onPage, onPageSize }
  const view = renderWithProviders(
    <Pager
      state={{ ...state, ...patch }}
      noun="logs"
      note="Newest first"
      navigation={navigation}
    />
  )
  return { onPage, onPageSize, user: view.user }
}

async function links(patch: Partial<PageState> = {}) {
  const onNavigate = vi.fn()
  const view = renderWithProviders(
    <Pager
      state={{ ...state, ...patch }}
      noun="dashboards"
      qualifier=""
      navigation={{
        kind: "links",
        search: (page, pageSize) => ({
          page: page === 1 ? undefined : page,
          page_size: pageSize === 50 ? undefined : pageSize,
        }),
        onNavigate,
      }}
    />,
    { route: { path: "/dashboards", url: "/dashboards?page=5" } }
  )
  await screen.findByRole("navigation", { name: "Pagination" })
  return { onNavigate, user: view.user, router: view.router }
}

describe("Pager as buttons", () => {
  it("moves between numbered pages", async () => {
    const { onPage, user } = buttons()
    const nav = screen.getByRole("navigation", { name: "Pagination" })
    expect(
      screen.getByText("201-250 of 1,000 logs in range")
    ).toBeInTheDocument()
    expect(screen.getByText("Newest first")).toBeInTheDocument()
    expect(
      within(nav)
        .getAllByRole("button")
        .map((button) => button.getAttribute("aria-label"))
    ).toEqual([
      "Previous page",
      "Page 1",
      "Page 4",
      "Page 5",
      "Page 6",
      "Page 20",
      "Next page",
    ])
    expect(screen.getByRole("button", { name: "Page 5" })).toHaveAttribute(
      "aria-current",
      "page"
    )
    await user.click(screen.getByRole("button", { name: "Page 5" }))
    await user.click(screen.getByRole("button", { name: "Page 6" }))
    await user.click(screen.getByRole("button", { name: "Previous page" }))
    await user.click(screen.getByRole("button", { name: "Next page" }))
    expect(onPage.mock.calls).toEqual([[6], [4], [6]])
  })

  it("reaches every control by Tab", async () => {
    const { user } = buttons({ page: 1, hasPrev: false })
    await user.tab()
    expect(
      screen.getByRole("combobox", { name: "Rows per page" })
    ).toHaveFocus()
    await user.tab()
    expect(screen.getByRole("button", { name: "Previous page" })).toHaveFocus()
    await user.tab()
    expect(screen.getByRole("button", { name: "Page 1" })).toHaveFocus()
  })

  it("says why Previous and Next do nothing at the ends", async () => {
    const { onPage, user } = buttons({
      page: 20,
      hasNext: false,
      total: 1000,
    })
    const next = screen.getByRole("button", { name: "Next page" })
    expect(next).toHaveAttribute("aria-disabled", "true")
    expect(next).toHaveAccessibleDescription("You are on the last page.")
    await user.click(next)
    expect(onPage).not.toHaveBeenCalled()
  })

  it("says a page past the last has no rows and goes to the last page", async () => {
    const { onPage, user } = buttons({
      page: 9,
      rows: 0,
      total: 120,
      hasNext: false,
    })
    expect(screen.getByText("Page 9 has no rows.")).toBeInTheDocument()
    expect(screen.queryByText(/of 120 logs/)).toBeNull()
    await user.click(screen.getByRole("button", { name: "Go to page 3" }))
    expect(onPage).toHaveBeenCalledWith(3)
  })

  it("sends a page past the end of an empty list to page 1", async () => {
    const { onPage, user } = buttons({
      page: 4,
      rows: 0,
      total: 0,
      hasNext: false,
    })
    await user.click(screen.getByRole("button", { name: "Go to page 1" }))
    expect(onPage).toHaveBeenCalledWith(1)
  })

  it("explains a first page", () => {
    buttons({ page: 1, hasPrev: false })
    expect(
      screen.getByRole("button", { name: "Previous page" })
    ).toHaveAccessibleDescription("You are on the first page.")
  })

  it("changes the page size", async () => {
    const { onPageSize, user } = buttons()
    await user.click(screen.getByRole("combobox", { name: "Rows per page" }))
    expect(
      (await screen.findAllByRole("option")).map((option) => option.textContent)
    ).toEqual(["50 per page", "100 per page", "250 per page"])
    await user.click(screen.getByRole("option", { name: "250 per page" }))
    expect(onPageSize).toHaveBeenCalledWith(250)
  })

  it("follows has_next and shows no last page while the total is unknown", async () => {
    const { onPage, user } = buttons({
      page: 3,
      rows: 50,
      total: undefined,
      totalRelation: "unknown",
    })
    expect(screen.getByText("101-150 logs in range")).toBeInTheDocument()
    const nav = screen.getByRole("navigation", { name: "Pagination" })
    expect(
      within(nav)
        .getAllByRole("button")
        .map((button) => button.getAttribute("aria-label"))
    ).toEqual(["Previous page", "Page 3", "Next page"])
    await user.click(screen.getByRole("button", { name: "Next page" }))
    expect(onPage).toHaveBeenCalledWith(4)
  })

  it("shows only the page number for a cursor result", () => {
    buttons({ byOffset: false, total: undefined, totalRelation: "unknown" })
    const nav = screen.getByRole("navigation", { name: "Pagination" })
    expect(within(nav).queryByRole("button", { name: "Page 4" })).toBeNull()
    expect(within(nav).getAllByText("Page 5")).toHaveLength(1)
  })

  it("keeps a disabled step a button in button mode", () => {
    buttons({ page: 1, hasPrev: false })
    const nav = screen.getByRole("navigation", { name: "Pagination" })
    expect(
      within(nav).getByRole("button", { name: "Previous page" })
    ).toHaveAttribute("aria-disabled", "true")
  })

  it("does not call a short last page past the end", () => {
    buttons({ page: 3, rows: 20, total: 120, hasNext: false })
    expect(screen.queryByText(/has no rows/)).toBeNull()
    expect(screen.getByText("101-120 of 120 logs in range")).toBeVisible()
  })

  it.each([
    ["gte", 10_000, "201-250 of at least 10,000 logs in range"],
    ["unknown", 10_000, "201-250 of about 10,000 logs in range"],
  ] as const)("words a %s total", (totalRelation, total, text) => {
    buttons({ totalRelation, total })
    expect(screen.getByText(text)).toBeInTheDocument()
  })
})

describe("Pager as links", () => {
  it("links every page into the address", async () => {
    const { user } = await links()
    expect(screen.getByRole("link", { name: "Page 6" })).toHaveAttribute(
      "href",
      "/dashboards?page=6"
    )
    expect(screen.getByRole("link", { name: "Page 1" })).toHaveAttribute(
      "href",
      "/dashboards"
    )
    expect(screen.getByRole("link", { name: "Page 5" })).toHaveAttribute(
      "aria-current",
      "page"
    )
    expect(screen.getByText("201-250 of 1,000 dashboards")).toBeInTheDocument()
    const nav = screen.getByRole("navigation", { name: "Pagination" })
    expect(
      within(nav)
        .getAllByRole("link")
        .filter((link) => link.hasAttribute("aria-current"))
        .map((link) => link.getAttribute("aria-label"))
    ).toEqual(["Page 5"])
    await user.click(screen.getByRole("link", { name: "Next page" }))
  })

  it("tells the caller about a plain click on another page", async () => {
    const { onNavigate, user } = await links()
    await user.click(screen.getByRole("link", { name: "Page 5" }))
    expect(onNavigate).not.toHaveBeenCalled()
    await user.click(screen.getByRole("link", { name: "Page 6" }))
    expect(onNavigate).toHaveBeenCalledWith(6)
  })

  it("links a page past the last to the last page", async () => {
    await links({ page: 9, rows: 0, total: 120, hasNext: false })
    expect(screen.getByText("Page 9 has no rows.")).toBeInTheDocument()
    expect(screen.getByRole("link", { name: "Go to page 3" })).toHaveAttribute(
      "href",
      "/dashboards?page=3"
    )
  })

  it("puts the page size in the address and returns to page 1", async () => {
    const { user, router } = await links()
    await user.click(screen.getByRole("combobox", { name: "Rows per page" }))
    await user.click(
      await screen.findByRole("option", { name: "100 per page" })
    )
    await vi.waitFor(() =>
      expect(router?.state.location.search).toEqual({ page_size: "100" })
    )
  })

  it("keeps a disabled end out of the address", async () => {
    await links({ page: 1, hasPrev: false })
    const previous = screen.getByRole("link", { name: "Previous page" })
    expect(previous).toHaveAttribute("aria-disabled", "true")
    expect(previous).not.toHaveAttribute("href")
  })
})
