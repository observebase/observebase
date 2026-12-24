import { QueryClientProvider } from "@tanstack/react-query"
import { renderHook, waitFor } from "@testing-library/react"
import type { ReactNode } from "react"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"

import { completing } from "@/test/api-fixtures"
import { testQueryClient } from "@/test/render"

let paths: string[]

beforeEach(() => {
  paths = []
  history.replaceState(null, "", "/w/payments/users")
  vi.resetModules()
  vi.stubGlobal(
    "fetch",
    completing((request: Request) => {
      paths.push(`${request.method} ${new URL(request.url).pathname}`)
      return new Response(null, { status: 204 })
    })
  )
})

afterEach(() => {
  vi.unstubAllGlobals()
  history.replaceState(null, "", "/")
})

function wrapper({ children }: { children: ReactNode }) {
  return (
    <QueryClientProvider client={testQueryClient()}>
      {children}
    </QueryClientProvider>
  )
}

describe("users actions in a workspace", () => {
  it("send the install-scope calls to the root", async () => {
    const { useUserAction } = await import("./user-lifecycle")
    const { useSignOutEverywhere } = await import("./queries")
    const action = renderHook(useUserAction, { wrapper }).result
    const signOut = renderHook(() => useSignOutEverywhere("u-ada"), {
      wrapper,
    }).result
    for (const kind of ["deactivate", "reactivate", "remove"] as const) {
      await action.current.mutateAsync({ id: "u-grace", action: kind })
    }
    await signOut.current.mutateAsync("u-grace")
    await waitFor(() => expect(paths).toHaveLength(4))
    expect(paths).toEqual([
      "POST /api/v1/users/u-grace/deactivate",
      "POST /api/v1/users/u-grace/reactivate",
      "DELETE /api/v1/users/u-grace",
      "DELETE /api/v1/users/u-grace/sessions",
    ])
  })

  it("keep a removal from the workspace in the workspace", async () => {
    const { useUserAction } = await import("./user-lifecycle")
    const action = renderHook(useUserAction, { wrapper }).result
    await action.current.mutateAsync({
      id: "u-grace",
      action: "remove_from_workspace",
    })
    expect(paths).toEqual([
      "DELETE /w/payments/api/v1/users/u-grace/membership",
    ])
  })

  it("keep a role change in the workspace", async () => {
    const { useSetRole } = await import("./queries")
    const setRole = renderHook(useSetRole, { wrapper }).result
    await setRole.current.mutateAsync({ id: "u-grace", role: "editor" })
    expect(paths).toEqual(["PATCH /w/payments/api/v1/users/u-grace"])
  })
})
