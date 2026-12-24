import { vi } from "vitest"

import { responseSchemas } from "@/api/schema.zod.gen"

import { completing } from "./api-fixtures"

type Handler = (request: Request) => unknown

export type Routes = Record<string, unknown>

export type Sent = {
  method: string
  path: string
  search: string
  body: unknown
}

export function problem(status: number, code: string, error = code) {
  return Response.json({ code, error }, { status })
}

const documented = Object.entries(
  responseSchemas as Readonly<Record<string, Readonly<Record<string, object>>>>
).map(([path, methods]) => ({
  params: (path.match(/\{/g) ?? []).length,
  pattern: new RegExp(`^${path.replace(/\{[^}]+\}/g, "[^/]+")}$`),
  methods,
}))

function successStatus(method: string, path: string, empty: boolean): number {
  const statuses = documented
    .filter((route) => route.pattern.test(path))
    .sort((a, b) => a.params - b.params)[0]?.methods[method.toLowerCase()]
  const ok = Object.keys(statuses ?? {})
    .map(Number)
    .filter((status) => status >= 200 && status < 300)
  if (empty) return ok.includes(204) ? 204 : (ok[0] ?? 204)
  return ok.find((status) => status !== 204) ?? 200
}

export function serveApi(routes: Routes) {
  const sent: Sent[] = []
  const fetch = completing(
    async (input: Request | string, init?: RequestInit) => {
      const request =
        input instanceof Request
          ? input
          : new Request(new URL(input, "http://localhost"), init)
      const url = new URL(request.url)
      const path = url.pathname.replace(/^\/api\/v1/, "")
      const text = request.method === "GET" ? "" : await request.clone().text()
      sent.push({
        method: request.method,
        path,
        search: url.search,
        body: text === "" ? undefined : JSON.parse(text),
      })
      const route = routes[`${request.method} ${path}`]
      if (route === undefined) return problem(404, "not_found")
      const reply: unknown =
        typeof route === "function" ? await (route as Handler)(request) : route
      if (reply instanceof Response) return reply
      const status = successStatus(request.method, path, reply === null)
      if (reply === null || status === 204) {
        return new Response(null, { status })
      }
      return Response.json(reply, { status })
    }
  )
  vi.stubGlobal("fetch", fetch)
  return {
    fetch,
    sent,
    calls: (method: string, path: string) =>
      sent.filter((call) => call.method === method && call.path === path),
  }
}
