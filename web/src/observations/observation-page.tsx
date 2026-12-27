import { useCallback, useEffect, useMemo, useRef, useState } from "react"
import { useQuery } from "@tanstack/react-query"
import { Link } from "@tanstack/react-router"

import { loadProblemText } from "@/api/errors"
import { OpenThread } from "@/chat/thread/open-thread"
import { useThreadPlacement } from "@/chat/thread/thread-placement"
import { useThreads, type ThreadWithMessages } from "@/comments/thread-queries"
import { editWidth, opensByDefault } from "@/components/dock/card-width"
import { rightPanelMin } from "@/components/dock/panel-width"
import { LoadProblem } from "@/components/load-problem"
import { buttonVariants } from "@/components/ui/button"
import { Skeleton } from "@/components/ui/skeleton"
import { couldNotLoad } from "@/lib/copy"
import { useDocumentTitle } from "@/lib/document-title"
import { useFeedKeeper } from "@/lib/feed-place"
import { observationsLink } from "@/lib/links"
import { cn } from "@/lib/utils"
import { RcaPanel } from "@/rca/rca-panel"
import { rcasQuery } from "@/rca/queries"

import { AddBlockRow } from "./add-block-row"
import {
  BlockEditorContext,
  BlockEditorDock,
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
import { observationIsMissing } from "./errors"
import { FollowUps } from "./follow-ups"
import { MovePanel } from "./move-panel"
import { ObservationDiscussion } from "./observation-discussion"
import { ObservationHeader, ObservationTitle } from "./observation-header"
import type { RcaAction } from "./observation-menu"
import { ObservationPanel } from "./observation-panel"
import { ObservationTimeline } from "./observation-timeline"
import { panelHiddenByChoice, rememberPanelHidden } from "./panel-preference"
import {
  useObservation,
  useObservationLive,
  type ObservationEnvelope,
} from "./queries"
import { plainTitle } from "@/comments/plain-title"

const columnClass = "flex w-full flex-col gap-8"

function ObservationSkeleton() {
  return (
    <div aria-busy="true" className={columnClass}>
      <Skeleton className="h-7 w-1/2" />
      <div className="flex flex-col gap-6">
        {[0, 1, 2].map((row) => (
          <Skeleton key={row} className="h-40 rounded-card" />
        ))}
      </div>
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
  const [panelShown, setShown] = useState(
    () => opensByDefault(window.innerWidth) && !panelHiddenByChoice()
  )
  const setPanelShown = useCallback((shown: boolean) => {
    rememberPanelHidden(!shown)
    setShown(shown)
  }, [])
  const [moving, setMoving] = useState(false)
  const [picking, setPicking] = useState(false)
  const [editing, setEditing] = useState<BlockEditRequest | null>(null)
  const [editorKey, setEditorKey] = useState(0)
  const replaceGuard = useRef<ReplaceGuard | null>(null)
  const [reveal, setReveal] = useState<Reveal | null>(null)
  const [footerSlot, setFooterSlot] = useState<HTMLDivElement | null>(null)
  const toggleRef = useRef<HTMLButtonElement>(null)
  const headingRef = useRef<HTMLHeadingElement>(null)
  const moreButton = useRef<HTMLButtonElement>(null)
  const focusAfterToggle = useRef<"toggle" | "heading" | null>(null)
  useObservationLive(observation)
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
  const replaceEditor = useCallback((replace: () => void) => {
    if (replaceGuard.current === null) replace()
    else replaceGuard.current(replace)
  }, [])
  const blockEditor = useMemo(
    () => ({
      open: (request: BlockEditRequest) => {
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
      canSuggest: permissions.comment,
    }),
    [permissions.comment, editing, replaceEditor]
  )
  const closeEditor = useCallback(() => setEditing(null), [])
  const closeInspect = inspect.close
  const setRcaOpen = rca.onOpenChange
  const savedFromEditor = useCallback(
    (blockId: string) => {
      setEditing(null)
      closeInspect()
      setPanelShown(true)
      setReveal({ id: blockId, focus: true })
    },
    [closeInspect, setPanelShown]
  )

  useEffect(() => {
    const target = focusAfterToggle.current
    focusAfterToggle.current = null
    if (target === "toggle") toggleRef.current?.focus()
    if (target === "heading") headingRef.current?.focus()
  }, [panelShown])

  const revealed = useCallback(() => setReveal(null), [])
  const added = useCallback(
    (blockId: string) => setReveal({ id: blockId, focus: true }),
    []
  )
  const showBlock = useCallback(
    (blockId: string, focus: boolean) =>
      replaceEditor(() => {
        setEditing(null)
        setPicking(false)
        setMoving(false)
        closeInspect()
        setRcaOpen(false)
        setPanelShown(true)
        setReveal({ id: blockId, focus })
      }),
    [replaceEditor, closeInspect, setRcaOpen, setPanelShown]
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
      if (blockId !== null && blockId !== undefined) {
        setReveal({ id: blockId, focus: false })
      }
      onThreadChange(threadId)
    },
    [threads, onThreadChange]
  )

  function onToggle() {
    if (panelShown) {
      focusAfterToggle.current = "toggle"
      setPanelShown(false)
      return
    }
    focusAfterToggle.current = "heading"
    setPanelShown(true)
  }

  function onClosePane() {
    focusAfterToggle.current = "toggle"
    setPanelShown(false)
  }

  const otherPanels =
    editing !== null
      ? [editWidth.min]
      : panelShown || inspecting || rca.open || moving
        ? [rightPanelMin]
        : []
  const placement = useThreadPlacement({ otherPanels })
  const feedPlace = useFeedKeeper(observation.id)
  const [comment, setComment] = useState("")
  const thread =
    chatId === null || focusedThreadId === undefined
      ? null
      : {
          chatId,
          threadId: focusedThreadId,
          place: {
            kind: "observation" as const,
            observationId: observation.id,
            chatId,
            threadId: focusedThreadId,
          },
          parentLabel: plainTitle(observation.title),
          quote:
            openBlock === undefined ? null : <BlockQuote block={openBlock} />,
        }

  return (
    <>
      {thread === null || placement.at === "beside" ? (
        <>
          <ObservationHeader
            panel={{ shown: panelShown, onToggle, toggleRef }}
          />
          <ObservationDiscussion
            observation={observation}
            folderTitle={envelope.folder.title}
            personal={isPrivate}
            canAdd={canAdd}
            canEdit={permissions.edit}
            focusedThreadId={focusedThreadId}
            onShowBlock={onShowBlock}
            onAdded={addedFromDiscussion}
            onOpenThread={openThread}
            onHoverThread={setHoveredThread}
            place={feedPlace}
            draft={{ value: comment, onChange: setComment }}
          />
        </>
      ) : null}
      {thread === null ? null : (
        <OpenThread
          {...thread}
          placement={placement}
          panel={{ label: "Observation", shown: panelShown, onToggle }}
          onClose={() => onThreadChange(null)}
        />
      )}
      {panelShown ? (
        <ObservationPanel
          observation={observation}
          onMove={() => setMoving(true)}
          moreButtonRef={moreButton}
          rca={rcaAction}
          hidden={
            rca.open || moving || picking || inspecting || editing !== null
          }
          headingRef={headingRef}
          footerRef={setFooterSlot}
          onClose={onClosePane}
        >
          <ObservationTitle envelope={envelope} />
          <ObservationTimeline
            observation={observation}
            onShowBlock={onShowBlock}
          />
          <BlockEditorContext value={canAdd ? blockEditor : null}>
            <PageRangeContext value={pageRange}>
              <BlockInspectContext value={inspect.context}>
                <BlockList
                  observation={observation}
                  blocks={blocks}
                  canAdd={canAdd}
                  canComment={permissions.comment}
                  reveal={reveal}
                  onRevealed={revealed}
                  onAdded={added}
                  footerSlot={footerSlot}
                  threads={threadsByBlock}
                  highlightedBlockId={highlightedBlockId}
                  onOpenThread={openThread}
                />
              </BlockInspectContext>
            </PageRangeContext>
            {canAdd ? (
              <AddBlockRow
                observation={observation}
                blocks={blocks}
                canEdit={permissions.edit}
                picking={picking}
                onPickingChange={(next) => {
                  if (!next) setPicking(false)
                  else {
                    replaceEditor(() => {
                      setEditing(null)
                      setPicking(true)
                    })
                  }
                }}
                onAdded={added}
              />
            ) : null}
          </BlockEditorContext>
          <FollowUps
            observationId={observation.id}
            canEdit={permissions.edit}
          />
        </ObservationPanel>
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
