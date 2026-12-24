import type { ReactNode } from "react"
import { QueryClientProvider, type QueryClient } from "@tanstack/react-query"
import {
  createMemoryHistory,
  createRootRoute,
  createRoute,
  createRouter,
  RouterProvider,
} from "@tanstack/react-router"
import { render } from "@testing-library/react"
import userEvent from "@testing-library/user-event"

import type { components } from "@/api/schema.gen"
import { parseSearch, stringifySearch } from "@/lib/search"

import { testQueryClient } from "./render"

type Principal = components["schemas"]["Principal"]

export const me: Principal = {
  kind: "user",
  id: "u1",
  name: "Ada",
  email: "ada@example.com",
  role: "editor",
}

type Options = {
  principal?: Principal
  path?: string
  url?: string
  queryClient?: QueryClient
}

export function renderAuthed(ui: ReactNode, options: Options = {}) {
  const principal = options.principal ?? me
  const root = createRootRoute()
  const authed = createRoute({
    getParentRoute: () => root,
    id: "_authed",
    beforeLoad: () => ({ principal }),
  })
  const page = createRoute({
    getParentRoute: () => authed,
    path: options.path ?? "/",
    component: () => ui,
  })
  const router = createRouter({
    routeTree: root.addChildren([authed.addChildren([page])]),
    history: createMemoryHistory({
      initialEntries: [options.url ?? options.path ?? "/"],
    }),
    parseSearch,
    stringifySearch,
  })
  const queryClient = options.queryClient ?? testQueryClient()
  const user = userEvent.setup()
  const result = render(
    <QueryClientProvider client={queryClient}>
      <RouterProvider router={router} />
    </QueryClientProvider>
  )
  return { ...result, user, queryClient, router }
}
