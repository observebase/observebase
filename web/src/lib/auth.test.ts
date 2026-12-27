import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"

import { testQueryClient } from "@/test/render"

import { agreesWith, reduceSession, unknownSession } from "./session-state"

const ada = { kind: "user", id: "u1", name: "Ada", role: "admin" } as const
const signedIn = { authenticated: true, principal: ada } as const

type Auth = typeof import("./auth")

let auth: Auth
let answers: Response[]
let fetch: ReturnType<typeof vi.fn>

function answer(...responses: Response[]) {
  answers.push(...responses)
}

beforeEach(async () => {
  vi.resetModules()
  answers = []
  fetch = vi.fn(() =>
    Promise.resolve(answers.shift() ?? Response.json({}, { status: 500 }))
  )
  vi.stubGlobal("fetch", fetch)
  auth = await import("./auth")
  localStorage.clear()
})

afterEach(() => {
  vi.unstubAllGlobals()
})

describe("getSession", () => {
  it("asks the server once and remembers who is signed in", async () => {
    answer(Response.json(signedIn))
    expect(auth.signedInPrincipalId()).toBeUndefined()
    await expect(auth.getSession()).resolves.toEqual(signedIn)
    await auth.getSession()
    expect(fetch).toHaveBeenCalledOnce()
    expect(fetch).toHaveBeenCalledWith(
      "/api/v1/auth/session",
      expect.objectContaining({ credentials: "same-origin" })
    )
    expect(auth.signedInPrincipalId()).toBe("u1")
  })

  it("asks again after a failed check", async () => {
    answer(
      new Response("", { status: 502 }),
      Response.json({ authenticated: false })
    )
    await expect(auth.getSession()).rejects.toThrow("session check failed: 502")
    await expect(auth.getSession()).resolves.toEqual({ authenticated: false })
    expect(auth.sessionEnded()).toBe(false)
  })

  it("has the user's own zone and model before a page draws, and keeps them when a later read leaves them out", async () => {
    const preferences = await import("./preferences")
    const stored = {
      time_zone: "Asia/Tokyo",
      model: { model: "m1", effort: null },
    }
    answer(
      Response.json({ ...signedIn, preferences: stored }),
      Response.json(signedIn)
    )
    await expect(auth.getSession()).resolves.toEqual(signedIn)
    expect(preferences.agentZone(undefined)).toBe("Asia/Tokyo")
    expect(preferences.modelPreference()).toEqual(stored.model)
    await expect(auth.refreshSession()).resolves.toMatchObject({
      changed: false,
    })
    expect(preferences.agentZone(undefined)).toBe("Asia/Tokyo")
  })

  it("signs in nowhere when the user has no role at the root", async () => {
    answer(
      Response.json({ authenticated: true, principal: { ...ada, role: "" } })
    )
    await expect(auth.getSession()).resolves.toEqual({
      authenticated: true,
      principal: null,
    })
    expect(auth.signedInPrincipalId()).toBeUndefined()
  })

  it("keeps the Superuser mark from the root session", async () => {
    const admin = { ...ada, install_superuser: true }
    answer(Response.json({ authenticated: true, principal: admin }))
    await expect(auth.getSession()).resolves.toEqual({
      authenticated: true,
      principal: admin,
    })
  })

  it("refuses an answer of the wrong shape", async () => {
    answer(Response.json({ authenticated: "yes" }))
    await expect(auth.getSession()).rejects.toThrow("unexpected response")
  })

  it("asks again after the session is invalidated", async () => {
    answer(Response.json(signedIn), Response.json({ authenticated: false }))
    await auth.getSession()
    auth.invalidateSession()
    await auth.getSession()
    expect(auth.sessionEnded()).toBe(true)
    expect(auth.signedInPrincipalId()).toBeUndefined()
  })

  it("forgets the cached session on a 401", async () => {
    answer(Response.json(signedIn), new Response("", { status: 401 }))
    await auth.getSession()
    await expect(auth.logout()).rejects.toThrow("sign out failed: 401")
    answer(Response.json(signedIn))
    await auth.getSession()
    expect(fetch).toHaveBeenCalledTimes(3)
  })
})

