import { useQuery } from "@tanstack/react-query"
import { useRouteContext } from "@tanstack/react-router"
import { ArrowLeftIcon } from "lucide-react"
import { useEffect, type Ref } from "react"

import { RequestCommentAccess } from "@/access/request-comment-access"
import { EntryAction } from "@/activity/entry-frame"
import { ThreadView } from "@/chat/thread/thread-view"
import { cardQuery } from "@/comments/thread-link-card"
import { useSetThreadStatus } from "@/comments/thread-queries"
import { threadStatusChange } from "@/comments/thread-status"
import { RoleNote } from "@/components/role-note"
import { Button } from "@/components/ui/button"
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
import { actorText } from "@/lib/author"
import { useAgentInfo, useMyRequests } from "@/observebase/queries"
import { isActive, useRevisions } from "@/revisions/queries"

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
  composerRef: Ref<HTMLTextAreaElement | null>
  focusedThreadId: string | undefined
  openThread: {
    id: string | undefined
    onOpen: (threadId: string) => void
    onBack: () => void
  }
  zone: string | undefined
}

function OpenThread({
  threadId,
  dashboardTitle,
  onBack,
}: {
  threadId: string
  dashboardTitle: string
  onBack: () => void
}) {
  const card = useQuery(cardQuery("thread", threadId))
  const chatId = card.data?.links.find((link) => link.kind === "chat")?.id
  return (
    <div className="flex min-h-0 flex-1 flex-col">
      <div className="flex-none px-3 pt-2">
        <Button type="button" variant="ghost" size="xs" onClick={onBack}>
          <ArrowLeftIcon aria-hidden="true" />
          Back to discussion
        </Button>
      </div>
      {chatId === undefined ? (
        card.isError ? (
          <p className="px-5 py-3 text-13 text-muted-foreground">
            This thread is not there, or you cannot see it.
          </p>
        ) : null
      ) : (
        <ThreadView
          chatId={chatId}
          threadId={threadId}
          placement="pane"
          place={{ kind: "chat", chatId, threadId }}
          parentLabel={dashboardTitle}
        />
      )}
    </div>
  )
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

  if (openThread.id !== undefined) {
    return (
      <OpenThread
        threadId={openThread.id}
        dashboardTitle={title}
        onBack={openThread.onBack}
      />
    )
  }

  return (
    <DiscussionFeed
      target={target}
      emptyText="No messages yet"
      focusedThreadId={focusedThreadId}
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
