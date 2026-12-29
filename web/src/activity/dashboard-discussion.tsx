import { useRouteContext } from "@tanstack/react-router"
import { useEffect, type Ref } from "react"

import { RequestCommentAccess } from "@/access/request-comment-access"
import { EntryAction } from "@/activity/entry-frame"
import { useSetThreadStatus } from "@/comments/thread-queries"
import { threadStatusChange } from "@/comments/thread-status"
import { RoleNote } from "@/components/role-note"
import {
  composerMode,
  readerNote,
  useLatestEditNote,
  useLatestFolderTitle,
  useLatestPermissions,
  useLatestProvisioned,
} from "@/dashboards/permissions"
import { deliveryGate } from "@/conversation/delivery"
import { DiscussionFeed } from "@/discussion/discussion"
import type { FeedKeeper } from "@/lib/feed-place"
import { actorText } from "@/lib/author"
import { useAgentInfo, useMyRequests } from "@/observebase/queries"
import { isActive, useRevisions } from "@/revisions/queries"
import type { TextField } from "@/message-field/text-field"

import {
  useActivityStore,
  useComposerFocusWanted,
  useDraft,
  useStoredTarget,
} from "./activity-store"
import { clientNameFrom } from "./client-name"
import { ExternalAgentNote } from "./external-agent-note"
import { useLatestPanelRefs } from "./panel-refs"

type Props = {
  dashboardId: string
  apiId: string
  title: string
  pinned: boolean
  madeBy: string | null
  panelId: string | null
  onScopeChange: (panelId: string | null) => void
  onSelectPanel: (panelId: string) => void
  composerRef: Ref<TextField | null>
  focusedThreadId: string | undefined
  openThread: {
    id: string | undefined
    onOpen: (threadId: string) => void
  }
  place?: FeedKeeper | undefined
  zone: string | undefined
}

export function DashboardDiscussion({
  dashboardId,
  apiId,
  title,
  pinned,
  madeBy,
  panelId,
  onScopeChange,
  onSelectPanel,
  composerRef,
  focusedThreadId,
  openThread,
  place,
  zone,
}: Props) {
  const { principal } = useRouteContext({ from: "/_authed" })
  const agent = useAgentInfo()
  const panels = useLatestPanelRefs(dashboardId)
  const revisions = useRevisions(dashboardId)
  const investigations = useMyRequests({
    dashboardId,
    states: ["queued", "running", "canceling"],
  }).requests.filter((request) => request.kind === "investigate")
  const runningRequestId =
    (revisions.data ?? []).find(
      (request) =>
        isActive(request.status) && request.requested_by.id === principal.id
    )?.id ?? investigations.find((request) => isActive(request.status))?.id

  const permissions = useLatestPermissions(dashboardId)
  const folderTitle = useLatestFolderTitle(dashboardId)
  const provisioned = useLatestProvisioned(dashboardId)
  const mode = composerMode(permissions, provisioned)
  const note = readerNote(mode, folderTitle ?? "this folder")
  const editNote = useLatestEditNote(dashboardId)
  const gate = {
    canComment: permissions.comment,
    agentAvailable: agent.data?.available,
    pinned,
    layoutEditing: false,
  }
  const noModel =
    deliveryGate(gate, { to: "agent", visibleTo: "everyone" }).kind ===
    "no-model"

  const target = `dashboard:${dashboardId}`
  const setStatus = useSetThreadStatus(target)

  const draft = useDraft(dashboardId)
  const storedTarget = useStoredTarget(dashboardId)
  const setDraft = useActivityStore((state) => state.setDraft)
  const setTarget = useActivityStore((state) => state.setTarget)
  const focusWanted = useComposerFocusWanted()
  const composerFocused = useActivityStore((state) => state.composerFocused)

  useEffect(() => {
    if (
      panels !== undefined &&
      storedTarget !== null &&
      !panels.some((panel) => panel.id === storedTarget)
    ) {
      setTarget(dashboardId, null)
    }
  }, [panels, storedTarget, setTarget, dashboardId])

  return (
    <DiscussionFeed
      target={target}
      emptyText="No messages yet"
      focusedThreadId={focusedThreadId}
      openThreadId={openThread.id}
      place={place}
      onOpenThread={openThread.onOpen}
      zone={zone}
      composerRef={composerRef}
      focus={{ wanted: focusWanted, onFocused: composerFocused }}
      draft={{
        value: draft,
        onChange: (text) => setDraft(dashboardId, text),
      }}
      gate={{ pinned, layoutEditing: false }}
      runningRequestId={runningRequestId}
      blocks={{
        items: panels ?? [],
        noneLabel: "On the whole dashboard",
        anchor: panelId ?? storedTarget,
        onAnchorChange: (next) => {
          setTarget(dashboardId, next)
          onScopeChange(null)
        },
        onShow: onSelectPanel,
      }}
      notice={
        mode === "full" ? (
          <>
            {editNote === null ? null : <RoleNote>{editNote}</RoleNote>}
            {noModel && madeBy !== null ? (
              <ExternalAgentNote
                dashboardId={apiId}
                title={title}
                clientName={clientNameFrom(madeBy)}
              />
            ) : null}
          </>
        ) : (
          <RoleNote>{note}</RoleNote>
        )
      }
      readOnlyAction={
        <RequestCommentAccess object={{ kind: "dashboard", id: apiId }} />
      }
      messageActions={(message, { reply, thread }) => {
        const status =
          !message.is_root || thread === undefined
            ? null
            : threadStatusChange(thread)
        if (reply === null && status === null) return undefined
        return (
          <>
            {reply === null ? null : (
              <EntryAction
                icon={null}
                aria-label={`Reply to ${actorText(message.actor)}`}
                onClick={reply}
              >
                Reply
              </EntryAction>
            )}
            {status === null || thread === undefined ? null : (
              <EntryAction
                icon={null}
                aria-disabled={setStatus.isPending || undefined}
                aria-busy={setStatus.isPending || undefined}
                onClick={() => {
                  if (!setStatus.isPending) {
                    setStatus.mutate({ threadId: thread.id, status })
                  }
                }}
              >
                {status === "open" ? "Reopen" : "Resolve"}
              </EntryAction>
            )}
          </>
        )
      }}
    />
  )
}
