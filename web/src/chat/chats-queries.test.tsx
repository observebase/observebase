import { QueryClientProvider } from "@tanstack/react-query"
import { renderHook, waitFor } from "@testing-library/react"
import type { ReactNode } from "react"
import { describe, expect, it } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture } from "@/test/api-fixtures"
import { fakeApi, type SentRequest } from "@/test/signed-in"
import { testQueryClient } from "@/test/render"

import { useChats, type Chat } from "./chats-queries"

function chat(id: string, dashboard: string): Chat {
  return fixture(componentSchemas.Chat, {
    id,
    dashboard_id: dashboard,
    subject: { kind: "dashboard", id: dashboard },
  })
}

function list(chats: Chat[]) {
  return fixture(componentSchemas.ChatList, {
    chats,
    next_cursor: null,
    total_count: chats.length,
  })
}

function wrapper() {
  const queryClient = testQueryClient()
  return ({ children }: { children: ReactNode }) => (
    <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
  )
}

describe("useChats", () => {
  it("keeps the previous page while paging within one dashboard", async () => {
    let release: () => void = () => undefined
    const gate = new Promise<void>((resolve) => {
      release = resolve
    })
    fakeApi({
      "GET /chats": async (request: SentRequest) => {
        if (request.search.get("offset") === "0")
          return list([chat("first", "d1")])
        await gate
        return list([chat("second", "d1")])
      },
    })
    const { result, rerender } = renderHook(
      ({ page }: { page: number }) => useChats({ dashboardId: "d1" }, 1, page),
      { wrapper: wrapper(), initialProps: { page: 1 } }
    )
    await waitFor(() => expect(result.current.chats).toHaveLength(1))
    rerender({ page: 2 })
    expect(result.current.chats.map((each) => each.id)).toEqual(["first"])
    release()
    await waitFor(() =>
      expect(result.current.chats.map((each) => each.id)).toEqual(["second"])
    )
  })

  it("never shows another dashboard's chats while its own load", async () => {
    let release: () => void = () => undefined
    const gate = new Promise<void>((resolve) => {
      release = resolve
    })
    fakeApi({
      "GET /chats": async (request: SentRequest) => {
        if (request.search.get("dashboard_id") === "d1")
          return list([chat("one", "d1")])
        await gate
        return list([chat("two", "d2")])
      },
    })
    const { result, rerender } = renderHook(
      ({ dashboard }: { dashboard: string }) =>
        useChats({ dashboardId: dashboard }, 50),
      { wrapper: wrapper(), initialProps: { dashboard: "d1" } }
    )
    await waitFor(() => expect(result.current.chats).toHaveLength(1))
    rerender({ dashboard: "d2" })
    expect(result.current.chats).toEqual([])
    release()
    await waitFor(() =>
      expect(result.current.chats.map((each) => each.id)).toEqual(["two"])
    )
  })
})