describe("refreshSession", () => {
  it("reports whether the session changed", async () => {
    answer(Response.json(signedIn))
    await auth.getSession()
    answer(Response.json(signedIn))
    await expect(auth.refreshSession()).resolves.toEqual({
      session: signedIn,
      changed: false,
    })
    const demoted = {
      authenticated: true,
      principal: { ...ada, role: "viewer" },
    } as const
    answer(Response.json(demoted))
    await expect(auth.refreshSession()).resolves.toMatchObject({
      changed: true,
    })
    await expect(auth.getSession()).resolves.toEqual(demoted)
  })

  it("ignores an answer overtaken by a later check", async () => {
    answer(Response.json(signedIn), Response.json({ authenticated: false }))
    const first = auth.refreshSession()
    const second = auth.refreshSession()
    await expect(first).resolves.toMatchObject({ changed: false })
    await expect(second).resolves.toMatchObject({ changed: true })
  })
})

describe("logout and leaving", () => {
  it("signs out with a POST", async () => {
    answer(Response.json(signedIn), new Response(null, { status: 204 }))
    await auth.getSession()
    await auth.logout()
    expect(fetch).toHaveBeenLastCalledWith(
      "/api/v1/auth/logout",
      expect.objectContaining({ method: "POST" })
    )
    expect(auth.signedInPrincipalId()).toBeUndefined()
  })

  it("leaves the session locally", async () => {
    answer(Response.json(signedIn))
    await auth.getSession()
    auth.leaveSession()
    expect(auth.signedInPrincipalId()).toBeUndefined()
  })

  it("links to sign-in with the page to return to", () => {
    expect(auth.loginHref("/d/1?x=y")).toBe(
      "/api/v1/auth/login?return_to=%2Fd%2F1%3Fx%3Dy"
    )
  })
})

describe("scopedKey", () => {
  it("is null until someone is signed in, then carries their id", async () => {
    const storage = await import("./scoped-storage")
    expect(storage.scopedKey("observebase-recents")).toBeNull()
    answer(Response.json(signedIn))
    await auth.getSession()
    expect(storage.scopedKey("observebase-recents")).toBe(
      "observebase-recents:u1"
    )
  })
})

describe("catchUpWithSession", () => {
  it("reloads the router and every query only when the session changed", async () => {
    const { catchUpWithSession } = await import("./session-sync")
    const router = { invalidate: vi.fn(() => Promise.resolve()) }
    const queryClient = testQueryClient()
    const invalidate = vi.spyOn(queryClient, "invalidateQueries")
    answer(Response.json(signedIn))
    catchUpWithSession(router, queryClient)
    await vi.waitFor(() => expect(router.invalidate).toHaveBeenCalledOnce())
    expect(invalidate).toHaveBeenCalledOnce()
    answer(Response.json(signedIn))
    catchUpWithSession(router, queryClient)
    await vi.waitFor(() => expect(fetch).toHaveBeenCalledTimes(2))
    answer(new Response("", { status: 500 }))
    catchUpWithSession(router, queryClient)
    await vi.waitFor(() => expect(fetch).toHaveBeenCalledTimes(3))
    expect(router.invalidate).toHaveBeenCalledOnce()
  })

  async function whatIsLeftFor(next: object) {
    const { catchUpWithSession } = await import("./session-sync")
    const router = { invalidate: vi.fn(() => Promise.resolve()) }
    const queryClient = testQueryClient()
    answer(Response.json(signedIn), Response.json(next))
    await auth.getSession()
    queryClient.setQueryData(["observation"], "read by Ada")
    catchUpWithSession(router, queryClient)
    await vi.waitFor(() => expect(router.invalidate).toHaveBeenCalledOnce())
    return queryClient.getQueryData(["observation"])
  }

  it("drops what the last person loaded when another person is signed in", async () => {
    const dev = { ...ada, id: "u2", name: "Dev" }
    expect(
      await whatIsLeftFor({ authenticated: true, principal: dev })
    ).toBeUndefined()
  })

  it("keeps loaded data on screen when only the person's role changed", async () => {
    const viewer = { ...ada, role: "viewer" }
    expect(
      await whatIsLeftFor({ authenticated: true, principal: viewer })
    ).toBe("read by Ada")
  })
})

