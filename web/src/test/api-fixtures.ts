import { vi } from "vitest"
import * as z from "zod/mini"

import { responseSchemas } from "@/api/schema.zod.gen"

export type Partially<T> = T extends readonly (infer E)[]
  ? Partially<E>[]
  : T extends object
    ? { [K in keyof T]?: Partially<T[K]> }
    : T

type Def = {
  type: string
  innerType?: z.ZodMiniType
  getter?: () => z.ZodMiniType
  shape?: Record<string, z.ZodMiniType>
  catchall?: z.ZodMiniType
  element?: z.ZodMiniType
  valueType?: z.ZodMiniType
  options?: z.ZodMiniType[]
  entries?: Record<string, unknown>
  values?: unknown[]
  in?: z.ZodMiniType
  left?: z.ZodMiniType
  right?: z.ZodMiniType
}

function defOf(schema: z.ZodMiniType): Def {
  return (schema as unknown as { _zod: { def: Def } })._zod.def
}

function isPlain(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value)
}

function sample(schema: z.ZodMiniType): unknown {
  const def = defOf(schema)
  switch (def.type) {
    case "string":
      return ""
    case "number":
      return 0
    case "boolean":
      return false
    case "null":
    case "nullable":
    case "unknown":
      return null
    case "literal":
      return def.values?.[0]
    case "enum":
      return Object.values(def.entries ?? {})[0]
    case "array":
      return []
    case "record":
      return {}
    case "object":
      return complete(schema, {}, "")
    case "lazy":
      return sample(def.getter!())
    case "union":
      return sample(def.options![0]!)
    case "catch":
    case "default":
      return sample(def.innerType!)
    case "pipe":
      return sample(def.in!)
    default:
      throw new Error(`no sample for a ${def.type} schema`)
  }
}

function complete(
  schema: z.ZodMiniType,
  partial: unknown,
  at: string
): unknown {
  if (partial === undefined) return sample(schema)
  if (z.safeParse(schema, partial).success) return partial
  const def = defOf(schema)
  switch (def.type) {
    case "nullable":
      return partial === null ? null : complete(def.innerType!, partial, at)
    case "optional":
    case "catch":
    case "default":
      return complete(def.innerType!, partial, at)
    case "lazy":
      return complete(def.getter!(), partial, at)
    case "pipe":
      return complete(def.in!, partial, at)
    case "array":
      return Array.isArray(partial)
        ? partial.map((item, index) =>
            complete(def.element!, item, `${at}/${index}`)
          )
        : partial
    case "record":
      return isPlain(partial)
        ? Object.fromEntries(
            Object.entries(partial).map(([key, value]) => [
              key,
              complete(def.valueType!, value, `${at}/${key}`),
            ])
          )
        : partial
    case "object": {
      if (!isPlain(partial)) return partial
      const shape = def.shape ?? {}
      const strict = def.catchall && defOf(def.catchall).type === "never"
      const out: Record<string, unknown> = {}
      for (const [key, value] of Object.entries(partial)) {
        if (!(key in shape) && strict) {
          throw new Error(`${at}/${key} is not in the API document`)
        }
        if (!(key in shape)) out[key] = value
      }
      for (const [key, field] of Object.entries(shape)) {
        if (key in partial) {
          out[key] = complete(field, partial[key], `${at}/${key}`)
        } else if (defOf(field).type !== "optional") {
          out[key] = sample(field)
        }
      }
      return out
    }
    case "union": {
      for (const option of def.options ?? []) {
        try {
          const value = complete(option, partial, at)
          if (z.safeParse(option, value).success) return value
        } catch {
          continue
        }
      }
      return partial
    }
    default:
      return partial
  }
}

type Statuses = Readonly<Record<number, z.ZodMiniType | null>>

const routes = Object.entries(
  responseSchemas as Readonly<
    Record<string, Readonly<Record<string, Statuses>>>
  >
)
  .map(([path, methods]) => ({
    params: (path.match(/\{/g) ?? []).length,
    pattern: new RegExp(
      `^(?:/w/[^/]+)?/api/v1${path.replace(/[.*+?^$()|[\]\\]/g, "\\$&").replace(/\\?\{[^}]+\\?\}/g, "[^/]+")}$`
    ),
    methods,
  }))
  .sort((a, b) => a.params - b.params)

function documentedSchema(method: string, url: string, status: number) {
  const { pathname } = new URL(url, "http://localhost")
  const route = routes.find((candidate) => candidate.pattern.test(pathname))
  return route?.methods[method.toLowerCase()]?.[status] ?? null
}

async function completed(request: Request, response: Response) {
  if (response.status === 204) return response
  const schema = documentedSchema(request.method, request.url, response.status)
  if (schema === null) return response
  let body: unknown
  try {
    body = JSON.parse(await response.clone().text())
  } catch {
    return response
  }
  let value: unknown
  try {
    value = complete(schema, body, "")
  } catch {
    return response
  }
  if (!z.safeParse(schema, value).success) return response
  return new Response(JSON.stringify(value), {
    status: response.status,
    statusText: response.statusText,
    headers: response.headers,
  })
}

type Fetch = (input: never, init?: never) => unknown

export function completing(fetch: Fetch) {
  return vi.fn(async (input: Request | string | URL, init?: RequestInit) => {
    const response = (await fetch(input as never, init as never)) as Response
    const request =
      input instanceof Request
        ? input
        : new Request(new URL(String(input), "http://localhost"), init)
    return completed(request, response)
  })
}

export function fixture<T>(schema: z.ZodMiniType<T>, partial: Partially<T>): T {
  const value = complete(schema, partial, "")
  const result = z.safeParse(schema, value)
  if (result.success) return value as T
  const paths = result.error.issues.map(
    (issue) => `/${issue.path.map(String).join("/")}: ${issue.code}`
  )
  throw new Error(`fixture does not match the API document: ${paths.join(",")}`)
}
