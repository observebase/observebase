import { afterEach, describe, expect, it, vi } from "vitest"

import { ApiError } from "@/api/errors"
import { draftJob, draftJobId } from "@/test/drafts"
import { fakeApi, problem } from "@/test/signed-in"

import {
  askForDraft,
  resumeDraft,
  wasDropped,
  type DraftJob,
} from "./draft-job"
import { draftPlace } from "./draft-place"

const signedIn = vi.hoisted((): { id: string | null } => ({ id: "u1" }))

vi.mock("@/lib/scoped-storage", () => ({
  scopedKey: (base: string) =>
    signedIn.id === null ? null : `${base}:${signedIn.id}`,
}))

const read = `GET /drafts/${draftJobId}`

afterEach(() => {
  localStorage.clear()
  signedIn.id = "u1"
  vi.useRealTimers()
})

const place = () => draftPlace("agent", () => localStorage)

describe("the place of a draft", () => {
  it("keeps a draft for the person who asked, until it is forgotten", () => {
    place().keep({ id: "d1", over: "up" })
    expect(place().read()).toEqual({ id: "d1", over: "up" })
    signedIn.id = "u2"
    expect(place().read()).toBeNull()
    signedIn.id = "u1"
    place().forget()
    expect(place().read()).toBeNull()
  })

  it("holds nothing for someone who is not signed in, or where storage is blocked", () => {
    const blocked = draftPlace("agent", () => {
      throw new DOMException("blocked", "SecurityError")
    })
    blocked.keep({ id: "d1", over: "" })
    expect(blocked.read()).toBeNull()
    signedIn.id = null
    place().keep({ id: "d1", over: "" })
    expect(place().read()).toBeNull()
    expect(localStorage).toHaveLength(0)
  })
})

describe("following a draft", () => {
  const kept = { id: draftJobId, over: "" }

  it("looks again by itself and past a server that is restarting", async () => {
    vi.useFakeTimers()
    const answers = [
      Response.json(draftJob({ state: "running" })),
      problem(503, "shutting_down", "The server is shutting down."),
      Response.json(draftJob({ state: "succeeded" })),
    ]
    const api = fakeApi({ [read]: () => answers.shift() })
    const seen: string[] = []
    const { job } = resumeDraft(place(), kept, (at) => seen.push(at.state))
    await vi.advanceTimersByTimeAsync(9_000)
    expect((await job).state).toBe("succeeded")
    expect(seen).toEqual(["running", "succeeded"])
    expect(api.requests).toHaveLength(3)
  })

  it("gives up on a server that stays down, and keeps the draft for the next visit", async () => {
    vi.useFakeTimers()
    place().keep(kept)
    fakeApi({ [read]: problem(500, "internal", "Down") })
    const failed = resumeDraft(place(), kept, () => undefined).job.catch(
      (error: unknown) => error
    )
    await vi.advanceTimersByTimeAsync(60_000)
    expect(await failed).toMatchObject({ status: 500 })
    expect(place().read()).toEqual(kept)
  })

  it("goes back to the draft before when a change to it fails", async () => {
    place().keep({ id: "earlier", over: "" })
    fakeApi({
      [read]: Response.json(
        draftJob({
          state: "failed",
          failure: { code: "provider_error", error: "The provider failed." },
        })
      ),
    })
    const { job } = askForDraft(place(), "", () =>
      Promise.resolve(draftJob() as DraftJob)
    )
    await expect(job).rejects.toEqual(
      new ApiError(422, "provider_error", "The provider failed.")
    )
    expect(place().read()?.id).toBe("earlier")
  })

  it("drops a draft that was canceled elsewhere", async () => {
    place().keep(kept)
    fakeApi({ [read]: Response.json(draftJob({ state: "canceled" })) })
    const error: unknown = await resumeDraft(
      place(),
      kept,
      () => undefined
    ).job.catch((reason: unknown) => reason)
    expect(wasDropped(error)).toBe(true)
    expect(place().read()).toBeNull()
  })
})
