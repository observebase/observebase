import { QueryClientProvider } from "@tanstack/react-query"
import { renderHook, waitFor } from "@testing-library/react"
import type { ReactNode } from "react"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"

import { completing } from "@/test/api-fixtures"
import { testQueryClient } from "@/test/render"

let paths: string[]

beforeEach(() => {
  paths = []
  history.replaceState(null, "", "/w/payments/cli-login/r1")
  vi.resetModules()
  vi.stubGlobal(
    "fetch",
    completing((request: Request) => {
      paths.push(`${request.method} ${new URL(request.url).pathname}`)
      return Response.json({ code: "not_found" }, { status: 404 })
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

describe("CLI sign-in calls from a workspace address", () => {
  it("go to the root", async () => {
    const { useAnswerCLILogin, useCLILoginRequest } = await import("./queries")
    renderHook(() => useCLILoginRequest("r1"), { wrapper })
    const answer = renderHook(() => useAnswerCLILogin("r1"), { wrapper }).result
    await waitFor(() => expect(paths).toHaveLength(1))
    for (const choice of ["approve", "deny"] as const) {
      await answer.current.mutateAsync(choice).catch(() => undefined)
    }
    expect(paths).toEqual([
      "GET /api/v1/auth/cli/requests/r1",
      "POST /api/v1/auth/cli/requests/r1/approve",
      "POST /api/v1/auth/cli/requests/r1/deny",
    ])
  })
})
