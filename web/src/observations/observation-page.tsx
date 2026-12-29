import {
  lazy,
  Suspense,
  useCallback,
  useEffect,
  useId,
  useMemo,
  useRef,
  useState,
} from "react"
import { useQuery } from "@tanstack/react-query"

import { EditorBoundary } from "@/activity/editor-boundary"
import { loadProblemText } from "@/api/errors"
import { KeptAnswerContext } from "@/chat/kept-answer-context"
import { OpenThread, useThreadHome } from "@/chat/thread/open-thread"
import { threadLineOf } from "@/chat/thread/thread-line-element"
import { useThreadPlacement } from "@/chat/thread/thread-placement"
import { plainTitle } from "@/comments/plain-title"
import { useThreads, type ThreadWithMessages } from "@/comments/thread-queries"
import { editWidth, isNarrow } from "@/components/dock/card-width"
import { rightPanelMin } from "@/components/dock/panel-width"
import { LoadProblem } from "@/components/load-problem"
import { useDatasources } from "@/datasources/queries"
import { couldNotLoad } from "@/lib/copy"
import { useMeasuredWidth } from "@/lib/use-measured-width"
import { useAgentInfo } from "@/observebase/queries"
import { useDocumentTitle } from "@/lib/document-title"
import { useFeedKeeper } from "@/lib/feed-place"
import { cn } from "@/lib/utils"
import { guardLoad } from "@/panels/renderer-load"
import { RcaPanel } from "@/rca/rca-panel"
import { rcasQuery } from "@/rca/queries"

import type { AskedAbout } from "./asked-about"
import {
  BlockEditorContext,
  BlockEditorDock,
  newQueryPanel,
  type BlockEditRequest,
  type ReplaceGuard,
} from "./block-editor"
import { BlockList, type Reveal } from "./block-list"
import { BlockQuote } from "./block-quote"
import {
  BlockInspectContext,
  BlockInspectDock,
  useBlockInspectState,
} from "./blocks/block-inspect"
import { PageRangeContext } from "./blocks/block-data"
import { DiscussionPanel } from "./discussion-panel"
import { observationIsMissing } from "./errors"
import { FollowUps } from "./follow-ups"
import { addedBlock, clearAdded } from "./just-added"
import { useAgentEdits } from "./margin/agent-edits"
import type { MarginHost } from "./margin/margin-context"
import { notesOf, suggestionsOnPage, threadKey } from "./margin/margin-notes"
import { useMarginStore } from "./margin/margin-store"
import { PageMargin } from "./margin/page-margin"
import { MovePanel } from "./move-panel"
import { ObservationDiscussion } from "./observation-discussion"
import {
  BlocksSkeleton,
  columnClass,
  ObservationNotFound,
  ObservationSkeleton,
} from "./observation-empty"
import {
  HistoryHeader,
  ObservationHeader,
  ObservationTitle,
  titleType,
} from "./observation-header"
import type { RcaAction } from "./observation-menu"
import { ObservationTimeline } from "./observation-timeline"
import { AskBar } from "./page-bar"
import type { PageHandle } from "./page-editor/page-editor"
import { modesFor, PageModeMenu, type PageMode } from "./page-mode"
import { PanelPicker } from "./panel-picker"
import {
  useObservation,
  useObservationLive,
  type Block,
  type ObservationEnvelope,
} from "./queries"
import { SuggestBar } from "./suggest-bar"
import { startSuggestion, SuggestingProvider } from "./suggesting"
import { noSuggestions, suggestionsQuery } from "./suggestion-queries"
import { usePersonId } from "./unsent-text"

const PageEditor = lazy(guardLoad(() => import("./page-editor/page-editor")))
const PageHistory = lazy(guardLoad(() => import("./page-editor/page-history")))

const columnWithMarginClass = "max-w-[1046px] pr-[326px]"
const roomForMargin = 1046

const noThreads: readonly ThreadWithMessages[] = []
const noKeys: readonly string[] = []

const askObserverText = "@observer "

function withoutDecisions(block: Block): Block {
  return {
    ...block,
    allowed_actions: block.allowed_actions.filter(
      (action) => action !== "keep" && action !== "discard"
    ),
  }
}

