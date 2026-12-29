import {
  lazy,
  Suspense,
  useCallback,
  useMemo,
  useState,
  type ComponentProps,
  type RefObject,
} from "react"

import { EditorBoundary } from "@/activity/editor-boundary"
import { useDatasources } from "@/datasources/queries"
import { useMeasuredWidth } from "@/lib/use-measured-width"
import { cn } from "@/lib/utils"
import { useAgentInfo } from "@/observebase/queries"
import { guardLoad } from "@/panels/renderer-load"

import type { AskedAbout } from "./asked-about"
import { BlockEditorContext, newQueryPanel } from "./block-editor"
import { BlockList } from "./block-list"
import { BlockInspectContext } from "./blocks/block-inspect"
import { FollowUps } from "./follow-ups"
import type { MarginHost } from "./margin/margin-context"
import { PageMargin } from "./margin/page-margin"
import { BlocksSkeleton, columnClass } from "./observation-empty"
import { ObservationTitle } from "./observation-header"
import { ObservationTimeline } from "./observation-timeline"
import { AskBar } from "./page-bar"
import type { PageHandle } from "./page-editor/page-editor"
import type { PageSidePanels } from "./page-side-panels"
import type { Block, Observation, ObservationEnvelope } from "./queries"
import { SuggestBar } from "./suggest-bar"
import { startSuggestion, SuggestingProvider } from "./suggesting"
import { usePersonId } from "./unsent-text"
import type { PageAccess } from "./use-page-access"
import type { PageDiscussion } from "./use-page-discussion"
import type { PageNotes } from "./use-page-notes"
import type { PageReveal } from "./use-page-reveal"

const PageEditor = lazy(guardLoad(() => import("./page-editor/page-editor")))

const columnWithMarginClass = "max-w-[1046px] pr-[326px]"
const roomForMargin = 1046

function withoutDecisions(block: Block): Block {
  return {
    ...block,
    allowed_actions: block.allowed_actions.filter(
      (action) => action !== "keep" && action !== "discard"
    ),
  }
}

function ReaderBar({
  observation,
  access,
  panelSources,
  onAdded,
  onAsk,
}: {
  observation: Observation
  access: PageAccess
  panelSources: ComponentProps<typeof SuggestBar>["panels"]
  onAdded: (blockId: string) => void
  onAsk: () => void
}) {
  if (access.mode === "viewing") return null
  if (access.canWrite) return <AskBar onAsk={onAsk} />
  if (!access.canAdd) return null
  return (
    <SuggestBar
      observation={observation}
      panels={panelSources}
      onAdded={onAdded}
      onAsk={onAsk}
    />
  )
}

