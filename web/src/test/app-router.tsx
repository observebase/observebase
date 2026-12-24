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
import type { Principal } from "@/lib/auth"
import { invalidateSession } from "@/lib/auth"
import { parseSearch, stringifySearch } from "@/lib/search"
import { responseSchemas } from "@/api/schema.zod.gen"
import { routeTree } from "@/routeTree.gen"

import { completing } from "./api-fixtures"
import { FakeEventSource } from "./fake-event-source"
import { testQueryClient } from "./render"

configure({ asyncUtilTimeout: 5000 })

export type AppRequest = {
  method: string
  path: string
  search: URLSearchParams
  body: unknown
}

type Handler = (request: AppRequest) => unknown

export type AppRoutes = Record<string, unknown>

export function appProblem(status: number, code: string, error = code) {
  return Response.json({ error, code }, { status })
}

export const appEditor: Principal = {
  kind: "user",
  id: "11111111-1111-4111-8111-111111111111",
  name: "Ada",
  role: "editor",
}

export const appAdmin: Principal = { ...appEditor, role: "admin" }

export const appViewer: Principal = { ...appEditor, role: "viewer" }

const documented = Object.entries(
  responseSchemas as Readonly<Record<string, Readonly<Record<string, object>>>>
)
  .map(([path, methods]) => ({
    params: (path.match(/\{/g) ?? []).length,
    pattern: new RegExp(
      `^${path.replace(/[.*+?^$()|[\]\\]/g, "\\$&").replace(/\\?\{[^}]+\\?\}/g, "[^/]+")}$`
    ),
    methods,
  }))
  .sort((a, b) => a.params - b.params)

function successStatus(method: string, path: string): number {
  const route = documented.find((candidate) => candidate.pattern.test(path))
  const statuses = Object.keys(route?.methods[method.toLowerCase()] ?? {})
    .map(Number)
    .filter((status) => status >= 200 && status < 300)
  return statuses.includes(200) ? 200 : (statuses[0] ?? 200)
}

type Options = { principal?: Principal; routes?: AppRoutes }

function serve(principal: Principal, routes: AppRoutes) {
  const requests: AppRequest[] = []
  const fetch = completing(
    async (input: Request | string, init?: RequestInit) => {
      const request =
        input instanceof Request
          ? input
          : new Request(new URL(input, "http://localhost"), init)
      const address = new URL(request.url)
      const text = request.method === "GET" ? "" : await request.clone().text()
      const sent: AppRequest = {
        method: request.method,
        path: address.pathname.replace(/^\/api\/v1/, ""),
        search: address.searchParams,
        body: text === "" ? undefined : (JSON.parse(text) as unknown),
      }
      requests.push(sent)
      if (sent.path === "/auth/session") {
        return Response.json({ authenticated: true, principal })
      }
      const key = `${sent.method} ${sent.path}`
      const route = routes[key]
      if (key === "GET /me" && !Object.hasOwn(routes, key)) {
        return Response.json({ ...principal, ...everythingOffered })
      }
      if (!Object.hasOwn(routes, key)) {
        return sent.method === "GET"
          ? Response.json({})
          : appProblem(404, "not_found")
      }
      const answer: unknown =
        typeof route === "function" ? await (route as Handler)(sent) : route
      if (answer instanceof Response) return answer
      const status = successStatus(sent.method, sent.path)
      if (answer === undefined || status === 204) {
        return new Response(null, {
          status: status === 200 ? 204 : status,
          headers: { "Content-Length": "0" },
        })
      }
      return Response.json(answer, { status })
    }
  )
  vi.stubGlobal("fetch", fetch)
  FakeEventSource.instances = []
  vi.stubGlobal("EventSource", FakeEventSource)
  invalidateSession()
  return {
    requests,
    sent: (method: string, path: string) =>
      requests.filter(
        (request) => request.method === method && request.path === path
      ),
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

export function renderApp(url: string, options: Options = {}) {
  const api = serve(options.principal ?? appEditor, options.routes ?? {})
  const queryClient = testQueryClient()
  const router = createRouter({
    routeTree,
    context: { queryClient },
    history: createMemoryHistory({ initialEntries: [url] }),
    parseSearch,
    stringifySearch,
  })
  return { ...mount(router, queryClient), ...api }
}

export function renderRouted(
  ui: ReactNode,
  options: Options & { url?: string } = {}
) {
  const principal = options.principal ?? appEditor
  const api = serve(principal, options.routes ?? {})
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
    component: () => ui,
  })
  const router = createRouter({
    routeTree: root.addChildren([authed.addChildren([page])]),
    history: createMemoryHistory({ initialEntries: [options.url ?? "/"] }),
    parseSearch,
    stringifySearch,
  })
  return { ...mount(router, queryClient), ...api }
}
