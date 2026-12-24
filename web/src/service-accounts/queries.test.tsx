import { QueryClientProvider, useQuery } from "@tanstack/react-query"
import { renderHook, waitFor } from "@testing-library/react"
import type { ReactNode } from "react"
import { afterEach, describe, expect, it, vi } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture } from "@/test/api-fixtures"
import { testQueryClient } from "@/test/render"
import { fakeApi } from "@/test/signed-in"

import { serviceAccountKeysQuery } from "./queries"

const key = fixture(componentSchemas.ServiceAccountKey, {
  id: "k1",
  service_account_id: "a1",
  last_used_at: null,
})

afterEach(() => {
  vi.unstubAllGlobals()
})

describe("a service account's keys", () => {
  it("are read again when the page opens, so Last used is current", async () => {
    let lastUsed: string | null = null
    fakeApi({
      "GET /service-accounts/a1/keys": () => ({
        items: [{ ...key, last_used_at: lastUsed }],
        next_cursor: null,
        total_count: 1,
      }),
    })
    const queryClient = testQueryClient()
    const wrapper = ({ children }: { children: ReactNode }) => (
      <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
    )

    const first = renderHook(() => useQuery(serviceAccountKeysQuery("a1")), {
      wrapper,
    })
    await waitFor(() => expect(first.result.current.data?.[0]?.id).toBe("k1"))
    expect(first.result.current.data?.[0]?.last_used_at).toBeNull()
    first.unmount()

    lastUsed = "2026-12-07T10:00:00Z"
    const second = renderHook(() => useQuery(serviceAccountKeysQuery("a1")), {
      wrapper,
    })
    await waitFor(() =>
      expect(second.result.current.data?.[0]?.last_used_at).toBe(
        "2026-12-07T10:00:00Z"
      )
    )
  })
})
