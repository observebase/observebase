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
import { Link } from "@tanstack/react-router"

import { EditorBoundary } from "@/activity/editor-boundary"
import { loadProblemText } from "@/api/errors"
import { OpenThread, useThreadHome } from "@/chat/thread/open-thread"
import { threadLineOf } from "@/chat/thread/thread-line-element"
import { useThreadPlacement } from "@/chat/thread/thread-placement"
import { plainTitle } from "@/comments/plain-title"
import { useThreads, type ThreadWithMessages } from "@/comments/thread-queries"
import { editWidth, isNarrow } from "@/components/dock/card-width"
import { rightPanelMin } from "@/components/dock/panel-width"
import { LoadProblem } from "@/components/load-problem"
import { buttonVariants } from "@/components/ui/button"
import { Skeleton } from "@/components/ui/skeleton"
import { useDatasources } from "@/datasources/queries"
import { couldNotLoad } from "@/lib/copy"
import { useDocumentTitle } from "@/lib/document-title"
import { useFeedKeeper } from "@/lib/feed-place"
import { observationsLink } from "@/lib/links"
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
import { MovePanel } from "./move-panel"
import { ObservationDiscussion } from "./observation-discussion"
import {
  HistoryHeader,
  ObservationHeader,
  ObservationTitle,
  titleType,
} from "./observation-header"
import type { RcaAction } from "./observation-menu"
import { ObservationTimeline } from "./observation-timeline"
import type { PageHandle } from "./page-editor/page-editor"
import { PanelPicker } from "./panel-picker"
import {
  useObservation,
  useObservationLive,
  type ObservationEnvelope,
} from "./queries"
import { SuggestBar } from "./suggest-bar"

const PageEditor = lazy(guardLoad(() => import("./page-editor/page-editor")))
const PageHistory = lazy(guardLoad(() => import("./page-editor/page-history")))

const columnClass = "mx-auto flex w-full max-w-[720px] flex-col"

const askObserverText = "@observer "

function BlocksSkeleton() {
  return (
    <div aria-busy="true" className="flex flex-col gap-6">
      {[0, 1, 2].map((row) => (
        <Skeleton key={row} className="h-40 rounded-card" />
      ))}
    </div>
  )
}

function ObservationSkeleton() {
  return (
    <div aria-busy="true" className={cn(columnClass, "gap-8")}>
      <Skeleton className="h-7 w-1/2" />
      <BlocksSkeleton />
    </div>
  )
}

function ObservationNotFound() {
  return (
    <div className="flex min-h-full flex-col items-center justify-center gap-4 text-center">
      <h1 className="text-2xl font-semibold">Observation not found</h1>
      <p className="text-sm text-muted-foreground">
        This observation does not exist or you cannot see it
      </p>
      <Link
        {...observationsLink()}
        className={cn(buttonVariants({ variant: "outline" }))}
      >
        Back to Observations
      </Link>
    </div>
  )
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
  const blocks = observation.blocks ?? []
  const canWrite = observation.allowed_actions.includes("update")
  const canAdd = permissions.edit || permissions.comment
  const canPublish = observation.allowed_actions.includes("publish")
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
  const [reveal, setReveal] = useState<Reveal | null>(null)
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
  const threadsByBlock = useMemo(() => {
    const byBlock = new Map<string, ThreadWithMessages[]>()
    for (const entry of threads) {
      const blockId = entry.thread.block_id
      if (blockId === null) continue
      byBlock.set(blockId, [...(byBlock.get(blockId) ?? []), entry])
    }
    return byBlock
  }, [threads])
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
  const placement = useThreadPlacement({
    otherPanels: [editing === null ? rightPanelMin : editWidth.min],
  })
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

  const revealed = useCallback(() => setReveal(null), [])
  const showBlock = useCallback(
    (blockId: string, focus: boolean) =>
      replaceEditor(() => {
        setEditing(null)
        setPicking(false)
        setMoving(false)
        closeInspect()
        setRcaOpen(false)
        if (isNarrow(window.innerWidth)) setDiscussionOpen(false)
        setReveal({ id: blockId, focus })
      }),
    [replaceEditor, closeInspect, setRcaOpen]
  )
  const onShowBlock = useCallback(
    (blockId: string) => showBlock(blockId, true),
    [showBlock]
  )
  const addedFromDiscussion = useCallback(
    (blockId: string) => showBlock(blockId, false),
    [showBlock]
  )

  const openThread = useCallback(
    (threadId: string) => {
      const blockId = threads.find((entry) => entry.thread.id === threadId)
        ?.thread.block_id
      setHoveredThread(null)
      if (!threadBeside) focusNext.current = "discussion"
      if (blockId !== null && blockId !== undefined) {
        setReveal({ id: blockId, focus: false })
      }
      onThreadChange(threadId)
    },
    [threads, threadBeside, onThreadChange]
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
    if (discussionShown) {
      focusNext.current = "discussion-button"
      setDiscussionOpen(false)
      if (focusedThreadId !== undefined) onThreadChange(null)
      return
    }
    focusNext.current = "discussion"
    setDiscussionOpen(true)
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
      blocks={blocks}
      canAdd={canAdd}
      canComment={permissions.comment}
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
          saveRef={setSaveSlot}
          discussionShown={discussionShown}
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
        <div className={cn(columnClass, "min-h-full")} hidden={historyOpen}>
          <div className="flex flex-col gap-8">
            <ObservationTitle envelope={envelope} />
            <ObservationTimeline
              observation={observation}
              onShowBlock={onShowBlock}
            />
            <BlockEditorContext value={canAdd ? blockEditor : null}>
              <BlockInspectContext value={inspect.context}>
                {canWrite ? (
                  <EditorBoundary subject="the page editor" fallback={list}>
                    <Suspense fallback={<BlocksSkeleton />}>
                      <PageEditor
                        ref={page}
                        observation={observation}
                        canComment={permissions.comment}
                        threads={threadsByBlock}
                        highlightedBlockId={highlightedBlockId}
                        onOpenThread={openThread}
                        reveal={reveal}
                        onRevealed={revealed}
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
              </BlockInspectContext>
            </BlockEditorContext>
            <FollowUps
              observationId={observation.id}
              canEdit={permissions.edit}
            />
          </div>
          {canWrite ? (
            <div ref={setBarSlot} className="contents" />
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
          />
        </DiscussionPanel>
      ) : null}
      {thread === null ? null : (
        <OpenThread
          {...thread}
          place={{
            kind: "observation",
            observationId: observation.id,
            ...thread,
          }}
          placement={
            discussionOpen
              ? placement
              : {
                  at: placement.at === "phone" ? "phone" : "instead",
                  foldsSidebar: false,
                  canSwitch: false,
                }
          }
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
