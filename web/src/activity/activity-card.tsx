import { useCallback, useEffect, useId, useMemo, useRef, type Ref } from "react"

import { withoutKeys } from "@/lib/without-keys"
import type { Selections } from "@/api/keys"
import { DashboardChat, type OpenChat } from "@/chat/dashboard-chat"
import { threadLineOf } from "@/chat/thread/thread-line-element"
import { OpenThread, useThreadHome } from "@/chat/thread/open-thread"
import { OpenThreadList } from "@/chat/thread/open-thread-list"
import {
  useThreadListEndsWith,
  useThreadListOf,
} from "@/chat/thread/thread-list-store"
import { useThreadPlacement } from "@/chat/thread/thread-placement"
import { openThreadCount, useThreads } from "@/comments/thread-queries"
import { editWidth } from "@/components/dock/card-width"
import { DockHeader } from "@/components/dock/dock-header"
import { DockPanel } from "@/components/dock/dock-panel"
import { useDockFocus } from "@/components/dock/dock-focus"
import { rightPanelMin } from "@/components/dock/panel-width"
import { activityCardId, paneOpener } from "@/dashboards/pane-openers"
import { useViewZone } from "@/dashboards/view-zone"
import {
  useDashboardSearch,
  useSetDashboardSearch,
  type SidePanelTab,
} from "@/dashboards/search"
import type { EditorView } from "@/panel-editor/panel-editor"
import { fixPrompt } from "@/import/record-summary"
import { useFeedKeeper } from "@/lib/feed-place"
import { displayZone } from "@/lib/time"
import { SharePane } from "@/share/share-pane"
import { findPanel, type Dashboard } from "@/spec"
import type { SidePanelCard } from "@/dashboards/dock"
import type { TextFieldRef } from "@/message-field/text-field"

import { ActivityFeed } from "./activity-feed"
import { DashboardDiscussion } from "./dashboard-discussion"
import { ThreadInCard, useDashboardThread } from "./dashboard-thread"
import {
  dashboardPanelKind,
  useActivityStacked,
  useActivityStore,
  useCurrentChat,
} from "./activity-store"
import { EditPane, type EditGuard } from "./edit-pane"
import { SidePanelTabs } from "./side-panel-tabs"

const dashboardThreads = { kind: "dashboard" } as const
const besideConversation = { otherPanels: [rightPanelMin], rail: true }

type Props = {
  view: SidePanelCard
  hidden?: boolean
  dashboardId: string
  apiId: string
  spec: Dashboard
  version: number
  latestVersion: number
  pinned: boolean
  canEdit: boolean
  folder: { id: string; title: string; general: boolean; personal: boolean }
  canManage: boolean
  madeBy: string | null
  back: string | undefined
  timeRange: { from?: string; to?: string }
  selections: Selections | null
  composerRef: TextFieldRef
  guardRef: Ref<EditGuard>
  onSelectPanel: (panelId: string) => void
  onClose: () => void
}

