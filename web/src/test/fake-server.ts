import { vi } from "vitest"
import type * as z from "zod/mini"

import { responseSchemas } from "@/api/schema.zod.gen"
import type { Dashboard } from "@/spec"

import { completing, fixture, type Partially } from "./api-fixtures"
import { FakeEventSource } from "./fake-event-source"

export type Sent = {
  method: string
  path: string
  search: string
  body: unknown
}

type Answer = Response | Record<string, unknown> | null
type Handler =
  Answer | ((request: Sent, params: string[]) => Answer | Promise<Answer>)

export function json(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  })
}

export function problem(status: number, code: string, extra: object = {}) {
  return json({ error: `${code} problem`, code, ...extra }, status)
}

function compile(key: string) {
  const [method = "GET", path = ""] = key.split(" ")
  const pattern = new RegExp(
    `^/api/v1${path.replace(/\{[^}]+\}/g, "([^/]+)")}$`
  )
  return { method, pattern }
}

export function fakeServer(routes: Record<string, Handler>) {
  const compiled = Object.entries(routes).map(([key, handler]) => ({
    ...compile(key),
    handler,
  }))
  const sent: Sent[] = []
  const fetch = completing(
    async (input: Request | string, init?: RequestInit) => {
      const request =
        input instanceof Request
          ? input
          : new Request(new URL(input, "http://localhost"), init)
      const url = new URL(request.url)
      const text = await request.clone().text()
      const entry: Sent = {
        method: request.method,
        path: url.pathname,
        search: url.search,
        body: text === "" ? undefined : (JSON.parse(text) as unknown),
      }
      sent.push(entry)
      for (const route of compiled) {
        if (route.method !== request.method) continue
        const match = route.pattern.exec(url.pathname)
        if (!match) continue
        const answer =
          typeof route.handler === "function"
            ? await route.handler(entry, match.slice(1))
            : route.handler
        if (answer instanceof Response) return answer
        if (answer === null) return new Response(null, { status: 204 })
        return json(answer)
      }
      return request.method === "GET" ? json({}) : problem(404, "not_found")
    }
  )
  vi.stubGlobal("fetch", fetch)
  vi.stubGlobal("EventSource", FakeEventSource)
  return {
    sent,
    fetch,
    calls: (method: string, path: string | RegExp) =>
      sent.filter(
        (request) =>
          request.method === method &&
          (typeof path === "string"
            ? request.path === `/api/v1${path}`
            : path.test(request.path))
      ),
  }
}

const envelopeSchema = responseSchemas["/dashboards/{id}"].get[200]

type Envelope = z.output<typeof envelopeSchema>

export function envelopeFixture(
  spec: Dashboard,
  partial: {
    id?: string | undefined
    version?: number
    latest?: number
    role?: "viewer" | "commenter" | "editor" | "admin"
    dashboard?: Partially<Envelope["dashboard"]>
    unverified?: Partially<Envelope["version"]["unverified"]>
  } = {}
) {
  const version = partial.version ?? 3
  const role = partial.role ?? "editor"
  const editing = role === "editor" || role === "admin"
  return fixture(envelopeSchema, {
    dashboard: {
      id: partial.id ?? "dash1",
      title: spec.title,
      latest_version: partial.latest ?? version,
      created_at: "2026-11-01T10:00:00Z",
      updated_at: "2026-11-02T10:00:00Z",
      updated_by: { kind: "user" as const, id: "u1", name: "Ada" },
      creator: {
        author: { kind: "user", id: "u1", name: "Ada" },
        via: "direct",
        actor: { kind: "user", id: "u1", name: "Ada", label: "Ada" },
      },
      folder: { id: "f1", title: "Payments", general: false, personal: false },
      permissions: {
        comment: role !== "viewer",
        edit: editing,
        manage: role === "admin",
        create: editing,
      },
      can_delete: editing,
      can_annotate: role !== "viewer",
      managed_by: "workspace",
      ...partial.dashboard,
    },
    version: {
      version,
      parent_version: version > 1 ? version - 1 : null,
      summary: `Version ${version}`,
      author: { kind: "user", id: "u1", name: "Ada" },
      created_at: "2026-11-02T10:00:00Z",
      actor: { kind: "user", id: "u1", name: "Ada", label: "Ada" },
      spec: { ...spec },
      unverified: { panels: [], variables: [], ...partial.unverified },
    },
  })
}

export function session(role: "viewer" | "commenter" | "editor" | "admin") {
  return {
    authenticated: true,
    principal: { kind: "user", id: "u1", name: "Ada", role },
  }
}