describe("reduceSession", () => {
  const out = { authenticated: false } as const
  const outside = { authenticated: true, principal: null } as const

  it.each([
    [
      unknownSession,
      { type: "check_started" } as const,
      { status: "checking" },
    ],
    [
      { status: "signed_out" } as const,
      { type: "check_started" } as const,
      { status: "signed_out" },
    ],
    [
      { status: "checking" } as const,
      { type: "check_failed" } as const,
      unknownSession,
    ],
    [
      { status: "ended" } as const,
      { type: "check_failed" } as const,
      { status: "ended" },
    ],
    [
      unknownSession,
      { type: "answered", session: signedIn } as const,
      { status: "signed_in", principal: ada },
    ],
    [
      { status: "signed_in", principal: ada } as const,
      { type: "answered", session: out } as const,
      { status: "ended" },
    ],
    [
      { status: "ended" } as const,
      { type: "answered", session: out } as const,
      { status: "ended" },
    ],
    [
      { status: "checking" } as const,
      { type: "answered", session: out } as const,
      { status: "signed_out" },
    ],
    [
      unknownSession,
      { type: "answered", session: outside } as const,
      { status: "outside" },
    ],
    [
      { status: "outside" } as const,
      { type: "answered", session: out } as const,
      { status: "ended" },
    ],
    [
      { status: "ended" } as const,
      { type: "left" } as const,
      { status: "signed_out" },
    ],
  ])("moves %j on %j to %j", (state, event, next) => {
    expect(reduceSession(state, event)).toEqual(next)
  })

  it("agrees only with the same user in the same role", () => {
    const state = { status: "signed_in", principal: ada } as const
    expect(agreesWith(state, signedIn)).toBe(true)
    expect(
      agreesWith(state, {
        authenticated: true,
        principal: { ...ada, id: "u2" },
      })
    ).toBe(false)
    expect(agreesWith(state, out)).toBe(false)
    expect(agreesWith({ status: "ended" }, out)).toBe(true)
    expect(agreesWith(unknownSession, signedIn)).toBe(false)
    expect(agreesWith({ status: "outside" }, outside)).toBe(true)
    expect(agreesWith(state, outside)).toBe(false)
  })
})

describe("in a workspace", () => {
  beforeEach(async () => {
    history.replaceState(null, "", "/w/payments/d/1")
    vi.resetModules()
    auth = await import("./auth")
  })

  afterEach(() => {
    history.replaceState(null, "", "/")
  })

  it("reads the signed-in user from the workspace", async () => {
    answer(Response.json(ada))
    await expect(auth.getSession()).resolves.toEqual(signedIn)
    expect(fetch).toHaveBeenCalledWith(
      "/w/payments/api/v1/me",
      expect.objectContaining({ credentials: "same-origin" })
    )
    expect(auth.signedInPrincipalId()).toBe("u1")
  })

  it("reads the user's own zone with them", async () => {
    const preferences = await import("./preferences")
    answer(
      Response.json({
        ...ada,
        preferences: { time_zone: "Asia/Tokyo", model: null },
      })
    )
    await expect(auth.getSession()).resolves.toEqual(signedIn)
    expect(preferences.agentZone(undefined)).toBe("Asia/Tokyo")
  })

  it("keeps the Superuser mark from the workspace", async () => {
    answer(Response.json({ ...ada, install_superuser: true }))
    await expect(auth.getSession()).resolves.toEqual({
      authenticated: true,
      principal: { ...ada, install_superuser: true },
    })
  })

  it("signs in and out at the root, never under the base", async () => {
    expect(auth.loginHref("/w/payments/d/1")).toBe(
      "/api/v1/auth/login?return_to=%2Fw%2Fpayments%2Fd%2F1"
    )
    answer(new Response(null, { status: 204 }))
    await auth.logout()
    expect(fetch).toHaveBeenCalledWith(
      "/api/v1/auth/logout",
      expect.objectContaining({ method: "POST" })
    )
  })

  it("is signed out when the workspace answers 401", async () => {
    answer(Response.json({ code: "unauthorized" }, { status: 401 }))
    await expect(auth.getSession()).resolves.toEqual({ authenticated: false })
  })

  it("is outside the workspace when it answers 404", async () => {
    answer(Response.json({ code: "not_found" }, { status: 404 }))
    await expect(auth.getSession()).resolves.toEqual({
      authenticated: true,
      principal: null,
    })
    expect(auth.signedInPrincipalId()).toBeUndefined()
  })

  it("fails the check on another status or shape", async () => {
    answer(new Response("", { status: 502 }))
    await expect(auth.getSession()).rejects.toThrow("session check failed: 502")
    answer(Response.json({ ...ada, role: "owner" }))
    await expect(auth.getSession()).rejects.toThrow("unexpected response")
  })

  it("keeps recents and prompt history per workspace", async () => {
    const storage = await import("./scoped-storage")
    answer(Response.json(ada))
    await auth.getSession()
    expect(storage.scopedKey("observebase-recents")).toBe(
      "observebase-recents:payments:u1"
    )
  })
})