export function ActivityCard({
  view: cardView,
  hidden = false,
  dashboardId,
  apiId,
  spec,
  version,
  latestVersion,
  pinned,
  canEdit,
  folder,
  canManage,
  madeBy,
  back,
  timeRange,
  selections,
  composerRef,
  guardRef,
  onSelectPanel,
  onClose,
}: Props) {
  const search = useDashboardSearch()
  const { view: viewZone } = useViewZone(spec.timezone, search.tz)
  const zone = displayZone(undefined, viewZone)
  const setSearch = useSetDashboardSearch()
  const setOpen = useActivityStore((state) => state.setOpen)
  const chatId = useCurrentChat(dashboardId, search.chat)
  const headingId = useId()
  const heading = useRef<HTMLHeadingElement>(null)
  const pane = useRef<HTMLElement>(null)

  const panelId = search.panel
  const editingId = canEdit && cardView === "edit" ? panelId : undefined
  const editing = editingId !== undefined
  const sharing = cardView === "share"
  const tab: SidePanelTab =
    cardView === "chat" || cardView === "discussion" ? cardView : "activity"
  const view: EditorView = search.edit === "json" ? "json" : "editor"
  const stacked = useActivityStacked(editing)
  const threadId =
    !hidden && (cardView === "chat" || cardView === "discussion")
      ? search.open
      : undefined
  const thread = useDashboardThread(
    threadId,
    cardView === "chat" ? chatId : undefined
  )
  const placement = useThreadPlacement(besideConversation)
  const { at } = placement
  const home = useThreadHome()
  const feedPlace = useFeedKeeper(`${tab}|${chatId}`)
  const threadInCard = at === "beside" && !thread.missing ? undefined : threadId
  useThreadListEndsWith(`${dashboardId}|${tab}|${chatId}`)
  const listShown =
    useThreadListOf(chatId) &&
    !hidden &&
    cardView === "chat" &&
    threadId === undefined
  const listInCard = listShown && at !== "beside"
  const listSource =
    chatId === undefined
      ? null
      : ({ kind: "chat", chatId, opensIn: dashboardThreads } as const)
  const openThreads = openThreadCount(
    useThreads(`dashboard:${dashboardId}`).threads
  )

  const openerOfPane = useCallback(
    () => paneOpener(sharing ? "share" : "activity"),
    [sharing]
  )
  const { close } = useDockFocus({
    pane,
    heading,
    opener: openerOfPane,
    onClose,
    closeOnEscape: !editing,
    active: !hidden,
    modeKey: `${panelId}|${editing}|${sharing}|${tab}|${threadInCard}|${listInCard}`,
  })

  const leftThread = useRef<string | undefined>(undefined)
  useEffect(() => {
    if (threadInCard !== undefined) {
      leftThread.current = threadInCard
      return
    }
    const left = leftThread.current
    leftThread.current = undefined
    if (left !== undefined && threadId === undefined) {
      threadLineOf(left)?.focus()
    }
  }, [threadInCard, threadId])

  const closeThread = useCallback(
    () => setSearch((state) => withoutKeys(state, ["open"])),
    [setSearch]
  )

  const backToConversation = {
    label: tab === "chat" ? "Back to chat" : "Back to discussion",
    onBack: closeThread,
  }

  const onScopeChange = useCallback(
    (next: string | null) =>
      setSearch(
        (state) =>
          next === null
            ? withoutKeys(state, ["panel", "edit"])
            : { ...withoutKeys(state, ["edit"]), panel: next },
        { replace: true }
      ),
    [setSearch]
  )

  const chatPanelId = tab === "chat" ? panelId : undefined
  const chatPanelTitle =
    chatPanelId === undefined
      ? undefined
      : findPanel(spec, chatPanelId)?.panel.title
  const chatPanel = useMemo(
    () =>
      chatPanelId === undefined || chatPanelTitle === undefined
        ? null
        : {
            id: chatPanelId,
            title: chatPanelTitle,
            onRemove: () => onScopeChange(null),
          },
    [chatPanelId, chatPanelTitle, onScopeChange]
  )

  const onBack = useCallback(() => {
    setOpen(true)
    setSearch((state) => withoutKeys(state, ["edit", "panel"]))
  }, [setOpen, setSearch])

  const onViewChange = useCallback(
    (next: EditorView) =>
      setSearch(
        (state) => ({ ...state, edit: next === "json" ? "json" : "query" }),
        { replace: true }
      ),
    [setSearch]
  )

  const onSaved = useCallback(() => {
    setOpen(true)
    setSearch((state) => withoutKeys(state, ["panel", "edit", "version"]))
  }, [setOpen, setSearch])

  const onTabChange = useCallback(
    (next: SidePanelTab) => {
      setOpen(true)
      setSearch((state) => ({ ...state, tab: next }), { replace: true })
    },
    [setOpen, setSearch]
  )

  const setDraft = useActivityStore((state) => state.setDraft)
  const setTarget = useActivityStore((state) => state.setTarget)
  const requestComposerFocus = useActivityStore(
    (state) => state.requestComposerFocus
  )
  const askToFix = useCallback(
    (fixPanelId: string, title: string) => {
      setDraft(dashboardId, fixPrompt(title, fixPanelId))
      setTarget(dashboardId, fixPanelId)
      setOpen(true)
      setSearch((state) => ({
        ...withoutKeys(state, ["panel", "edit"]),
        tab: "discussion",
      }))
      requestComposerFocus()
    },
    [setDraft, setTarget, dashboardId, setOpen, setSearch, requestComposerFocus]
  )

  const onOpenChat = useCallback<OpenChat>(
    (chat, options) =>
      setSearch((state) => ({ ...state, tab: "chat", chat }), options),
    [setSearch]
  )

  const card = (
    <DockPanel
      panelKey="activity"
      isConversation
      id={activityCardId}
      ref={pane}
      labelledBy={headingId}
      size={
        editing
          ? {
              kind: "panel-editor",
              name: "the panel editor",
              bounds: editWidth,
            }
          : { kind: dashboardPanelKind, name: "the side panel" }
      }
      stacked={
        (threadInCard !== undefined || listInCard) && at === "phone"
          ? "screen"
          : editing && stacked
            ? "sheet"
            : stacked
      }
      hidden={hidden}
    >
      {editingId !== undefined ? (
        <EditPane
          key={editingId}
          dashboardId={dashboardId}
          spec={spec}
          panelId={editingId}
          version={version}
          latestVersion={latestVersion}
          pinned={pinned}
          view={view}
          onViewChange={onViewChange}
          timeRange={timeRange}
          selections={selections}
          onBack={onBack}
          onClose={onClose}
          onSaved={onSaved}
          headingId={headingId}
          headingRef={heading}
          guardRef={guardRef}
        />
      ) : sharing ? (
        <>
          <DockHeader
            headingId={headingId}
            headingRef={heading}
            title="Share"
            onClose={close}
            closeLabel="Close panel"
          />
          <SharePane
            dashboardId={dashboardId}
            spec={spec}
            search={search}
            folder={folder}
            canManage={canManage}
          />
        </>
      ) : threadInCard !== undefined ? (
        <ThreadInCard
          thread={thread}
          home={home}
          back={backToConversation}
          headingId={headingId}
          headingRef={heading}
        />
      ) : listInCard && listSource !== null ? (
        <OpenThreadList
          source={listSource}
          look={{ at: "card", headingId, headingRef: heading }}
          backLabel="Back to chat"
        />
      ) : (
        <SidePanelTabs
          headingId={headingId}
          headingRef={heading}
          tab={tab}
          openThreads={openThreads}
          onTabChange={onTabChange}
          onClose={close}
        >
          {tab === "chat" ? (
            <DashboardChat
              dashboardId={apiId}
              dashboardTitle={spec.title}
              hidden={hidden}
              chatId={chatId}
              onOpenChat={onOpenChat}
              panel={chatPanel}
              openThreadId={threadId}
              place={feedPlace}
            />
          ) : tab === "discussion" ? (
            <DashboardDiscussion
              dashboardId={dashboardId}
              apiId={apiId}
              title={spec.title}
              pinned={pinned}
              madeBy={madeBy}
              panelId={panelId ?? null}
              onScopeChange={onScopeChange}
              onSelectPanel={onSelectPanel}
              composerRef={composerRef}
              focusedThreadId={search.thread}
              openThread={{
                id: threadId,
                onOpen: (open) =>
                  setSearch((state) => ({ ...state, tab: "discussion", open })),
              }}
              place={feedPlace}
              zone={zone}
            />
          ) : (
            <ActivityFeed
              dashboardId={dashboardId}
              pinned={pinned}
              layoutEditing={false}
              scopePanelId={panelId ?? null}
              onScopeChange={onScopeChange}
              onSelectPanel={onSelectPanel}
              onOpenDiscussion={() => onTabChange("discussion")}
              onAskToFix={askToFix}
              back={back}
            />
          )}
        </SidePanelTabs>
      )}
    </DockPanel>
  )

  return (
    <>
      {card}
      {listShown && !listInCard && listSource !== null ? (
        <OpenThreadList
          source={listSource}
          look={{ at: "beside", foldsSidebar: placement.foldsSidebar }}
          backLabel="Back to chat"
        />
      ) : null}
      {threadId === undefined || thread.chatId === undefined ? null : (
        <OpenThread
          chatId={thread.chatId}
          threadId={threadId}
          place={{ kind: "chat", chatId: thread.chatId, threadId }}
          placement={placement}
          parentLabel={spec.title}
          card={{
            home,
            back: backToConversation,
            headingId,
            headingRef: heading,
          }}
          onClose={closeThread}
        />
      )}
    </>
  )
}
