import { QueryClientProvider, useQuery } from "@tanstack/react-query"
import { renderHook, waitFor } from "@testing-library/react"
import type { ReactNode } from "react"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"

import { completing } from "@/test/api-fixtures"
import { testQueryClient } from "@/test/render"

let paths: string[]

beforeEach(() => {
  paths = []
  history.replaceState(null, "", "/w/payments/agents")
  vi.resetModules()
  vi.stubGlobal(
    "fetch",
    completing((request: Request) => {
      paths.push(`${request.method} ${new URL(request.url).pathname}`)
      return Response.json({})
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

describe("the workspace list in a workspace", () => {
  it("is read at the root", async () => {
    const { myWorkspacesQuery } = await import("@/workspaces/queries")
    const list = renderHook(() => useQuery(myWorkspacesQuery()), {
      wrapper,
    }).result
    await waitFor(() => expect(list.current.isSuccess).toBe(true))
    expect(paths).toEqual(["GET /api/v1/me/workspaces"])
  })

  it("manages workspaces and their members at the root", async () => {
    const manage = await import("./manage-queries")
    const id = "0a1b2c3d-0000-4000-8000-0000000000a1"
    const user = "0a1b2c3d-0000-4000-8000-000000000001"
    const lists = [
      renderHook(() => useQuery(manage.workspacesQuery()), { wrapper }),
      renderHook(() => useQuery(manage.workspaceMembersQuery(id)), {
        wrapper,
      }),
      renderHook(() => useQuery(manage.installUsersQuery()), { wrapper }),
    ]
    await waitFor(() =>
      expect(lists.every((list) => !list.result.current.isPending)).toBe(true)
    )
    const create = renderHook(manage.useCreateWorkspace, { wrapper }).result
    const update = renderHook(manage.useUpdateWorkspace, { wrapper }).result
    const remove = renderHook(manage.useDeleteWorkspace, { wrapper }).result
    const set = renderHook(() => manage.useSetMember(id), { wrapper }).result
    const drop = renderHook(() => manage.useRemoveMember(id), {
      wrapper,
    }).result
    const sent = [
      create.current.mutateAsync({ name: "Ops", slug: "ops" }),
      update.current.mutateAsync({ id, name: "Ops" }),
      remove.current.mutateAsync(id),
      set.current.mutateAsync({ userId: user, role: "viewer" }),
      drop.current.mutateAsync(user),
    ]
    await Promise.allSettled(sent)
    expect(new Set(paths)).toEqual(
      new Set([
        "GET /api/v1/workspaces",
        `GET /api/v1/workspaces/${id}/members`,
        "GET /api/v1/install/users",
        "POST /api/v1/workspaces",
        `PATCH /api/v1/workspaces/${id}`,
        `DELETE /api/v1/workspaces/${id}`,
        `PUT /api/v1/workspaces/${id}/members/${user}`,
        `DELETE /api/v1/workspaces/${id}/members/${user}`,
      ])
    )
  })
})
