import createClient, { type Middleware } from "openapi-fetch"

import { invalidateSession } from "@/lib/auth"
import { isRecord } from "@/lib/parse"
import { apiBaseOf, base } from "@/lib/workspace-base"
import { NetworkError } from "./errors"
import type { paths } from "./schema.gen"
import { validateResponses } from "./validate"

let onUnauthorized: () => void = () => {}

export function setUnauthorizedHandler(handler: () => void) {
  onUnauthorized = handler
}

let onRoleRefused: () => void = () => {}

export function setRoleRefusedHandler(handler: () => void) {
  onRoleRefused = handler
}

async function isRoleRefusal(response: Response): Promise<boolean> {
  if (response.status !== 403) return false
  const body: unknown = await response
    .clone()
    .json()
    .catch(() => null)
  return isRecord(body) && body.code === "forbidden_role"
}

const unauthorized: Middleware = {
  async onResponse({ response }) {
    if (response.status === 401) {
      invalidateSession()
      onUnauthorized()
    }
    if (await isRoleRefusal(response)) onRoleRefused()
    return response
  },
}

async function fetchOrThrowNetworkError(
  request: Request,
  init?: RequestInit
): Promise<Response> {
  try {
    return await globalThis.fetch(request, init)
  } catch (cause) {
    if (cause instanceof TypeError) {
      throw new NetworkError(cause.message, { cause })
    }
    throw cause
  }
}

export function apiFor(workspaceBase: string) {
  const client = createClient<paths>({
    fetch: fetchOrThrowNetworkError,
    baseUrl: apiBaseOf(workspaceBase),
    credentials: "same-origin",
    headers: { Accept: "application/json" },
  })
  client.use(validateResponses)
  client.use(unauthorized)
  return client
}

export const api = apiFor(base)

export const installApi = apiFor("")
