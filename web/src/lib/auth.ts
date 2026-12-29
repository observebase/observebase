import * as z from "zod/mini"

import { adoptPreferences, settledChanges } from "./preferences"
import type { PrincipalRole } from "./roles"
import { apiBase, base } from "./workspace-base"
import {
  agreesWith,
  reduceSession,
  unknownSession,
  type SessionEvent,
} from "./session-state"

export type Principal = {
  kind: "user" | "service_account"
  id: string
  email?: string
  name: string
  role: PrincipalRole
  install_superuser?: boolean
  manages_install?: boolean
}

export type SignInOptions = {
  ssoLabel?: string
  ssoOnly?: boolean
  signInOff?: boolean
}

export type Session =
  | ({ authenticated: false } & SignInOptions)
  | { authenticated: true; principal: Principal | null }

const roleSchema = z.enum([
  "superuser",
  "admin",
  "editor",
  "commenter",
  "viewer",
  "auditor",
])

const principalFields = {
  kind: z.enum(["user", "service_account"]),
  id: z.string(),
  email: z.exactOptional(z.string()),
  name: z.string(),
  install_superuser: z.exactOptional(z.boolean()),
  manages_install: z.exactOptional(z.boolean()),
}

const preferencesFields = {
  preferences: z.exactOptional(
    z.object({
      time_zone: z.nullable(z.string()),
      model: z.nullable(
        z.object({ model: z.string(), effort: z.nullable(z.string()) })
      ),
    })
  ),
}

const meSchema = z.object({
  ...principalFields,
  ...preferencesFields,
  role: roleSchema,
})

const sessionSchema = z.union([
  z.object({
    authenticated: z.literal(false),
    sso_label: z.exactOptional(z.string()),
    sso_only: z.exactOptional(z.boolean()),
    sign_in_off: z.exactOptional(z.boolean()),
  }),
  z.object({
    authenticated: z.literal(true),
    principal: z.object({
      ...principalFields,
      role: z.union([roleSchema, z.literal("")]),
    }),
    ...preferencesFields,
  }),
])

const notSignedIn = { authenticated: false } as const satisfies Session

const refusalSchema = z.object({ code: z.string() })

let cachedSession: Promise<Session> | undefined
let generation = 0
let state = unknownSession

const watchers = new Set<() => void>()

function move(event: SessionEvent) {
  state = reduceSession(state, event)
  for (const watcher of watchers) watcher()
}

export function watchSession(watcher: () => void): () => void {
  watchers.add(watcher)
  return () => {
    watchers.delete(watcher)
  }
}

export function signedInPrincipalId(): string | undefined {
  return state.status === "signed_in" ? state.principal.id : undefined
}

export function sessionEnded(): boolean {
  return state.status === "ended"
}

export async function signInOptions(
  session: Session & { authenticated: false }
): Promise<SignInOptions> {
  if (base === "") return session
  const root: Session = await fetchRootSession().catch(() => notSignedIn)
  return root.authenticated ? {} : root
}

export function getSession(): Promise<Session> {
  if (cachedSession) return cachedSession
  const current = ++generation
  move({ type: "check_started" })
  const pending: Promise<Session> = fetchSession().then(
    (session) => {
      if (generation === current) move({ type: "answered", session })
      return session
    },
    (error: unknown) => {
      if (cachedSession === pending) cachedSession = undefined
      move({ type: "check_failed" })
      throw error
    }
  )
  cachedSession = pending
  return pending
}

export async function refreshSession(): Promise<{
  session: Session
  changed: boolean
}> {
  const current = ++generation
  const session = await fetchSession()
  if (generation !== current) return { session, changed: false }
  const changed = !agreesWith(state, session)
  move({ type: "answered", session })
  cachedSession = Promise.resolve(session)
  return { session, changed }
}

export function invalidateSession(): void {
  generation++
  cachedSession = undefined
}

export function leaveSession(): void {
  move({ type: "left" })
  invalidateSession()
}

async function apiFetch(input: string, init?: RequestInit): Promise<Response> {
  const response = await fetch(input, { credentials: "same-origin", ...init })
  if (response.status === 401) invalidateSession()
  return response
}

function fetchSession(): Promise<Session> {
  return base === "" ? fetchRootSession() : fetchWorkspaceSession()
}

function sessionCheckFailed(response: Response): Error {
  return new Error(`session check failed: ${response.status}`)
}

function unexpectedSession(): Error {
  return new Error("session check failed: unexpected response")
}

async function fetchRootSession(): Promise<Session> {
  const settled = settledChanges()
  const response = await apiFetch("/api/v1/auth/session", {
    headers: { Accept: "application/json" },
  })
  if (!response.ok) throw sessionCheckFailed(response)
  const parsed = z.safeParse(sessionSchema, await response.json())
  if (!parsed.success) throw unexpectedSession()
  if (!parsed.data.authenticated) {
    const {
      sso_label: ssoLabel,
      sso_only: ssoOnly,
      sign_in_off: signInOff,
    } = parsed.data
    return {
      ...notSignedIn,
      ...(ssoLabel === undefined ? {} : { ssoLabel }),
      ...(ssoOnly ? { ssoOnly } : {}),
      ...(signInOff ? { signInOff } : {}),
    }
  }
  adoptPreferences(parsed.data.preferences, settled)
  const { role, ...rest } = parsed.data.principal
  return {
    authenticated: true,
    principal: role === "" ? null : { ...rest, role },
  }
}

async function fetchWorkspaceSession(): Promise<Session> {
  const settled = settledChanges()
  const response = await fetch(`${apiBase}/me`, {
    credentials: "same-origin",
    headers: { Accept: "application/json" },
  })
  if (response.status === 401) return notSignedIn
  if (response.status === 404) return { authenticated: true, principal: null }
  if (!response.ok) throw sessionCheckFailed(response)
  const parsed = z.safeParse(meSchema, await response.json())
  if (!parsed.success) throw unexpectedSession()
  const { preferences, ...principal } = parsed.data
  adoptPreferences(preferences, settled)
  return { authenticated: true, principal }
}

export async function logout(): Promise<void> {
  const response = await apiFetch("/api/v1/auth/logout", { method: "POST" })
  if (!response.ok) throw new Error(`sign out failed: ${response.status}`)
  move({ type: "left" })
}

export async function signInWithLink(using: {
  token: string
  email?: string
  name?: string
}): Promise<string | null> {
  try {
    const response = await fetch("/api/v1/auth/link", {
      method: "POST",
      credentials: "same-origin",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(using),
    })
    if (!response.ok) {
      const refusal = z.safeParse(refusalSchema, await response.json())
      return refusal.success ? refusal.data.code : "session_unavailable"
    }
    invalidateSession()
    return null
  } catch {
    return "session_unavailable"
  }
}

export function loginHref(returnTo: string): string {
  return `/api/v1/auth/login?return_to=${encodeURIComponent(returnTo)}`
}

export function ssoHref(returnTo: string): string {
  return `/api/v1/auth/sso/login?return_to=${encodeURIComponent(returnTo)}`
}
