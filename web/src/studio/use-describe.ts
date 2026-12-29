import { useEffect, useEffectEvent, useRef, useState } from "react"

import { ApiError, problemText } from "@/api/errors"
import {
  askForDraft,
  resumeDraft,
  wasDropped,
  type DraftFollow,
  type DraftJob,
} from "@/drafts/draft-job"
import { draftPlace } from "@/drafts/draft-place"
import { agentZone } from "@/lib/preferences"

import {
  describeProblems,
  redraftText,
  redraftTruncatedText,
  requestProblem,
  versionConflictCode,
} from "./describe-state"
import {
  askForAgent,
  customAgentProblems,
  useStartCustomAgentChange,
  type ExistingCustomAgent,
  type CustomAgentDraft,
} from "./queries"

type DescribeTurn = {
  request: string
  draft: CustomAgentDraft
  at?: string
  backtest?: Pick<CustomAgentDraft, "window_seconds" | "backtests">
}

type ChangeTarget = { agentId: string; baseVersion: number }

export type Existing = { request: string; agents: ExistingCustomAgent[] }

export type DescribeSession = {
  turns: readonly DescribeTurn[]
  latest: CustomAgentDraft | null
  existing: Existing | null
  pending: boolean
  starting: boolean
  restoring: boolean
  resumed: string | null
  problem: string | null
  notice: string | null
  stale: boolean
  staleRequests: readonly string[] | null
  ask: (request: string) => Promise<boolean>
  start: () => Promise<boolean>
  buildNew: () => Promise<boolean>
  cancel: () => void
  discard: () => void
  saved: () => void
  markStale: () => void
  replaceLatest: (draft: CustomAgentDraft) => void
  redraft: (target: ChangeTarget, extra?: string) => Promise<Outcome>
}

export type Outcome = "drafted" | "stale" | "failed"

type Send = {
  request: string
  stale: readonly string[]
  previous: CustomAgentDraft | null
  target?: ChangeTarget | undefined
  buildNew?: boolean
  replace?: boolean
}

export type CarriedSession = {
  turns: readonly DescribeTurn[]
  staleRequests: readonly string[] | null
  edited: CustomAgentDraft | null
  text: string
}

function withBacktests(
  draft: CustomAgentDraft,
  result: {
    window_seconds: number
    backtests: NonNullable<CustomAgentDraft["backtests"]>
  }
): CustomAgentDraft {
  return draft.change === undefined
    ? draft
    : {
        ...draft,
        window_seconds: result.window_seconds,
        backtests: result.backtests,
      }
}

type Follow = {
  draft: DraftFollow
  onDrafted: (job: DraftJob) => void
  onStale: () => void
}