export function PageColumn({
  pageRef,
  envelope,
  blocks,
  hidden,
  access,
  notes,
  panels,
  discussion,
  reveal,
  saveSlot,
  onAsk,
}: {
  pageRef: RefObject<PageHandle | null>
  envelope: ObservationEnvelope
  blocks: readonly Block[]
  hidden: boolean
  access: PageAccess
  notes: PageNotes
  panels: PageSidePanels
  discussion: PageDiscussion
  reveal: PageReveal
  saveSlot: HTMLElement | null
  onAsk: (about: AskedAbout | null) => void
}) {
  const { observation, permissions, folder } = envelope
  const { mode, isEditing, canWrite, canAddHere, setMode } = access
  const { openThread, highlightedBlockId } = discussion
  const { openEditor } = panels
  const { show } = reveal
  const { placedNotes, suggesting, threadsByBlock } = notes
  const [barSlot, setBarSlot] = useState<HTMLElement | null>(null)
  const { containerRef: roomRef, width } = useMeasuredWidth()
  const hasRoom = width >= roomForMargin
  const datasources = useDatasources()
  const agentAvailable = useAgentInfo().data?.available
  const blockEditor = useMemo(
    () => ({ open: openEditor, canSuggest: permissions.comment }),
    [permissions.comment, openEditor]
  )
  const marginHost = useMemo<MarginHost>(
    () => ({
      subject: { kind: "observation", id: observation.id },
      gate: {
        canComment: permissions.comment,
        agentAvailable,
        pinned: false,
        layoutEditing: false,
      },
      mayChangePage: isEditing,
      beforeWrite: () => pageRef.current?.flush() ?? Promise.resolve(),
      onOpenThread: openThread,
      onReturn: (blockId) => show(blockId, true),
    }),
    [
      observation.id,
      permissions.comment,
      agentAvailable,
      isEditing,
      openThread,
      pageRef,
      show,
    ]
  )
  const personId = usePersonId()
  const suggestOn = useCallback(
    (block: Block) => {
      startSuggestion(block, personId)
      setMode("suggesting")
    },
    [setMode, personId]
  )
  const newPanel = newQueryPanel(datasources.data ?? [])
  const panelSources = {
    onNewQuery:
      newPanel === null
        ? null
        : () => openEditor({ kind: "new", panel: newPanel }),
    onFromDashboard: panels.openPicker,
  }

  const list = (
    <BlockList
      observation={observation}
      blocks={canWrite && !isEditing ? blocks.map(withoutDecisions) : blocks}
      canAdd={canAddHere}
      canComment={permissions.comment && mode !== "viewing"}
      onlyYou={folder.personal}
      reveal={reveal.reveal}
      onRevealed={reveal.revealed}
      onAdded={reveal.added}
      threads={threadsByBlock}
      highlightedBlockId={highlightedBlockId}
      onOpenThread={openThread}
    />
  )

  return (
    <>
      <div ref={roomRef} aria-hidden="true" />
      <div
        className={cn(
          columnClass,
          "min-h-full",
          hasRoom && placedNotes.length > 0 && columnWithMarginClass
        )}
        hidden={hidden}
        onMouseDown={(event) => {
          if (event.target !== event.currentTarget || pageRef.current === null)
            return
          event.preventDefault()
          pageRef.current.focusEnd()
        }}
      >
        <div className="flex flex-col gap-8">
          <ObservationTitle envelope={envelope} canEdit={isEditing} />
          <ObservationTimeline
            observation={observation}
            onShowBlock={discussion.onShowBlock}
          />
          <BlockEditorContext value={canAddHere ? blockEditor : null}>
            <BlockInspectContext value={panels.inspect.context}>
              <SuggestingProvider value={suggesting}>
                <PageMargin
                  notes={notes.notes}
                  hasRoom={hasRoom}
                  host={marginHost}
                  onPlaced={notes.setPlacedNotes}
                >
                  {isEditing ? (
                    <EditorBoundary subject="the page editor" fallback={list}>
                      <Suspense fallback={<BlocksSkeleton />}>
                        <PageEditor
                          ref={pageRef}
                          observation={observation}
                          canComment={permissions.comment}
                          onlyYou={folder.personal}
                          suggestions={suggesting.shown}
                          edits={notes.edits}
                          onSuggest={suggestOn}
                          threads={threadsByBlock}
                          highlightedBlockId={highlightedBlockId}
                          onOpenThread={openThread}
                          reveal={reveal.reveal}
                          onRevealed={reveal.revealed}
                          onAdded={reveal.added}
                          panels={panelSources}
                          onAsk={onAsk}
                          saveSlot={saveSlot}
                          barSlot={barSlot}
                        />
                      </Suspense>
                    </EditorBoundary>
                  ) : (
                    list
                  )}
                </PageMargin>
              </SuggestingProvider>
            </BlockInspectContext>
          </BlockEditorContext>
          <FollowUps
            observationId={observation.id}
            canEdit={permissions.edit}
          />
        </div>
        {isEditing ? (
          <div ref={setBarSlot} className="contents" />
        ) : (
          <ReaderBar
            observation={observation}
            access={access}
            panelSources={panelSources}
            onAdded={reveal.added}
            onAsk={() => onAsk(null)}
          />
        )}
      </div>
    </>
  )
}
