import type { ReactNode } from "react"
import { QueryClientProvider, type QueryClient } from "@tanstack/react-query"
import {
  createMemoryHistory,
  createRootRoute,
  createRoute,
  createRouter,
  Outlet,
  RouterProvider,
  type AnyRouter,
} from "@tanstack/react-router"
import { configure, render } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { vi } from "vitest"

import { everythingOffered } from "@/api/me"
import type { components } from "@/api/schema.gen"
import { Toaster } from "@/components/ui/sonner"
import { invalidateSession, leaveSession } from "@/lib/auth"
import { parseSearch, stringifySearch } from "@/lib/search"
import { routeTree } from "@/routeTree.gen"
import { TraceHost } from "@/chat/run-panel/trace-host"
import { PanelHostContext } from "@/shell/side-panel"

import { completing } from "./api-fixtures"
import { FakeEventSource } from "./fake-event-source"
import { testQueryClient } from "./render"

configure({ asyncUtilTimeout: 10_000 })
vi.setConfig({ testTimeout: 30_000 })

export type Principal = components["schemas"]["Principal"]

export type Sent = {
  method: string
  base: string
  path: string
  search: URLSearchParams
  body: unknown
}

type Handler = (request: Sent) => unknown

export type Routes = Record<string, unknown>

export const ada: Principal = {
  kind: "user",
  id: "0a1b2c3d-0000-4000-8000-000000000001",
  name: "Ada Lovelace",
  email: "ada@example.com",
  role: "admin",
}

export const asRole = (role: Principal["role"]): Principal => ({ ...ada, role })

export function problem(status: number, code: string, error = "Refused") {
  return Response.json({ error, code }, { status })
}

export function serve(routes: Routes, principal: Principal | null = ada) {
  const sent: Sent[] = []
  const fetch = completing(
    async (input: Request | string, init?: RequestInit) => {
      const request =
        input instanceof Request
          ? input
          : new Request(new URL(input, "http://localhost"), init)
      const url = new URL(request.url)
      const text = request.method === "GET" ? "" : await request.clone().text()
      let body: unknown
      try {
        body = text === "" ? undefined : JSON.parse(text)
      } catch {
        body = text
      }
      const scoped = /^(\/w\/[^/]+)?\/api\/v1/.exec(url.pathname)
      const call: Sent = {
        method: request.method,
        base: scoped?.[1] ?? "",
        path: url.pathname.slice(scoped?.[0].length ?? 0),
        search: url.searchParams,
        body,
      }
      sent.push(call)
      const key = `${call.method} ${call.path}`
      const known = Object.hasOwn(routes, key)
      const route = routes[key]
      if (!known && call.path === "/auth/session") {
        return Response.json(
          principal === null
            ? { authenticated: false }
            : { authenticated: true, principal }
        )
      }
      if (!known && key === "GET /me") {
        return principal === null
          ? problem(401, "unauthorized", "Sign in")
          : Response.json({ ...principal, ...everythingOffered })
      }
      if (!known) {
        return call.method === "GET"
          ? Response.json({})
          : problem(404, "not_found", "Not found")
      }
      const answer: unknown =
        typeof route === "function" ? await (route as Handler)(call) : route
      if (answer instanceof Response) return answer
      if (answer === undefined || answer === null) {
        return new Response(null, { status: 204 })
      }
      return Response.json(answer, {
        status: call.method === "POST" ? 201 : 200,
      })
    }
  )
  vi.stubGlobal("fetch", fetch)
  FakeEventSource.instances = []
  vi.stubGlobal("EventSource", FakeEventSource)
  return {
    fetch,
    sent,
    calls: (method: string, path: string) =>
      sent.filter((call) => call.method === method && call.path === path),
  }
}

function mount(router: AnyRouter, queryClient: QueryClient) {
  const user = userEvent.setup()
  const result = render(
    <QueryClientProvider client={queryClient}>
      <RouterProvider router={router} />
    </QueryClientProvider>
  )
  return { ...result, user, router, queryClient }
}

type AppOptions = {
  principal?: Principal | null
  routes?: Routes
  base?: string
}

export function renderApp(url: string, options: AppOptions = {}) {
  const server = serve(
    options.routes ?? {},
    options.principal === undefined ? ada : options.principal
  )
  leaveSession()
  invalidateSession()
  const queryClient = testQueryClient()
  const base = options.base ?? ""
  const router = createRouter({
    routeTree,
    basepath: base || "/",
    context: { queryClient },
    history: createMemoryHistory({ initialEntries: [base + url] }),
    parseSearch,
    stringifySearch,
  })
  return { ...mount(router, queryClient), ...server }
}

function PanelHost({ children }: { children: ReactNode }) {
  return (
    <PanelHostContext value={document.body}>
      <TraceHost>{children}</TraceHost>
      <Toaster />
    </PanelHostContext>
  )
}

export function renderPage(
  ui: ReactNode,
  options: { principal?: Principal; routes?: Routes; url?: string } = {}
) {
  const principal = options.principal ?? ada
  const server = serve(options.routes ?? {}, principal)
  const queryClient = testQueryClient()
  const root = createRootRoute({ component: Outlet })
  const authed = createRoute({
    getParentRoute: () => root,
    id: "_authed",
    beforeLoad: () => ({ principal }),
    component: Outlet,
  })
  const page = createRoute({
    getParentRoute: () => authed,
    path: "$",
    component: () => <PanelHost>{ui}</PanelHost>,
  })
  const router = createRouter({
    routeTree: root.addChildren([authed.addChildren([page])]),
    history: createMemoryHistory({ initialEntries: [options.url ?? "/"] }),
    parseSearch,
    stringifySearch,
  })
  return { ...mount(router, queryClient), ...server }
}
