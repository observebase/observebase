import { Link, useRouteContext } from "@tanstack/react-router"

import { MessageToolbar } from "@/chat/message-toolbar"
import { isOwnMessage } from "@/chat/message-model"
import { tookText } from "@/chat/turn-model"
import { MessageBody, noMentions } from "@/comments/message-body"
import { versionChangesSearch } from "@/history/search"
import { markOfAuthor } from "@/lib/author"
import { privateChatText, runWords } from "@/observebase/run-words"

import {
  EntryBody,
  EntryFrame,
  EntryMeta,
  MetaState,
  RequestFailure,
  ResolvedState,
  SentToAgent,
} from "./entry-frame"
import { OwnEntry } from "./own-entry"
import { RunProposalState } from "./proposal-state"
import type { TimelineEntry } from "./timeline-model"

type Props = {
  dashboardId: string
  entry: Extract<TimelineEntry, { kind: "request" }>
  panelTitle: string | null
  onSelectPanel: (panelId: string) => void
}

function SavedVersionLink({
  dashboardId,
  version,
}: {
  dashboardId: string
  version: number
}) {
  return (
    <Link
      to="/d/$dashboardId/versions"
      params={{ dashboardId }}
      search={versionChangesSearch(version)}
      className="rounded-sm text-foreground underline-offset-3 outline-none hover:underline focus-visible:ring-2 focus-visible:ring-ring"
    >
      <ResolvedState text={`Saved as version ${version}`} />
    </Link>
  )
}

export function RequestEntry({
  dashboardId,
  entry,
  panelTitle,
  onSelectPanel,
}: Props) {
  const { principal } = useRouteContext({ from: "/_authed" })
  const { request, panelId } = entry
  const panel =
    panelId !== null && panelTitle !== null
      ? { title: panelTitle, onSelect: () => onSelectPanel(panelId) }
      : undefined
  const verb =
    panelId === null
      ? "asked the agent"
      : panel === undefined
        ? "asked the agent on a removed panel"
        : "asked the agent on"

  let state
  switch (request.status) {
    case "queued":
    case "running":
      state = <SentToAgent />
      break
    case "succeeded":
      if (request.result_version !== null) {
        state = (
          <SavedVersionLink
            dashboardId={dashboardId}
            version={request.result_version}
          />
        )
      } else if (request.result_kind === "proposal") {
        state = (
          <RunProposalState dashboardId={dashboardId} requestId={request.id} />
        )
      } else {
        state = <MetaState>Finished, nothing changed</MetaState>
      }
      break
    case "failed":
      state = <RequestFailure error={request.error} />
      break
  }

  const took = tookText(request.started_at, request.finished_at)
  const progress = (
    <EntryMeta>
      {state}
      {took !== undefined ? <MetaState>Took {took}</MetaState> : null}
    </EntryMeta>
  )
  const body = (
    <EntryBody className="whitespace-normal">
      <MessageBody
        body={runWords(request) ?? privateChatText}
        mentions={noMentions}
        markdown
        showsAddresses={request.origin === "mcp"}
      />
    </EntryBody>
  )
  const requester = { ...request.requested_by, run_id: null, agent: null }

  if (request.origin !== "mcp" && isOwnMessage(requester, principal.id)) {
    return (
      <OwnEntry
        verb={verb}
        panel={panel}
        at={request.created_at}
        after={progress}
      >
        {body}
        <MessageToolbar at={request.created_at} over="bubble" />
      </OwnEntry>
    )
  }
  return (
    <EntryFrame
      avatar={markOfAuthor(request.requested_by)}
      who={request.requested_by.name}
      verb={verb}
      panel={panel}
      at={request.created_at}
    >
      {body}
      {progress}
    </EntryFrame>
  )
}
