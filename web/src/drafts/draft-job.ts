import { api } from "@/api/client"
import { ApiError, NetworkError, unwrap } from "@/api/errors"
import type { components } from "@/api/schema.gen"

import type { DraftPlace, KeptDraft } from "./draft-place"
import { nextLook } from "./draft-wake"

export type DraftJob = components["schemas"]["Draft"]

const failedLooks = 15

function noLongerThere(): DOMException {
  return new DOMException("The draft is no longer there.", "AbortError")
}

export function wasDropped(error: unknown): boolean {
  return error instanceof DOMException && error.name === "AbortError"
}

function isGone(error: unknown): boolean {
  return (
    error instanceof ApiError &&
    error.status === 404 &&
    error.code === "not_found"
  )
}

function mayPass(error: unknown): boolean {
  return (
    error instanceof NetworkError ||
    (error instanceof ApiError && error.status >= 500)
  )
}

const failedDraftStatus = 422

function hasEnded(error: unknown): boolean {
  return (
    wasDropped(error) ||
    (error instanceof ApiError && error.status === failedDraftStatus)
  )
}

function finished(job: DraftJob): boolean {
  switch (job.state) {
    case "failed":
      throw new ApiError(
        failedDraftStatus,
        job.failure?.code ?? "internal",
        job.failure?.error ?? ""
      )
    case "canceled":
      throw noLongerThere()
    default:
      return job.state === "succeeded"
  }
}

async function finishedDraft(
  id: string,
  signal: AbortSignal,
  onRead: (job: DraftJob) => void
): Promise<DraftJob> {
  let failures = 0
  for (;;) {
    signal.throwIfAborted()
    const look = nextLook(id, signal)
    try {
      const job = await api
        .GET("/drafts/{id}", { params: { path: { id } }, signal })
        .then(unwrap)
        .catch((error: unknown) => {
          if (isGone(error)) throw noLongerThere()
          failures++
          if (!mayPass(error) || failures === failedLooks) throw error
          return null
        })
      if (job !== null) {
        failures = 0
        onRead(job)
        if (finished(job)) return job
      }
      await look.comes
    } finally {
      look.stop()
    }
  }
}

export type DraftFollow = {
  job: Promise<DraftJob>
  leave: () => void
  cancel: () => void
}

function follow(
  place: DraftPlace,
  start: () => Promise<string>,
  before: KeptDraft | null,
  onRead: (job: DraftJob) => void
): DraftFollow {
  const leaving = new AbortController()
  let id: string | null = null
  let canceled = false

  function dropFromPlace() {
    if (place.read()?.id !== id) return
    if (before === null) place.forget()
    else place.keep(before)
  }

  function end(asked: string) {
    dropFromPlace()
    void api
      .DELETE("/drafts/{id}", { params: { path: { id: asked } } })
      .catch(() => undefined)
  }

  async function run() {
    id = await start()
    if (canceled) end(id)
    try {
      return await finishedDraft(id, leaving.signal, onRead)
    } catch (error) {
      if (!leaving.signal.aborted && hasEnded(error)) dropFromPlace()
      throw error
    }
  }

  return {
    job: run(),
    leave: () => leaving.abort(),
    cancel: () => {
      canceled = true
      leaving.abort()
      if (id !== null) end(id)
    },
  }
}

export function askForDraft(
  place: DraftPlace,
  over: string,
  ask: () => Promise<DraftJob>
): DraftFollow {
  const start = async () => {
    const { id } = await ask()
    place.keep({ id, over })
    return id
  }
  return follow(place, start, place.read(), () => undefined)
}

export function resumeDraft(
  place: DraftPlace,
  { id }: KeptDraft,
  onRead: (job: DraftJob) => void
): DraftFollow {
  return follow(place, () => Promise.resolve(id), null, onRead)
}
