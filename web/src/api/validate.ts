import type { Middleware } from "openapi-fetch"
import * as z from "zod/mini"

import { onlyUnknownMembers } from "@/lib/parse"

import { ApiError } from "./errors"
import { loadApiSchemas } from "./schemas"

type Statuses = Readonly<Record<number, z.ZodMiniType | null>>
type Routes = Readonly<Record<string, Readonly<Record<string, Statuses>>>>

async function schemas(): Promise<{ routes: Routes; error: z.ZodMiniType }> {
  const { responseSchemas, componentSchemas } = await loadApiSchemas()
  return { routes: responseSchemas, error: componentSchemas.Error }
}

function report(route: string, status: number, problems: string[]) {
  if (!import.meta.env.DEV) return
  console.warn(`Unexpected response from ${route} (${status})`, problems)
}

function issuePaths(error: z.core.$ZodError): string[] {
  return error.issues.map((issue) => {
    const at = issue.path.map(String).join(".") || "(body)"
    const keys =
      issue.code === "unrecognized_keys" ? ` ${issue.keys.join(",")}` : ""
    return `${at}: ${issue.code}${keys}`
  })
}

async function readJsonCopy(
  response: Response
): Promise<{ value: unknown } | null> {
  try {
    const text = await response.clone().text()
    return text === "" ? null : { value: JSON.parse(text) }
  } catch {
    return null
  }
}

async function readJson(
  response: Response
): Promise<{ bytes: ArrayBuffer; value: unknown } | null> {
  try {
    const bytes = await response.arrayBuffer()
    const text = new TextDecoder().decode(bytes)
    return text === "" ? null : { bytes, value: JSON.parse(text) }
  } catch {
    return null
  }
}

class ParsedResponse extends Response {
  readonly #value: unknown

  constructor(bytes: ArrayBuffer, from: Response, value: unknown) {
    const headers = new Headers(from.headers)
    headers.set("Content-Length", String(bytes.byteLength))
    super(bytes, { status: from.status, statusText: from.statusText, headers })
    this.#value = value
  }

  override json(): Promise<unknown> {
    return Promise.resolve(this.#value)
  }
}

function successProblems(
  route: string,
  status: number,
  schema: z.ZodMiniType | undefined,
  value: unknown
): string[] {
  if (schema === undefined) return ["status not documented"]
  const result = z.safeParse(schema, value)
  if (result.success) return []
  const problems = issuePaths(result.error)
  if (!onlyUnknownMembers(result.error.issues)) return problems
  report(route, status, problems)
  return []
}

export const validateResponses: Middleware = {
  async onResponse({ request, response, schemaPath, options }) {
    if (options.parseAs !== "json" || request.method === "HEAD") return
    if (response.status === 204) return
    const { routes, error } = await schemas()
    const route = `${request.method} ${schemaPath}`
    const statuses = routes[schemaPath]?.[request.method.toLowerCase()]
    const schema =
      statuses !== undefined && Object.hasOwn(statuses, response.status)
        ? statuses[response.status]
        : undefined
    if (schema === null) return
    if (!response.ok) {
      const body = await readJsonCopy(response)
      if (body === null) return
      const result = z.safeParse(schema ?? error, body.value)
      if (!result.success)
        report(route, response.status, issuePaths(result.error))
      return
    }
    const body = await readJson(response)
    const problems =
      body === null
        ? ["body is not JSON"]
        : successProblems(route, response.status, schema, body.value)
    if (body !== null && problems.length === 0)
      return new ParsedResponse(body.bytes, response, body.value)
    report(route, response.status, problems)
    throw new ApiError(
      response.status,
      "unexpected_response",
      `Unexpected response from ${route}`
    )
  },
}
