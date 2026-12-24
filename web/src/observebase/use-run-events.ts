import { useEffect } from "react"
import {
  useQuery,
  useQueryClient,
  type QueryClient,
} from "@tanstack/react-query"

import { observebaseKeys } from "@/api/keys"
import { readAgain } from "@/api/read-again"
import { keepStreamOpen } from "@/live/kept-stream"
import {
  holdPageStreamForRun,
  usePageStreamFreeForRun,
} from "@/live/page-stream"

import {
  isHeldRun,
  observebaseRequestQuery,
  runPollMs,
  safetyPollMs,
  withStreamedText,
  type ObservebaseRequest,
} from "./queries"
import {
  addText,
  forgetText,
  isStreamed,
  noteAttempt,
  startText,
} from "./run-text"

const unstreamedPollMs = 1_000

type RunStream = { readers: number; close: () => void }

const streams = new Map<string, RunStream>()

function connect(runId: string, queryClient: QueryClient): () => void {
  const queryKey = observebaseKeys.request(runId)
  const readRun = () => void readAgain(queryClient, { queryKey, exact: true })
  const showText = () =>
    queryClient.setQueryData<ObservebaseRequest>(
      queryKey,
      (run) => run && withStreamedText(run)
    )
  const close = keepStreamOpen({
    path: `/runs/${encodeURIComponent(runId)}/events`,
    onLive: (live) => {
      if (!live) forgetText(runId)
    },
    onCut: readRun,
    frames: {
      ready: (data) => {
        startText(runId, data)
        readRun()
      },
      resync: (data) => {
        startText(runId, data)
        readRun()
      },
      "run.text": (data) => {
        if (addText(runId, data) === "added") showText()
        else readRun()
      },
      "run.changed": (data) => {
        noteAttempt(runId, data)
        readRun()
      },
      "run.ended": () => {
        close()
        readRun()
      },
    },
  })
  return close
}

export function useRunEvents(
  run: Pick<ObservebaseRequest, "id" | "state"> | undefined
) {
  const queryClient = useQueryClient()
  const id = run?.id ?? ""
  const pageStreamFree = usePageStreamFreeForRun(id)
  const held = run !== undefined && isHeldRun(run)
  const mayStream = pageStreamFree && held
  useQuery({
    ...observebaseRequestQuery(id),
    enabled: held,
    refetchInterval: (query) =>
      runPollMs(query, isStreamed(id) ? safetyPollMs : unstreamedPollMs),
    notifyOnChangeProps: [],
  })
  useEffect(() => {
    if (!mayStream) return
    const releasePageStream = holdPageStreamForRun(id)
    if (releasePageStream === null) return
    const stream = streams.get(id) ?? {
      readers: 0,
      close: connect(id, queryClient),
    }
    streams.set(id, stream)
    stream.readers++
    return () => {
      stream.readers--
      if (stream.readers === 0) {
        streams.delete(id)
        stream.close()
      }
      releasePageStream()
    }
  }, [id, mayStream, queryClient])
}
