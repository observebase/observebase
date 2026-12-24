import { renderHook, screen, waitFor } from "@testing-library/react"
import { QueryClientProvider } from "@tanstack/react-query"
import type { ReactNode } from "react"
import { describe, expect, it } from "vitest"

import { proposalKeys } from "@/api/keys"
import { componentSchemas } from "@/api/schema.zod.gen"
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu"
import { fixture } from "@/test/api-fixtures"
import { serveApi } from "@/test/api-routes"
import { must } from "@/test/must"
import { renderWithProviders, testQueryClient } from "@/test/render"

import { ProposalsItem, useOpenProposals } from "./proposals-button"

const dashboardId = "d1"

function serveProposals(count: number, nextCursor: string | null = null) {
  serveApi({
    [`GET /dashboards/${dashboardId}/proposals`]: {
      proposals: Array.from({ length: count }, (_, index) =>
        fixture(componentSchemas.ProposalSummary, {
          id: `p${String(index + 1)}`,
          title: `Rename panel ${String(index + 1)}`,
        })
      ),
      next_cursor: nextCursor,
    },
  })
}

function openProposals() {
  const queryClient = testQueryClient()
  const hook = renderHook(() => useOpenProposals(dashboardId), {
    wrapper: ({ children }: { children: ReactNode }) => (
      <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
    ),
  })
  const loaded = () =>
    waitFor(() =>
      expect(
        queryClient.getQueryData(proposalKeys.list(dashboardId, "open"))
      ).toBeDefined()
    )
  return { ...hook, loaded }
}

describe("useOpenProposals", () => {
  it("has nothing to show without open proposals", async () => {
    serveProposals(0)
    const { result, loaded } = openProposals()
    await loaded()
    expect(result.current).toBeNull()
  })

  it("counts the open proposals and marks a further page", async () => {
    serveProposals(2, "next")
    const { result } = openProposals()
    await waitFor(() =>
      expect(result.current).toMatchObject({ count: "2+", word: "proposals" })
    )
  })
})

describe("ProposalsItem", () => {
  it("links each open proposal from the More menu", async () => {
    serveProposals(1)
    const { result } = openProposals()
    await waitFor(() => expect(result.current).not.toBeNull())
    const { user } = renderWithProviders(
      <DropdownMenu>
        <DropdownMenuTrigger>More</DropdownMenuTrigger>
        <DropdownMenuContent>
          <ProposalsItem open={must(result.current ?? undefined)} />
        </DropdownMenuContent>
      </DropdownMenu>,
      { route: { path: "/", url: "/" } }
    )
    await user.click(await screen.findByRole("button", { name: "More" }))
    await screen.findByRole("menuitem", { name: "1 open proposal" })
    await user.keyboard("{ArrowDown}{ArrowRight}")
    expect(
      await screen.findByRole("menuitem", { name: /Rename panel 1/ })
    ).toHaveAttribute("href", "/proposals/p1")
  })
})
