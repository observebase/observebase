import { useCallback, useMemo, type Ref } from "react"

import { DashboardChat, type OpenChat } from "@/chat/dashboard-chat"
import { OpenThread } from "@/chat/thread/open-thread"
import { OpenThreadList } from "@/chat/thread/open-thread-list"
import { useViewZone } from "@/dashboards/view-zone"
import {
  useDashboardSearch,
  useSetDashboardSearch,
  type SidePanelTab,
} from "@/dashboards/search"
import { fixPrompt } from "@/import/record-summary"
import { displayZone } from "@/lib/time"
import { withoutKeys } from "@/lib/without-keys"
import type { TextFieldRef } from "@/message-field/text-field"
import { findPanel, type Dashboard } from "@/spec"

import { ActivityFeed } from "./activity-feed"
import { useActivityStore } from "./activity-store"
import { DashboardDiscussion } from "./dashboard-discussion"
import { ThreadInCard } from "./dashboard-thread"
import { SidePanelTabs } from "./side-panel-tabs"
import type { CardConversation } from "./use-card-conversation"

type CardHeading = { headingId: string; headingRef: Ref<HTMLHeadingElement> }

type TabProps = {
  dashboardId: string
  apiId: string
  spec: Dashboard
  hidden: boolean
  pinned: boolean
  madeBy: string | null
  back: string | undefined
  composerRef: TextFieldRef
  onSelectPanel: (panelId: string) => void
  conversation: CardConversation
}

function useScopeChange() {
  const setSearch = useSetDashboardSearch()
  return useCallback(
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
}

function useTabChange() {
  const setSearch = useSetDashboardSearch()
  const setOpen = useActivityStore((state) => state.setOpen)
  return useCallback(
    (next: SidePanelTab) => {
      setOpen(true)
      setSearch((state) => ({ ...state, tab: next }), { replace: true })
    },
    [setOpen, setSearch]
  )
}

function useAskToFix(dashboardId: string) {
  const setSearch = useSetDashboardSearch()
  const setOpen = useActivityStore((state) => state.setOpen)
  const setDraft = useActivityStore((state) => state.setDraft)
  const setTarget = useActivityStore((state) => state.setTarget)
  const requestComposerFocus = useActivityStore(
    (state) => state.requestComposerFocus
  )
  return useCallback(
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
}

function useChatPanel(spec: Dashboard, panelId: string | undefined) {
  const onScopeChange = useScopeChange()
  const title =
    panelId === undefined ? undefined : findPanel(spec, panelId)?.panel.title
  return useMemo(
    () =>
      panelId === undefined || title === undefined
        ? null
        : {
            id: panelId,
            title,
            onRemove: () => onScopeChange(null),
          },
    [panelId, title, onScopeChange]
  )
}

function ChatTab({
  apiId,
  spec,
  hidden,
  conversation: { chatId, threadId, feedPlace },
}: TabProps) {
  const setSearch = useSetDashboardSearch()
  const chatPanel = useChatPanel(spec, useDashboardSearch().panel)
  const onOpenChat = useCallback<OpenChat>(
    (chat, options) =>
      setSearch((state) => ({ ...state, tab: "chat", chat }), options),
    [setSearch]
  )
  return (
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
  )
}

function DiscussionTab({
  dashboardId,
  apiId,
  spec,
  pinned,
  madeBy,
  composerRef,
  onSelectPanel,
  conversation: { threadId, feedPlace },
}: TabProps) {
  const search = useDashboardSearch()
  const setSearch = useSetDashboardSearch()
  const onScopeChange = useScopeChange()
  const { view: viewZone } = useViewZone(spec.timezone, search.tz)
  const zone = displayZone(undefined, viewZone)
  return (
    <DashboardDiscussion
      dashboardId={dashboardId}
      apiId={apiId}
      title={spec.title}
      pinned={pinned}
      madeBy={madeBy}
      panelId={search.panel ?? null}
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
  )
}

function ActivityTab({ dashboardId, pinned, back, onSelectPanel }: TabProps) {
  const search = useDashboardSearch()
  const onScopeChange = useScopeChange()
  const onTabChange = useTabChange()
  const askToFix = useAskToFix(dashboardId)
  return (
    <ActivityFeed
      dashboardId={dashboardId}
      pinned={pinned}
      layoutEditing={false}
      scopePanelId={search.panel ?? null}
      onScopeChange={onScopeChange}
      onSelectPanel={onSelectPanel}
      onOpenDiscussion={() => onTabChange("discussion")}
      onAskToFix={askToFix}
      back={back}
    />
  )
}

const tabContents = {
  chat: ChatTab,
  discussion: DiscussionTab,
  activity: ActivityTab,
}

export function ConversationCard({
  headingId,
  headingRef,
  onClose,
  ...content
}: TabProps & CardHeading & { onClose: () => void }) {
  const { conversation } = content
  const { tab, thread, threadInCard, listInCard, listSource } = conversation
  const onTabChange = useTabChange()
  if (threadInCard !== undefined) {
    return (
      <ThreadInCard
        thread={thread}
        home={conversation.home}
        back={conversation.back}
        headingId={headingId}
        headingRef={headingRef}
      />
    )
  }
  if (listInCard && listSource !== null) {
    return (
      <OpenThreadList
        source={listSource}
        look={{ at: "card", headingId, headingRef }}
        backLabel="Back to chat"
      />
    )
  }
  const TabContent = tabContents[tab]
  return (
    <SidePanelTabs
      headingId={headingId}
      headingRef={headingRef}
      tab={tab}
      openThreads={conversation.openThreads}
      onTabChange={onTabChange}
      onClose={onClose}
    >
      <TabContent {...content} />
    </SidePanelTabs>
  )
}

export function ConversationBeside({
  parentLabel,
  headingId,
  headingRef,
  conversation,
}: CardHeading & { parentLabel: string; conversation: CardConversation }) {
  const { thread, threadId, placement, listSource, listBeside } = conversation
  return (
    <>
      {listBeside && listSource !== null ? (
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
          parentLabel={parentLabel}
          card={{
            home: conversation.home,
            back: conversation.back,
            headingId,
            headingRef,
          }}
          onClose={conversation.closeThread}
        />
      )}
    </>
  )
}
