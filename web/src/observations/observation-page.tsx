import {
  lazy,
  Suspense,
  useCallback,
  useId,
  useMemo,
  useRef,
  useState,
  type RefObject,
} from "react"

import { EditorBoundary } from "@/activity/editor-boundary"
import { loadProblemText } from "@/api/errors"
import { KeptAnswerContext } from "@/chat/kept-answer-context"
import { ReplyToolsContext } from "@/chat/reply-tools"
import { OpenThread, useThreadHome } from "@/chat/thread/open-thread"
import { plainTitle } from "@/comments/plain-title"
import {
  useThreads,
  type Message,
  type ThreadWithMessages,
} from "@/comments/thread-queries"
import { LoadProblem } from "@/components/load-problem"
import { couldNotLoad } from "@/lib/copy"
import { useDocumentTitle } from "@/lib/document-title"
import { useFeedKeeper } from "@/lib/feed-place"
import { cn } from "@/lib/utils"
import { guardLoad } from "@/panels/renderer-load"

import { AddToPage } from "./add-to-page"
import { BlockQuote } from "./block-quote"
import { PageRangeContext } from "./blocks/block-data"
import { DiscussionPanel } from "./discussion-panel"
import { observationIsMissing } from "./errors"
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
  titleType,
} from "./observation-header"
import { PageColumn } from "./page-column"
import type { PageHandle } from "./page-editor/page-editor"
import { PageModeMenu, type PageMode } from "./page-mode"
import { SidePanels, useSidePanels, type RcaControl } from "./page-side-panels"
import {
  useObservation,
  useObservationLive,
  type Block,
  type Observation,
  type ObservationEnvelope,
} from "./queries"
import { usePersonId } from "./unsent-text"
import { usePageAccess, useRcaAction } from "./use-page-access"
import {
  useNextFocus,
  usePageDiscussion,
  usePageQuestion,
  type PageDiscussion,
  type PageQuestion,
} from "./use-page-discussion"
import { usePageNotes } from "./use-page-notes"
import { usePageReveal } from "./use-page-reveal"

const PageHistory = lazy(guardLoad(() => import("./page-editor/page-history")))

function PageHistoryView({
  observation,
  canRestore,
  onClose,
}: {
  observation: Observation
  canRestore: boolean
  onClose: () => void
}) {
  return (
    <div className={cn(columnClass, "gap-6")}>
      <h1 className={titleType}>{plainTitle(observation.title)}</h1>
      <EditorBoundary subject="the version history">
        <Suspense fallback={<BlocksSkeleton />}>
          <PageHistory
            observation={observation}
            canRestore={canRestore}
            onClose={onClose}
          />
        </Suspense>
      </EditorBoundary>
    </div>
  )
}

type HeadingProps = {
  headingId: string
  headingRef: RefObject<HTMLHeadingElement | null>
  threadHome: ReturnType<typeof useThreadHome>
}

function DiscussionDock({
  envelope,
  threads,
  hidden,
  canAdd,
  discussion,
  question,
  place,
  headingId,
  headingRef,
  threadHome,
}: HeadingProps & {
  envelope: ObservationEnvelope
  threads: readonly ThreadWithMessages[]
  hidden: boolean
  canAdd: boolean
  discussion: PageDiscussion
  question: PageQuestion
  place: ReturnType<typeof useFeedKeeper>
}) {
  const { observation, permissions, folder } = envelope
  const { focusedThreadId, placement } = discussion
  return (
    <DiscussionPanel
      isPrivate={folder.personal}
      hidden={hidden}
      headingId={headingId}
      headingRef={headingRef}
      thread={
        discussion.threadInPanel === undefined
          ? null
          : {
              home: threadHome,
              fillsScreen: placement.at === "phone",
              onBack: discussion.backFromThread,
            }
      }
      list={{
        observationId: observation.id,
        chatId: envelope.chat_id,
        threads,
        shown: focusedThreadId === undefined,
        beside: discussion.threadBeside,
        placement,
        onOpen: discussion.openThread,
      }}
      onClose={discussion.close}
    >
      <ObservationDiscussion
        observation={observation}
        folderTitle={folder.title}
        personal={folder.personal}
        canAdd={canAdd}
        canEdit={permissions.edit}
        focusedThreadId={focusedThreadId}
        place={place}
        draft={question.draft}
        composerFocus={question.composerFocus}
        about={question.about}
        onAboutRemoved={question.onAboutRemoved}
        onShowBlock={discussion.onShowBlock}
        onAdded={discussion.onAdded}
        onOpenThread={discussion.openThread}
        onHoverThread={discussion.setHoveredThread}
        onShowWords={discussion.showWords}
      />
    </DiscussionPanel>
  )
}

