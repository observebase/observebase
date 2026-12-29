import { useCallback, useId, useRef, type Ref } from "react"

import { withoutKeys } from "@/lib/without-keys"
import type { Selections } from "@/api/keys"
import { editWidth } from "@/components/dock/card-width"
import { DockHeader } from "@/components/dock/dock-header"
import { DockPanel } from "@/components/dock/dock-panel"
import { useDockFocus } from "@/components/dock/dock-focus"
import { activityCardId, paneOpener } from "@/dashboards/pane-openers"
import { useDashboardSearch, useSetDashboardSearch } from "@/dashboards/search"
import type { EditorView } from "@/panel-editor/panel-editor"
import { SharePane } from "@/share/share-pane"
import type { Dashboard } from "@/spec"
import type { SidePanelCard } from "@/dashboards/dock"
import type { TextFieldRef } from "@/message-field/text-field"

import {
  dashboardPanelKind,
  useActivityStacked,
  useActivityStore,
} from "./activity-store"
import { ConversationBeside, ConversationCard } from "./conversation-card"
import { EditPane, type EditGuard } from "./edit-pane"
import {
  useCardConversation,
  useReturnToThreadLine,
} from "./use-card-conversation"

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

function useEditActions() {
  const setSearch = useSetDashboardSearch()
  const setOpen = useActivityStore((state) => state.setOpen)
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

  return { onBack, onViewChange, onSaved }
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
  const headingId = useId()
  const heading = useRef<HTMLHeadingElement>(null)
  const pane = useRef<HTMLElement>(null)

  const panelId = search.panel
  const editingId = canEdit && cardView === "edit" ? panelId : undefined
  const editing = editingId !== undefined
  const sharing = cardView === "share"
  const stacked = useActivityStacked(editing)
  const conversation = useCardConversation(dashboardId, cardView, hidden)
  const { tab, threadInCard, listInCard } = conversation
  const fillsScreen =
    conversation.placement.at === "phone" &&
    (threadInCard !== undefined || listInCard)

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

  useReturnToThreadLine(threadInCard, conversation.threadId)
  const { onBack, onViewChange, onSaved } = useEditActions()

  return (
    <>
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
          fillsScreen ? "screen" : editing && stacked ? "sheet" : stacked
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
            view={search.edit === "json" ? "json" : "editor"}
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
        ) : (
          <ConversationCard
            dashboardId={dashboardId}
            apiId={apiId}
            spec={spec}
            hidden={hidden}
            pinned={pinned}
            madeBy={madeBy}
            back={back}
            composerRef={composerRef}
            onSelectPanel={onSelectPanel}
            conversation={conversation}
            headingId={headingId}
            headingRef={heading}
            onClose={close}
          />
        )}
      </DockPanel>
      <ConversationBeside
        parentLabel={spec.title}
        headingId={headingId}
        headingRef={heading}
        conversation={conversation}
      />
    </>
  )
}