export function useDescribe({
  target,
  carried,
  resumes = true,
}: {
  target?: ChangeTarget
  carried?: CarriedSession | undefined
  resumes?: boolean
} = {}): DescribeSession {
  const starting = useStartCustomAgentChange()
  const place = draftPlace(
    target === undefined ? "agent" : `agent-${target.agentId}`,
    () => localStorage
  )
  const following = useRef<DraftFollow | null>(null)
  const [pending, setPending] = useState(false)
  const [restoring, setRestoring] = useState(
    () => resumes && place.read() !== null
  )
  const [resumed, setResumed] = useState<string | null>(null)
  const [turns, setTurns] = useState<readonly DescribeTurn[]>(
    carried?.turns ?? []
  )
  const [existing, setExisting] = useState<Existing | null>(null)
  const [problem, setProblem] = useState<string | null>(null)
  const [notice, setNotice] = useState<string | null>(null)
  const [staleRequests, setStaleRequests] = useState<readonly string[] | null>(
    () => carried?.staleRequests ?? null
  )
  const [edited, setEdited] = useState<CustomAgentDraft | null>(
    carried?.edited ?? null
  )
  const latest = edited ?? turns.at(-1)?.draft ?? null
  const requests = turns.map((turn) => turn.request)

  async function send({
    request,
    stale,
    previous,
    target: sentTarget,
    buildNew = false,
    replace = false,
  }: Send): Promise<Outcome> {
    const invalid = requestProblem(request)
    if (invalid !== null) {
      setProblem(invalid)
      return "failed"
    }
    const draft = askForDraft(place, "", () =>
      askForAgent({
        request: request.trim(),
        time_zone: agentZone(undefined),
        ...(previous === null ? {} : { previous }),
        ...(previous === null && sentTarget !== undefined
          ? {
              agent_id: sentTarget.agentId,
              base_version: sentTarget.baseVersion,
            }
          : {}),
        ...(buildNew ? { build_new: true } : {}),
      })
    )
    setPending(true)
    setResumed(null)
    return follow({
      draft,
      onDrafted: (job) => show(job, replace),
      onStale: () => setStaleRequests(stale),
    })
  }

  async function follow({
    draft,
    onDrafted,
    onStale,
  }: Follow): Promise<Outcome> {
    following.current = draft
    setProblem(null)
    try {
      const job = await draft.job
      if (following.current !== draft) return "failed"
      setResumed(null)
      onDrafted(job)
      return "drafted"
    } catch (error) {
      if (following.current !== draft || wasDropped(error)) return "failed"
      if (error instanceof ApiError && error.code === versionConflictCode) {
        onStale()
        return "stale"
      }
      setProblem(problemText(error, describeProblems))
      return "failed"
    } finally {
      if (following.current === draft) {
        following.current = null
        setPending(false)
        setRestoring(false)
      }
    }
  }

  const resume = useEffectEvent(() => {
    const kept = resumes ? place.read() : null
    if (kept === null) return
    let request: string | null = null
    const draft = resumeDraft(place, kept, (job) => {
      if (request !== null) return
      request = job.request
      if (latest === null) setEdited(job.previous ?? null)
      if (job.finished_at !== null) return
      setResumed(job.request)
      setRestoring(false)
      setPending(true)
    })
    const markStale = () => setStaleRequests([...requests, request ?? ""])
    void follow({
      draft,
      onStale: markStale,
      onDrafted: (job) => {
        const made = job.agent?.draft
        if (made && made.run_id === latest?.run_id) return
        show(job, false)
        if (made?.change?.base_version !== target?.baseVersion) markStale()
      },
    })
  })

  useEffect(() => {
    resume()
    return () => {
      following.current?.leave()
      following.current = null
    }
  }, [])

  function cancel() {
    following.current?.cancel()
    following.current = null
    setPending(false)
    setRestoring(false)
    setResumed(null)
  }

  function show(
    { request, agent: result, finished_at }: DraftJob,
    replace: boolean
  ) {
    if (result === undefined) throw new Error("The draft holds no agent.")
    if (result.draft === null) {
      setExisting({ request, agents: result.existing })
      return
    }
    const made = withBacktests(result.draft, result)
    const turn = {
      request,
      draft: made,
      at: finished_at ?? new Date().toISOString(),
      backtest: {
        window_seconds: result.window_seconds,
        backtests: result.backtests,
      },
    }
    setExisting(null)
    setStaleRequests(null)
    setEdited(null)
    setTurns((current) => (replace ? [turn] : [...current, turn]))
  }

  return {
    turns,
    latest,
    existing,
    pending: pending || starting.isPending,
    starting: starting.isPending,
    restoring,
    resumed,
    problem,
    notice,
    stale: staleRequests !== null,
    staleRequests,
    ask: async (request) => {
      setNotice(null)
      const outcome = await send({
        request,
        stale: [...(staleRequests ?? requests), request],
        previous: latest,
        target,
      })
      return outcome !== "failed"
    },
    start: async () => {
      if (target === undefined) return false
      try {
        const result = await starting.mutateAsync(target.agentId)
        if (result.draft === null) return false
        setNotice(null)
        setProblem(null)
        setEdited(withBacktests(result.draft, result))
        return true
      } catch (error) {
        setProblem(problemText(error, customAgentProblems))
        return false
      }
    },
    buildNew: async () =>
      existing !== null &&
      (await send({
        request: existing.request,
        stale: [...requests, existing.request],
        previous: latest,
        target,
        buildNew: true,
      })) !== "failed",
    cancel,
    saved: place.forget,
    discard: () => {
      cancel()
      place.forget()
      setTurns([])
      setEdited(null)
      setExisting(null)
      setProblem(null)
      setStaleRequests(null)
      setNotice(null)
    },
    markStale: () => setStaleRequests(requests),
    replaceLatest: (made) =>
      setEdited(
        made.backtests === undefined && latest?.backtests !== undefined
          ? { ...made, backtests: latest.backtests }
          : made
      ),
    redraft: (fresh, extra) => {
      const all = [
        ...(staleRequests ?? requests),
        ...(extra === undefined ? [] : [extra]),
      ]
      const joined = redraftText(all)
      setNotice(joined.truncated ? redraftTruncatedText : null)
      return send({
        request: joined.text,
        stale: all,
        previous: null,
        target: fresh,
        replace: true,
      })
    },
  }
}