type RcaControl = { open: boolean; onOpenChange: (open: boolean) => void }

type FocusTarget =
  "discussion" | "discussion-button" | "history-button" | { lineOf: string }

function LoadedObservation({
  envelope,
  rca,
  focusedThreadId,
  onThreadChange,
}: {
  envelope: ObservationEnvelope
  rca: RcaControl
  focusedThreadId?: string | undefined
  onThreadChange: (threadId: string | null) => void
}) {
  const { observation, permissions } = envelope
  const blocks = useMemo(() => observation.blocks ?? [], [observation.blocks])
  const canWrite = observation.allowed_actions.includes("update")
  const canAdd = permissions.edit || permissions.comment
  const canPublish = observation.allowed_actions.includes("publish")
  const modes = modesFor({ write: canWrite, comment: permissions.comment })
  const [wantedMode, setWantedMode] = useState<PageMode>(modes[0])
  const mode = modes.includes(wantedMode) ? wantedMode : modes[0]
  const isEditing = mode === "editing"
  const canAddHere = isEditing || (mode === "suggesting" && !canWrite && canAdd)
  const isPrivate = envelope.folder.personal
  const mustMoveToPublish =
    isPrivate && observation.allowed_actions.includes("move")
  const revisions = useQuery(rcasQuery(observation.id))
  const hasRevisions = (revisions.data?.length ?? 0) > 0
  const rcaAction: RcaAction | null =
    canPublish || mustMoveToPublish || hasRevisions
      ? {
          label:
            canPublish || mustMoveToPublish
              ? "Publish as RCA"
              : "RCA revisions",
          onSelect: () => rca.onOpenChange(true),
        }
      : null
  const [discussionOpen, setDiscussionOpen] = useState(false)
  const [historyOpen, setHistoryOpen] = useState(false)
  const [moving, setMoving] = useState(false)
  const [picking, setPicking] = useState(false)
  const [editing, setEditing] = useState<BlockEditRequest | null>(null)
  const [editorKey, setEditorKey] = useState(0)
  const [draft, setDraft] = useState("")
  const [composerWanted, setComposerWanted] = useState(false)
  const [about, setAbout] = useState<AskedAbout | null>(null)
  const replaceGuard = useRef<ReplaceGuard | null>(null)
  const [reveal, setReveal] = useState<Reveal | null>(() => {
    const id = addedBlock(observation.id)
    return id === null ? null : { id, focus: false }
  })
  const [saveSlot, setSaveSlot] = useState<HTMLElement | null>(null)
  const [barSlot, setBarSlot] = useState<HTMLElement | null>(null)
  const page = useRef<PageHandle>(null)
  const discussionButton = useRef<HTMLButtonElement>(null)
  const historyButton = useRef<HTMLButtonElement>(null)
  const discussionHeadingId = useId()
  const discussionHeading = useRef<HTMLHeadingElement>(null)
  const threadHome = useThreadHome()
  const feedPlace = useFeedKeeper(observation.id)
  const moreButton = useRef<HTMLButtonElement>(null)
  const focusNext = useRef<FocusTarget | null>(null)
  useObservationLive(observation)
  const datasources = useDatasources()
  const { threads } = useThreads(`observation:${observation.id}`)
  const [hoveredThread, setHoveredThread] = useState<string | null>(null)
  const { containerRef: roomRef, width } = useMeasuredWidth()
  const hasRoom = width >= roomForMargin
  const { data: suggestions = noSuggestions } = useQuery(
    suggestionsQuery(observation.id)
  )
  const edits = useAgentEdits(observation, blocks)
  const activeNote = useMarginStore((state) => state.active)
  const notes = useMemo(
    () => notesOf({ blocks, threads, suggestions, edits }),
    [blocks, threads, suggestions, edits]
  )
  const [placedNotes, setPlacedNotes] = useState(noKeys)
  const suggesting = useMemo(
    () => ({
      canSuggest: mode === "suggesting",
      shown: suggestionsOnPage(suggestions, notes, activeNote),
    }),
    [mode, suggestions, notes, activeNote]
  )
  const agentAvailable = useAgentInfo().data?.available
  const threadsByBlock = useMemo(() => {
    const byBlock = new Map<string, readonly ThreadWithMessages[]>()
    for (const entry of threads) {
      const blockId = entry.thread.block_id
      if (blockId === null) continue
      if (entry.thread.status === "resolved") continue
      if (placedNotes.includes(threadKey(entry.thread.id))) continue
      byBlock.set(blockId, [...(byBlock.get(blockId) ?? noThreads), entry])
    }
    return byBlock
  }, [threads, placedNotes])
  const openedThread = threads.find(
    (entry) => entry.thread.id === focusedThreadId
  )
  const chatId = envelope.chat_id
  const openBlock = blocks.find(
    (block) => block.id === openedThread?.thread.block_id
  )
  const highlightedBlockId =
    threads.find((entry) => entry.thread.id === hoveredThread)?.thread
      .block_id ??
    openedThread?.thread.block_id ??
    null
  const inspect = useBlockInspectState(blocks)
  const pageRange = useMemo(
    () => ({ from: observation.from, to: observation.to }),
    [observation.from, observation.to]
  )
  const inspecting = inspect.block !== undefined
  const discussionShown = discussionOpen || focusedThreadId !== undefined
  const otherPanels = [editing === null ? rightPanelMin : editWidth.min]
  const placement = useThreadPlacement({ otherPanels })
  const placementInPanel = useThreadPlacement({ otherPanels, inPlace: true })
  const thread =
    chatId === null || focusedThreadId === undefined || historyOpen
      ? null
      : { chatId, threadId: focusedThreadId }
  const threadBeside = discussionOpen && placement.at === "beside"
  const threadInPanel = threadBeside ? undefined : thread?.threadId
  const sideHidden =
    rca.open || moving || picking || inspecting || editing !== null
  const replaceEditor = useCallback((replace: () => void) => {
    if (replaceGuard.current === null) replace()
    else replaceGuard.current(replace)
  }, [])
  const openEditor = useCallback(
    (request: BlockEditRequest) => {
      if (
        request.kind === "edit" &&
        editing?.kind === "edit" &&
        editing.blockId === request.blockId
      ) {
        return
      }
      replaceEditor(() => {
        setPicking(false)
        setEditing(request)
        setEditorKey((key) => key + 1)
      })
    },
    [editing, replaceEditor]
  )
  const blockEditor = useMemo(
    () => ({ open: openEditor, canSuggest: permissions.comment }),
    [permissions.comment, openEditor]
  )
  const closeEditor = useCallback(() => setEditing(null), [])
  const closeInspect = inspect.close
  const setRcaOpen = rca.onOpenChange
  const added = useCallback(
    (blockId: string) => setReveal({ id: blockId, focus: true }),
    []
  )
  const savedFromEditor = useCallback(
    (blockId: string) => {
      setEditing(null)
      closeInspect()
      added(blockId)
    },
    [closeInspect, added]
  )
  const roomAtCursor = useCallback(
    () => page.current?.makeRoom() ?? Promise.resolve(undefined),
    []
  )

  useEffect(() => {
    const target = focusNext.current
    focusNext.current = null
    if (target === "discussion") discussionHeading.current?.focus()
    if (target === "discussion-button") discussionButton.current?.focus()
    if (target === "history-button") historyButton.current?.focus()
    if (target !== null && typeof target === "object") {
      const line = threadLineOf(target.lineOf) ?? discussionHeading.current
      line?.focus()
    }
  }, [discussionShown, historyOpen, threadInPanel])

  const revealed = useCallback(() => {
    clearAdded()
    setReveal(null)
  }, [])
  const replaceSidePanel = useCallback(
    (replace: () => void) =>
      replaceEditor(() => {
        setEditing(null)
        setPicking(false)
        setMoving(false)
        closeInspect()
        setRcaOpen(false)
        replace()
      }),
    [replaceEditor, closeInspect, setRcaOpen]
  )
  const showBlock = useCallback(
    (blockId: string, focus: boolean) =>
      replaceSidePanel(() => {
        if (isNarrow(window.innerWidth)) setDiscussionOpen(false)
        setReveal({ id: blockId, focus })
      }),
    [replaceSidePanel]
  )
  const onShowBlock = useCallback(
    (blockId: string) => showBlock(blockId, true),
    [showBlock]
  )
  const addedFromDiscussion = useCallback(
    (blockId: string) => showBlock(blockId, false),
    [showBlock]
  )

  const [keptRunId, setKeptRunId] = useState<string | null>(null)
  const keptBlockId =
    keptRunId === null
      ? undefined
      : observation.blocks?.find((block) => block.run_id === keptRunId)?.id
  if (keptBlockId !== undefined) {
    setKeptRunId(null)
    setReveal({ id: keptBlockId, focus: false })
  }

  const openThread = useCallback(
    (threadId: string) =>
      replaceSidePanel(() => {
        const blockId = threads.find((entry) => entry.thread.id === threadId)
          ?.thread.block_id
        setHoveredThread(null)
        if (!threadBeside) focusNext.current = "discussion"
        if (blockId !== null && blockId !== undefined) {
          setReveal({ id: blockId, focus: false })
        }
        onThreadChange(threadId)
      }),
    [threads, threadBeside, onThreadChange, replaceSidePanel]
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
      beforeWrite: () => page.current?.flush() ?? Promise.resolve(),
      onOpenThread: openThread,
      onReturn: (blockId) => setReveal({ id: blockId, focus: true }),
    }),
    [observation.id, permissions.comment, agentAvailable, isEditing, openThread]
  )

  function showWords(threadId: string) {
    const blockId = threads.find(({ thread }) => thread.id === threadId)?.thread
      .block_id
    if (blockId === null || blockId === undefined) return
    showBlock(blockId, false)
    const key = threadKey(threadId)
    if (placedNotes.includes(key)) {
      useMarginStore.getState().show(key, { focus: true })
    }
  }

  function changeMode(next: PageMode) {
    replaceEditor(() => {
      setEditing(null)
      setPicking(false)
      const saved = page.current?.flush() ?? Promise.resolve()
      void saved.then(() => setWantedMode(next))
    })
  }

  const personId = usePersonId()
  const suggestOn = useCallback(
    (block: Block) => {
      startSuggestion(block, personId)
      setWantedMode("suggesting")
    },
    [setWantedMode, personId]
  )

  function closeDiscussion() {
    focusNext.current = thread === null ? "discussion-button" : "discussion"
    setDiscussionOpen(false)
    if (thread === null && focusedThreadId !== undefined) onThreadChange(null)
  }

  function backToDiscussion() {
    if (focusedThreadId === undefined) return
    focusNext.current = { lineOf: focusedThreadId }
    setDiscussionOpen(true)
    onThreadChange(null)
  }

  function toggleDiscussion() {
    if (discussionShown && !sideHidden) {
      focusNext.current = "discussion-button"
      setDiscussionOpen(false)
      if (focusedThreadId !== undefined) onThreadChange(null)
      return
    }
    replaceSidePanel(() => {
      focusNext.current = "discussion"
      setDiscussionOpen(true)
    })
  }

  function askObserver(subject: AskedAbout | null) {
    replaceEditor(() => {
      setEditing(null)
      setPicking(false)
      closeInspect()
      if (focusedThreadId !== undefined) onThreadChange(null)
      setAbout(subject)
      setDraft((text) => (text.trim() === "" ? askObserverText : text))
      setDiscussionOpen(true)
      setComposerWanted(true)
    })
  }

  function openHistory() {
    replaceEditor(() => {
      setEditing(null)
      setPicking(false)
      setMoving(false)
      closeInspect()
      setDiscussionOpen(false)
      if (focusedThreadId !== undefined) onThreadChange(null)
      const saved = page.current?.flush() ?? Promise.resolve()
      void saved.then(() => setHistoryOpen(true))
    })
  }

  const closeHistory = useCallback(() => {
    focusNext.current = "history-button"
    setHistoryOpen(false)
  }, [])

  const newPanel = newQueryPanel(datasources.data ?? [])
  const panels = {
    onNewQuery:
      newPanel === null
        ? null
        : () => openEditor({ kind: "new", panel: newPanel }),
    onFromDashboard: () =>
      replaceEditor(() => {
        setEditing(null)
        setPicking(true)
      }),
  }

  const list = (
    <BlockList
      observation={observation}
      blocks={canWrite && !isEditing ? blocks.map(withoutDecisions) : blocks}
      canAdd={canAddHere}
      canComment={permissions.comment && mode !== "viewing"}
      onlyYou={isPrivate}
      reveal={reveal}
      onRevealed={revealed}
      onAdded={added}
      threads={threadsByBlock}
      highlightedBlockId={highlightedBlockId}
      onOpenThread={openThread}
    />
  )

  return (
    <>
      {historyOpen ? (
        <HistoryHeader onBack={closeHistory} />
      ) : (
        <ObservationHeader
          observation={observation}
          modeMenu={
            <PageModeMenu mode={mode} allowed={modes} onChange={changeMode} />
          }
          saveRef={setSaveSlot}
          discussionShown={discussionShown && !sideHidden}
          threadCount={threads.length}
          discussionButtonRef={discussionButton}
          onToggleDiscussion={toggleDiscussion}
          historyButtonRef={historyButton}
          onOpenHistory={openHistory}
          onMove={() => setMoving(true)}
          moreButtonRef={moreButton}
          rca={rcaAction}
        />
      )}
      <PageRangeContext value={pageRange}>
        {historyOpen ? (
          <div className={cn(columnClass, "gap-6")}>
            <h1 className={titleType}>{plainTitle(observation.title)}</h1>
            <EditorBoundary subject="the version history">
              <Suspense fallback={<BlocksSkeleton />}>
                <PageHistory
                  observation={observation}
                  canRestore={canWrite}
                  onClose={closeHistory}
                />
              </Suspense>
            </EditorBoundary>
          </div>
        ) : null}
        <div ref={roomRef} aria-hidden="true" />
        <div
          className={cn(
            columnClass,
            "min-h-full",
            hasRoom && placedNotes.length > 0 && columnWithMarginClass
          )}
          hidden={historyOpen}
          onMouseDown={(event) => {
            if (event.target !== event.currentTarget || page.current === null)
              return
            event.preventDefault()
            page.current.focusEnd()
          }}
        >
          <div className="flex flex-col gap-8">
            <ObservationTitle envelope={envelope} canEdit={isEditing} />
            <ObservationTimeline
              observation={observation}
              onShowBlock={onShowBlock}
            />
            <BlockEditorContext value={canAddHere ? blockEditor : null}>
              <BlockInspectContext value={inspect.context}>
                <SuggestingProvider value={suggesting}>
                  <PageMargin
                    notes={notes}
                    hasRoom={hasRoom}
                    host={marginHost}
                    onPlaced={setPlacedNotes}
                  >
                    {isEditing ? (
                      <EditorBoundary subject="the page editor" fallback={list}>
                        <Suspense fallback={<BlocksSkeleton />}>
                          <PageEditor
                            ref={page}
                            observation={observation}
                            canComment={permissions.comment}
                            onlyYou={isPrivate}
                            suggestions={suggesting.shown}
                            edits={edits}
                            onSuggest={suggestOn}
                            threads={threadsByBlock}
                            highlightedBlockId={highlightedBlockId}
                            onOpenThread={openThread}
                            reveal={reveal}
                            onRevealed={revealed}
                            onAdded={added}
                            panels={panels}
                            onAsk={askObserver}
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
          ) : mode === "viewing" ? null : canWrite ? (
            <AskBar onAsk={() => askObserver(null)} />
          ) : canAdd ? (
            <SuggestBar
              observation={observation}
              panels={panels}
              onAdded={added}
              onAsk={() => askObserver(null)}
            />
          ) : null}
        </div>
      </PageRangeContext>
      {discussionShown && !historyOpen ? (
        <DiscussionPanel
          isPrivate={isPrivate}
          hidden={sideHidden}
          headingId={discussionHeadingId}
          headingRef={discussionHeading}
          thread={
            threadInPanel === undefined
              ? null
              : {
                  home: threadHome,
                  fillsScreen: placement.at === "phone",
                  onBack: backToDiscussion,
                }
          }
          list={{
            observationId: observation.id,
            chatId,
            threads,
            shown: focusedThreadId === undefined,
            beside: threadBeside,
            placement,
            onOpen: openThread,
          }}
          onClose={closeDiscussion}
        >
          <ObservationDiscussion
            observation={observation}
            folderTitle={envelope.folder.title}
            personal={isPrivate}
            canAdd={canAdd}
            canEdit={permissions.edit}
            focusedThreadId={focusedThreadId}
            place={feedPlace}
            draft={{ value: draft, onChange: setDraft }}
            composerFocus={{
              wanted: composerWanted,
              onFocused: () => setComposerWanted(false),
            }}
            about={about}
            onAboutRemoved={() => setAbout(null)}
            onShowBlock={onShowBlock}
            onAdded={addedFromDiscussion}
            onOpenThread={openThread}
            onHoverThread={setHoveredThread}
            onShowWords={showWords}
          />
        </DiscussionPanel>
      ) : null}
      {thread === null ? null : (
        <KeptAnswerContext value={setKeptRunId}>
          <OpenThread
            {...thread}
            place={{
              kind: "observation",
              observationId: observation.id,
              ...thread,
            }}
            placement={discussionOpen ? placement : placementInPanel}
            hidden={sideHidden}
            parentLabel={plainTitle(observation.title)}
            quote={
              openBlock === undefined ? null : <BlockQuote block={openBlock} />
            }
            card={{
              home: threadHome,
              back: { label: "Back to discussion", onBack: backToDiscussion },
              headingId: discussionHeadingId,
              headingRef: discussionHeading,
            }}
            onClose={() => onThreadChange(null)}
          />
        </KeptAnswerContext>
      )}
      {picking ? (
        <PanelPicker
          observation={observation}
          verb={canWrite ? "Add" : "Suggest"}
          {...(canWrite ? { place: roomAtCursor } : {})}
          onPicked={added}
          onClose={() => setPicking(false)}
        />
      ) : null}
      {editing !== null ? (
        <PageRangeContext value={pageRange}>
          <BlockEditorDock
            key={editorKey}
            hidden={rca.open || moving}
            observation={observation}
            blocks={blocks}
            request={editing}
            canEdit={permissions.edit}
            {...(canWrite ? { place: roomAtCursor } : {})}
            onClose={closeEditor}
            onSaved={savedFromEditor}
            replaceGuardRef={replaceGuard}
          />
        </PageRangeContext>
      ) : null}
      {inspect.block !== undefined &&
      !(rca.open || moving || picking || editing !== null) ? (
        <BlockInspectDock
          block={inspect.block}
          tab={inspect.tab}
          target={inspect.target}
          onTabChange={inspect.setTab}
          onClose={inspect.close}
        />
      ) : null}
      {rca.open ? (
        <RcaPanel
          observation={observation}
          trigger={moreButton}
          blocks={blocks}
          onShowBlock={onShowBlock}
          onClose={() => rca.onOpenChange(false)}
          personal={isPrivate}
          {...(mustMoveToPublish
            ? {
                privateFolder: () => {
                  rca.onOpenChange(false)
                  setMoving(true)
                },
              }
            : {})}
        />
      ) : null}
      {moving ? (
        <MovePanel
          observation={observation}
          confined={envelope.confined}
          trigger={moreButton}
          onClose={() => setMoving(false)}
        />
      ) : null}
    </>
  )
}

export function ObservationPage({
  observationId,
  rca,
  focusedThreadId,
  onThreadChange,
}: {
  observationId: string
  rca: RcaControl
  focusedThreadId?: string | undefined
  onThreadChange: (threadId: string | null) => void
}) {
  const query = useObservation(observationId)
  const personId = usePersonId()
  const title =
    query.data === undefined
      ? undefined
      : plainTitle(query.data.observation.title)
  useDocumentTitle(
    title === undefined
      ? "Observation - Observebase"
      : `${title} - Observations - Observebase`
  )
  if (query.data !== undefined)
    return (
      <LoadedObservation
        key={personId}
        envelope={query.data}
        rca={rca}
        focusedThreadId={focusedThreadId}
        onThreadChange={onThreadChange}
      />
    )
  if (observationIsMissing(query.error)) {
    return <ObservationNotFound />
  }
  if (query.isError) {
    return (
      <div className={columnClass}>
        <LoadProblem
          title={couldNotLoad("this observation")}
          detail={loadProblemText(query.error)}
          retrying={query.isFetching}
          onRetry={() => void query.refetch()}
        />
      </div>
    )
  }
  return <ObservationSkeleton />
}
