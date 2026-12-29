import { useState, type ReactNode } from "react"
import { QueryClientProvider, type QueryClient } from "@tanstack/react-query"
import {
  createMemoryHistory,
  createRootRoute,
  createRoute,
  createRouter,
  Outlet,
  RouterProvider,
} from "@tanstack/react-router"
import { configure, render } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { vi } from "vitest"

import { getSession, type Principal } from "@/lib/auth"
import { parseSearch, stringifySearch } from "@/lib/search"
import { TraceHost } from "@/chat/run-panel/trace-host"
import { PanelHostContext } from "@/shell/side-panel"
import { ActionsHostContext } from "@/shell/top-row-actions"
import { LeadHostContext } from "@/shell/top-row-lead"

import { completing } from "./api-fixtures"
import { testQueryClient } from "./render"

configure({ asyncUtilTimeout: 5000 })
vi.setConfig({ testTimeout: 30_000 })

export const editor: Principal = {
  kind: "user",
  id: "u1",
  name: "Ada",
  role: "editor",
}

type Handler = (request: SentRequest) => unknown

export type SentRequest = {
  method: string
  path: string
  search: URLSearchParams
  body: unknown
}

export function problem(
  status: number,
  code: string,
  error = "refused"
): Response {
  return Response.json({ error, code }, { status })
}

export function respond(status: number, body: unknown): Response {
  return Response.json(body, { status })
}

export function created(body: unknown): Response {
  return respond(201, body)
}

export function failing(): never {
  throw new Error("the request failed")
}

export function fakeApi(routes: Record<string, unknown>) {
  const requests: SentRequest[] = []
  const fetch = completing(
    async (asked: Request | string, init?: RequestInit) => {
      const input =
        asked instanceof Request
          ? asked
          : new Request(new URL(asked, "http://localhost"), init)
      const url = new URL(input.url)
      const text = await input.clone().text()
      const request: SentRequest = {
        method: input.method,
        path: url.pathname.replace(/^\/api\/v1/, ""),
        search: url.searchParams,
        body: text === "" ? undefined : (JSON.parse(text) as unknown),
      }
      requests.push(request)
      const key = `${request.method} ${request.path}`
      if (!Object.hasOwn(routes, key))
        return problem(404, "not_found", "not found")
      const route = routes[key]
      const answer: unknown =
        typeof route === "function" ? await (route as Handler)(request) : route
      if (answer instanceof Response) return answer.clone()
      if (answer === undefined) return new Response(null, { status: 204 })
      return Response.json(answer)
    }
  )
  vi.stubGlobal("fetch", fetch)
  return {
    requests,
    sent: (method: string, path: string) =>
      requests.filter(
        (request) => request.method === method && request.path === path
      ),
  }
}

export function PanelHost({ children }: { children: ReactNode }) {
  const [host, setHost] = useState<HTMLElement | null>(null)
  return (
    <PanelHostContext value={host}>
      <TraceHost>{children}</TraceHost>
      <div ref={setHost} />
    </PanelHostContext>
  )
}

export function LeadHost({ children }: { children: ReactNode }) {
  const [host, setHost] = useState<HTMLElement | null>(null)
  return (
    <LeadHostContext value={host}>
      <div ref={setHost} />
      {children}
    </LeadHostContext>
  )
}

export function ActionsHost({ children }: { children: ReactNode }) {
  const [host, setHost] = useState<HTMLElement | null>(null)
  return (
    <ActionsHostContext value={host}>
      <div ref={setHost} role="toolbar" aria-label="Page actions" />
      {children}
    </ActionsHostContext>
  )
}

type Options = {
  principal?: Principal
  asksSession?: boolean
  url?: string
  queryClient?: QueryClient
}

export async function renderSignedIn(ui: ReactNode, options: Options = {}) {
  const principal = options.principal ?? editor
  const queryClient = options.queryClient ?? testQueryClient()
  const root = createRootRoute({ component: Outlet })
  const authed = createRoute({
    getParentRoute: () => root,
    id: "_authed",
    beforeLoad: async () => {
      if (options.asksSession !== true) return { principal }
      const session = await getSession()
      if (!session.authenticated || session.principal === null) {
        throw new Error("nobody is signed in")
      }
      return { principal: session.principal }
    },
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
  await router.load()
  const user = userEvent.setup()
  const result = render(
    <QueryClientProvider client={queryClient}>
      <RouterProvider router={router} />
    </QueryClientProvider>
  )
  return { ...result, user, queryClient, router }
}