function ThreadDock({
  observation,
  blocks,
  thread,
  hidden,
  canAdd,
  canEdit,
  discussion,
  onKept,
  onClose,
  headingId,
  headingRef,
  threadHome,
}: HeadingProps & {
  observation: Observation
  blocks: readonly Block[]
  thread: NonNullable<PageDiscussion["thread"]>
  hidden: boolean
  canAdd: boolean
  canEdit: boolean
  discussion: PageDiscussion
  onKept: (runId: string) => void
  onClose: () => void
}) {
  const block = blocks.find(({ id }) => id === discussion.openedBlockId)
  const { onAdded } = discussion
  const replyTools = useCallback(
    (message: Message) =>
      canAdd ? (
        <AddToPage
          observationId={observation.id}
          message={message}
          canEdit={canEdit}
          onAdded={onAdded}
        />
      ) : null,
    [canAdd, canEdit, observation.id, onAdded]
  )
  return (
    <KeptAnswerContext value={onKept}>
      <ReplyToolsContext value={replyTools}>
        <OpenThread
          {...thread}
          place={{
            kind: "observation",
            observationId: observation.id,
            ...thread,
          }}
          placement={discussion.threadPlacement}
          hidden={hidden}
          parentLabel={plainTitle(observation.title)}
          quote={block === undefined ? null : <BlockQuote block={block} />}
          card={{
            home: threadHome,
            back: {
              label: "Back to discussion",
              onBack: discussion.backFromThread,
            },
            headingId,
            headingRef,
          }}
          onClose={onClose}
        />
      </ReplyToolsContext>
    </KeptAnswerContext>
  )
}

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
  const { observation } = envelope
  const blocks = useMemo(() => observation.blocks ?? [], [observation.blocks])
  const access = usePageAccess(envelope)
  const { mode, modes, canWrite, setMode } = access
  const rcaAction = useRcaAction(envelope, () => rca.onOpenChange(true))
  const [historyOpen, setHistoryOpen] = useState(false)
  const [saveSlot, setSaveSlot] = useState<HTMLElement | null>(null)
  const pageRef = useRef<PageHandle>(null)
  const threadHome = useThreadHome()
  const feedPlace = useFeedKeeper(observation.id)
  useObservationLive(observation)
  const { threads } = useThreads(`observation:${observation.id}`)
  const reveal = usePageReveal(observation)
  const notes = usePageNotes(
    observation,
    blocks,
    threads,
    mode === "suggesting"
  )
  const panels = useSidePanels(blocks, rca)
  const focus = useNextFocus()
  const { discussionHeadingRef, moreButtonRef, focusNext } = focus
  const discussion = usePageDiscussion({
    chatId: envelope.chat_id,
    threads,
    focusedThreadId,
    onThreadChange,
    historyOpen,
    panels,
    placedNotes: notes.placedNotes,
    onReveal: reveal.show,
    focus,
  })
  const question = usePageQuestion(panels, discussion)
  const pageRange = useMemo(
    () => ({ from: observation.from, to: observation.to }),
    [observation.from, observation.to]
  )
  const roomAtCursor = useCallback(
    () => pageRef.current?.makeRoom() ?? Promise.resolve(undefined),
    []
  )
  const heading = {
    headingId: useId(),
    headingRef: discussionHeadingRef,
    threadHome,
  }

  function afterSaving(next: () => void) {
    const saved = pageRef.current?.flush() ?? Promise.resolve()
    void saved.then(next)
  }

  function changeMode(next: PageMode) {
    panels.replaceEditor(() => {
      panels.closeEditorAndPicker()
      afterSaving(() => setMode(next))
    })
  }

  function openHistory() {
    panels.replaceEditor(() => {
      panels.closeAllButRca()
      discussion.setIsOpen(false)
      discussion.closeThread()
      afterSaving(() => setHistoryOpen(true))
    })
  }

  const closeHistory = useCallback(() => {
    focusNext("more-button")
    setHistoryOpen(false)
  }, [focusNext])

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
          discussionShown={discussion.isShown && !panels.isAnyOpen}
          threadCount={threads.length}
          discussionButtonRef={focus.discussionButtonRef}
          onToggleDiscussion={discussion.toggle}
          onOpenHistory={openHistory}
          onMove={() => panels.setMoving(true)}
          moreButtonRef={moreButtonRef}
          rca={rcaAction}
        />
      )}
      <PageRangeContext value={pageRange}>
        {historyOpen ? (
          <PageHistoryView
            observation={observation}
            canRestore={canWrite}
            onClose={closeHistory}
          />
        ) : null}
        <PageColumn
          pageRef={pageRef}
          envelope={envelope}
          blocks={blocks}
          hidden={historyOpen}
          access={access}
          notes={notes}
          panels={panels}
          discussion={discussion}
          reveal={reveal}
          saveSlot={saveSlot}
          onAsk={question.ask}
        />
      </PageRangeContext>
      {discussion.isShown && !historyOpen ? (
        <DiscussionDock
          {...heading}
          envelope={envelope}
          threads={threads}
          hidden={panels.isAnyOpen}
          canAdd={access.canAdd}
          discussion={discussion}
          question={question}
          place={feedPlace}
        />
      ) : null}
      {discussion.thread === null ? null : (
        <ThreadDock
          {...heading}
          observation={observation}
          blocks={blocks}
          thread={discussion.thread}
          hidden={panels.isAnyOpen}
          canAdd={access.canAdd}
          canEdit={envelope.permissions.edit}
          discussion={discussion}
          onKept={reveal.showKeptRun}
          onClose={() => onThreadChange(null)}
        />
      )}
      <SidePanels
        envelope={envelope}
        blocks={blocks}
        panels={panels}
        rca={rca}
        trigger={moreButtonRef}
        findPlace={roomAtCursor}
        onAdded={reveal.added}
        onShowBlock={discussion.onShowBlock}
      />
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
