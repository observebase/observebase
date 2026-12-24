import { screen } from "@testing-library/react"
import { afterEach, expect, it, vi } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture } from "@/test/api-fixtures"
import { renderApp } from "@/test/web-app"

vi.hoisted(() => {
  history.replaceState(null, "", "/w/payments/search")
})

afterEach(() => {
  vi.unstubAllGlobals()
})

it("links a result whose address carries the base without doubling it", async () => {
  renderApp("/search?q=checkout", {
    base: "/w/payments",
    routes: {
      "GET /search": {
        results: [
          fixture(componentSchemas.SearchResult, {
            kind: "dashboard",
            id: "11111111-1111-4111-8111-111111111111",
            title: "Checkout",
            url: "/w/payments/d/11111111-1111-4111-8111-111111111111/checkout",
          }),
        ],
        next_cursor: null,
      },
    },
  })
  expect(await screen.findByRole("link", { name: /Checkout/ })).toHaveAttribute(
    "href",
    "/w/payments/d/11111111-1111-4111-8111-111111111111/checkout"
  )
})
