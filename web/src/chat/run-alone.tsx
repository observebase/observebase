import { useQuery } from "@tanstack/react-query"

import { StatusLabel, type StatusTone } from "@/components/status-label"
import { Skeleton } from "@/components/ui/skeleton"
import { useDocumentTitle } from "@/lib/document-title"
import {
  observebaseRequestQuery,
  type ObservebaseRequest,
} from "@/observebase/queries"

import { ThreadTrace } from "./thread/thread-trace"

const noChatText = "This run has no chat you can open."

function placeText(request: ObservebaseRequest): string {
  const agent = request.deleted_agent
  if (agent === null) return noChatText
  const name = agent.name === "" ? "The agent" : agent.name
  return `${name} was deleted. Its runs are listed in its observation and in Audit.`
}

const statusLabels: Record<
  ObservebaseRequest["status"],
  { word: string; tone: StatusTone }
> = {
  queued: { word: "Queued", tone: "none" },
  running: { word: "Running", tone: "running" },
  succeeded: { word: "Finished", tone: "ok" },
  failed: { word: "Failed", tone: "critical" },
}

function runTitle(request: ObservebaseRequest | undefined): string {
  return request === undefined || request.title === "" ? "Run" : request.title
}

const noCitations = () => undefined

export function RunAlone({ requestId }: { requestId: string }) {
  const request = useQuery(observebaseRequestQuery(requestId)).data
  useDocumentTitle(runTitle(request))
  if (request === undefined) {
    return (
      <div aria-busy="true" className="pt-4">
        <Skeleton className="h-24 w-full rounded-card" />
      </div>
    )
  }
  const status = statusLabels[request.status]
  return (
    <div className="mx-auto flex w-full max-w-3xl flex-col gap-2 py-4">
      <h1 className="text-lg font-semibold wrap-anywhere">
        {runTitle(request)}
      </h1>
      <p className="flex flex-wrap items-baseline gap-x-3 text-13 text-muted-foreground">
        <StatusLabel tone={status.tone}>{status.word}</StatusLabel>
        <span>{placeText(request)}</span>
      </p>
      <ThreadTrace request={request} onCite={noCitations} />
    </div>
  )
}
