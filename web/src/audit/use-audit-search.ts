import { useMemo, useRef, useState } from "react"
import { useQueryClient } from "@tanstack/react-query"

import type { AuditWindowKey } from "@/api/keys"

import { auditEventsQuery } from "./queries"
import {
  appliedKey,
  appliedOf,
  frameOf,
  needsCheck,
  syncFrame,
  type Frame,
} from "./frame"
import { AuditQueryError, rejectionOf } from "./query-problem"
import { auditWindow, type AuditView } from "./search"
import { withLiveEvent, type AuditEvent } from "./stream"

type Rejection = { q: string; key: string; error: AuditQueryError }

function stamp(): number {
  return Date.now()
}

export function useAuditSearch({
  view,
  onView,
  onApplied,
}: {
  view: AuditView
  onView: (next: AuditView) => void
  onApplied: () => void
}) {
  const urlKey = appliedKey(appliedOf(view))
  const [frame, setFrame] = useState<Frame>(() =>
    frameOf(appliedOf(view), urlKey, stamp())
  )
  if (frame.seen !== urlKey) {
    setFrame((current) => syncFrame(current, view, stamp()))
  }
  const { applied, anchor } = frame
  const shownView: AuditView = {
    ...applied,
    event: view.event,
    page: view.page,
    size: view.size,
  }
  const queryClient = useQueryClient()
  const [rejection, setRejection] = useState<Rejection | null>(null)
  const [draft, setDraft] = useState({ applied: applied.q, text: applied.q })
  if (draft.applied !== applied.q) {
    setDraft({ applied: applied.q, text: applied.q })
  }

  const refresh = () =>
    setFrame((current) => frameOf(current.applied, current.seen, stamp()))

  function apply(next: AuditView, at: number) {
    onApplied()
    setFrame((current) => frameOf(appliedOf(next), current.seen, at))
    onView({ ...next, page: 1 })
  }

  const resolved = useMemo(
    () => auditWindow(applied.from, applied.to, anchor),
    [applied.from, applied.to, anchor]
  )
  const window: AuditWindowKey | null =
    resolved.problem === undefined
      ? { q: applied.q, since: resolved.since, until: resolved.until }
      : null

  const latestCheck = useRef(0)

  function search(next: AuditView) {
    latestCheck.current += 1
    setRejection(null)
    if (needsCheck(applied, next) && resolved.problem === undefined) {
      void check(next, latestCheck.current)
      setDraft({ applied: applied.q, text: next.q })
      return
    }
    apply(next, stamp())
  }

  async function check(next: AuditView, ticket: number) {
    const anchor = stamp()
    const range = auditWindow(next.from, next.to, anchor)
    if (range.problem !== undefined) {
      apply(next, anchor)
      return
    }
    const outcome = await queryClient
      .query(
        auditEventsQuery(
          { q: next.q, since: range.since, until: range.until },
          1,
          next.size
        )
      )
      .then(() => null)
      .catch((error: unknown) => error)
    if (ticket !== latestCheck.current) return
    if (outcome instanceof AuditQueryError) {
      setRejection({
        q: next.q,
        key: appliedKey(applied),
        error: outcome,
      })
      return
    }
    apply(next, anchor)
  }

  function run(raw: string) {
    const q = raw.trimEnd()
    setDraft({ applied: applied.q, text: q })
    search({ ...shownView, q, event: null })
  }

  function addLiveEvent(event: AuditEvent, loadedIds: ReadonlySet<string>) {
    const now = stamp()
    setFrame((current) => ({
      ...current,
      ...withLiveEvent(current, event, loadedIds, now),
    }))
  }

  const rejected =
    rejection !== null &&
    rejection.key === appliedKey(applied) &&
    rejection.q === draft.text
      ? rejectionOf(rejection.error, rejection.q)
      : null

  return {
    applied,
    shownView,
    window,
    rangeProblem: resolved.problem,
    liveRows: frame.live,
    addLiveEvent,
    refresh,
    search,
    run,
    draft: draft.text,
    setDraft: (text: string) => setDraft({ applied: applied.q, text }),
    rejected,
  }
}
