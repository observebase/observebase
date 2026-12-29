import { lazy, Suspense, useEffect, useMemo, type ReactNode } from "react"
import { useNavigate } from "@tanstack/react-router"
import {
  LayoutDashboardIcon,
  MessageSquarePlusIcon,
  MoreHorizontalIcon,
  PencilIcon,
  SnowflakeIcon,
  Trash2Icon,
} from "lucide-react"
import { toast } from "sonner"

import { CanvasHostProvider } from "@/comments/canvas-host"
import type { ThreadWithMessages } from "@/comments/thread-queries"
import { Button } from "@/components/ui/button"
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu"
import { openKeyDraft } from "@/dashboards/canvas-tools"
import type { MenuItem } from "@/dashboards/panel-menu"
import { dashboardLink } from "@/lib/links"
import { guardLoad } from "@/panels/renderer-load"
import { cn } from "@/lib/utils"
import { isRowPanel } from "@/spec"

import { panelBlockBody } from "./blocks/block-data"
import { PanelBlock } from "./blocks/panel-block"
import { RunBlock } from "./blocks/run-block"
import { SnapshotBlock } from "./blocks/snapshot-block"
import {
  addProblemText,
  blockHeight,
  blockRows,
  blockTitle,
  rowGridClass,
  spanClass,
} from "./block-rows"
import { BlockThreadMarker } from "./block-thread-marker"
import { blockWriteProblem } from "./errors"
import { FindingHeader, headerBlocks } from "./finding-header"
import { makeDashboardProblem } from "./make-dashboard-problem"
import { suggestionKey } from "./margin/margin-notes"
import { useMarginStore } from "./margin/margin-store"
import { takesBlockComments, useObservationCanvas } from "./observation-canvas"
import {
  useAddBlock,
  useMakeDashboard,
  type Block,
  type Observation,
} from "./queries"
import { isRemoval, removalClass } from "./removal-look"
import { RequestedBlock } from "./requested-block"
import { sectionId } from "./section-id"
import { startSuggestion, useSuggesting } from "./suggesting"
import { useSuggestChange } from "./suggestion-queries"
import { TextBlock } from "./text-block"
import { changeDraftKey, usePersonId, useUnsent } from "./unsent-text"
import { WholeBlockCanvas } from "./whole-block-canvas"

const loadDraft = guardLoad(() => import("./page-editor/suggestion-draft"))
const SuggestionDraft = lazy(loadDraft)

export type Reveal = { id: string; focus: boolean }

type Props = {
  observation: Observation
  blocks: readonly Block[]
  canAdd: boolean
  canComment: boolean
  onlyYou: boolean
  reveal: Reveal | null
  onRevealed: () => void
  onAdded: (blockId: string) => void
  threads: ReadonlyMap<string, readonly ThreadWithMessages[]>
  highlightedBlockId: string | null
  onOpenThread: (threadId: string) => void
}

const blocksListId = "observation-blocks"

const noActions: readonly MenuItem[] = []

const noThreads: readonly ThreadWithMessages[] = []

function prefersReducedMotion(): boolean {
  return window.matchMedia("(prefers-reduced-motion: reduce)").matches
}

function focusBlock(blockId: string, focus: boolean) {
  const section = document.getElementById(sectionId(blockId))
  if (section === null) return
  section.scrollIntoView({
    block: "start",
    behavior: prefersReducedMotion() ? "auto" : "smooth",
  })
  if (focus) section.focus({ preventScroll: true })
}

function focusBlocks() {
  document.getElementById(blocksListId)?.focus()
}

export function showsPanelMenu(block: Block): boolean {
  if (block.kind !== "panel") return false
  const body = panelBlockBody(block)
  return body !== null && !isRowPanel(body.panel)
}

export function commentAction(block: Block): MenuItem {
  return {
    id: "comment",
    label: "Comment",
    icon: <MessageSquarePlusIcon aria-hidden="true" />,
    onSelect: () => openKeyDraft(block.id, "comment"),
  }
}

export function takesMenuComment(block: Block, onCanvas: boolean): boolean {
  return onCanvas && block.kind !== "panel" && block.kind !== "text"
}

function useBlockActions({
  observation,
  block,
  canAdd,
  onCanvas,
  onAdded,
}: {
  observation: Observation
  block: Block
  canAdd: boolean
  onCanvas: boolean
  onAdded: (blockId: string) => void
}): MenuItem[] {
  const { canSuggest } = useSuggesting()
  const personId = usePersonId()
  const suggest = useSuggestChange(observation.id)
  const freeze = useAddBlock(observation.id)
  const make = useMakeDashboard({
    observationId: observation.id,
    blockId: block.id,
  })
  const navigate = useNavigate()
  const actions: MenuItem[] = []
  if (takesMenuComment(block, onCanvas)) actions.push(commentAction(block))
  if (canSuggest && block.state === "live") {
    if (block.kind === "text") {
      actions.push({
        id: "suggest-change",
        label: "Suggest a change",
        icon: <PencilIcon aria-hidden="true" />,
        onSelect: () => startSuggestion(block, personId),
      })
    }
    actions.push({
      id: "suggest-removal",
      label: "Suggest removing",
      icon: <Trash2Icon aria-hidden="true" />,
      disabled: suggest.isPending,
      onSelect: () =>
        suggest.mutate(
          { blockId: block.id, version: block.version, action: "remove" },
          {
            onSuccess: ({ id }) =>
              useMarginStore.getState().show(suggestionKey(id)),
            onError: (error) => toast.error(blockWriteProblem(error).text),
          }
        ),
    })
  }
  if (block.kind !== "panel" || block.state !== "live") return actions

  if (canAdd) {
    actions.push({
      id: "freeze",
      label: "Freeze as snapshot",
      icon: <SnowflakeIcon aria-hidden="true" />,
      disabled: freeze.isPending,
      onSelect: () =>
        freeze.mutate(
          {
            kind: "snapshot",
            from_block_id: block.id,
            position: block.position + 1,
          },
          {
            onSuccess: (added) => onAdded(added.block.id),
            onError: (error) => toast.error(addProblemText(error)),
          }
        ),
    })
  }
  actions.push({
    id: "make-dashboard",
    label: "Make a dashboard",
    icon: <LayoutDashboardIcon aria-hidden="true" />,
    disabled: make.isPending,
    onSelect: () =>
      make.mutate(undefined, {
        onSuccess: (saved) =>
          void navigate(
            dashboardLink(saved.dashboard.id, saved.dashboard.title)
          ),
        onError: (error) => toast.error(makeDashboardProblem(error, [block])),
      }),
  })
  return actions
}

function BlockMenu({ actions }: { actions: readonly MenuItem[] }) {
  if (actions.length === 0) return null
  return (
    <DropdownMenu>
      <DropdownMenuTrigger
        render={<Button size="icon-sm" aria-label="Block actions" />}
      >
        <MoreHorizontalIcon aria-hidden="true" />
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end" className="min-w-48">
        {actions.map((action) => (
          <DropdownMenuItem
            key={action.id}
            disabled={action.disabled ?? false}
            onClick={action.onSelect}
          >
            {action.icon}
            {action.label}
          </DropdownMenuItem>
        ))}
      </DropdownMenuContent>
    </DropdownMenu>
  )
}

export function BlockBody({
  block,
  blocks,
  headers,
  onCanvas,
  panelActions = noActions,
  onCite = (id) => focusBlock(id, true),
}: {
  block: Block
  blocks: readonly Block[]
  headers: ReturnType<typeof headerBlocks>
  onCanvas: boolean
  panelActions?: readonly MenuItem[]
  onCite?: (blockId: string) => void
}): ReactNode {
  const height = blockHeight(block)
  switch (block.kind) {
    case "text": {
      const header = headers.get(block.id)
      return (
        <>
          {header === undefined ? null : <FindingHeader finding={header} />}
          <TextBlock block={block} onCanvas={onCanvas} />
        </>
      )
    }
    case "panel":
      return (
        <PanelBlock
          block={block}
          height={height}
          onCanvas={onCanvas}
          actions={panelActions}
        />
      )
    case "snapshot":
      return (
        <WholeBlockCanvas block={block} onCanvas={onCanvas}>
          <SnapshotBlock block={block} height={height} />
        </WholeBlockCanvas>
      )
    case "run":
      return (
        <WholeBlockCanvas block={block} onCanvas={onCanvas}>
          <RunBlock block={block} blocks={blocks} onCite={onCite} />
        </WholeBlockCanvas>
      )
  }
}

export function ReadBlock({
  block,
  blocks,
  headers,
}: {
  block: Block
  blocks: readonly Block[]
  headers: ReturnType<typeof headerBlocks>
}) {
  return (
    <section
      id={sectionId(block.id)}
      aria-label={blockTitle(block)}
      tabIndex={-1}
      className="min-w-0 rounded-card outline-none"
    >
      <BlockBody
        block={block}
        blocks={blocks}
        headers={headers}
        onCanvas={false}
      />
    </section>
  )
}

function BlockSection({
  observation,
  block,
  blocks,
  headers,
  canAdd,
  onCanvas,
  onAdded,
  threads,
  highlighted,
  onOpenThread,
}: {
  observation: Observation
  block: Block
  blocks: readonly Block[]
  headers: ReturnType<typeof headerBlocks>
  canAdd: boolean
  onCanvas: boolean
  onAdded: (blockId: string) => void
  threads: readonly ThreadWithMessages[]
  highlighted: boolean
  onOpenThread: (threadId: string) => void
}) {
  const actions = useBlockActions({
    observation,
    block,
    canAdd,
    onCanvas,
    onAdded,
  })
  const { canSuggest, shown } = useSuggesting()
  const personId = usePersonId()
  const hasDraft = useUnsent(
    (state) => state.drafts[changeDraftKey(personId, block.id)] !== undefined
  )
  const takesDraft =
    canSuggest && block.kind === "text" && block.state === "live"
  const words = (
    <BlockBody
      block={block}
      blocks={blocks}
      headers={headers}
      onCanvas={onCanvas}
      panelActions={actions}
    />
  )
  const body =
    takesDraft && hasDraft ? (
      <Suspense fallback={words}>
        <SuggestionDraft block={block} />
      </Suspense>
    ) : (
      words
    )
  return (
    <section
      id={sectionId(block.id)}
      data-block-id={block.id}
      aria-label={blockTitle(block)}
      tabIndex={onCanvas && block.kind !== "panel" ? 0 : -1}
      data-highlighted={highlighted ? "" : undefined}
      data-removal={isRemoval(shown.get(block.id))}
      className={`group/block relative min-w-0 rounded-card outline-none focus-visible:ring-2 focus-visible:ring-ring data-[highlighted]:bg-selection data-[highlighted]:ring-4 data-[highlighted]:ring-selection ${removalClass} ${spanClass[block.width]}`}
      onKeyDown={(event) => {
        if (!takesDraft || event.key !== "Enter") return
        if (event.target !== event.currentTarget) return
        event.preventDefault()
        startSuggestion(block, personId)
      }}
    >
      <BlockThreadMarker
        title={blockTitle(block)}
        threads={threads}
        highlighted={highlighted}
        onOpen={onOpenThread}
      />
      {showsPanelMenu(block) ? null : (
        <div
          className={cn(
            blockToolbarClass,
            block.kind === "text" && "-top-7 right-14"
          )}
        >
          <BlockMenu actions={actions} />
        </div>
      )}
      {block.state === "requested" ? (
        <RequestedBlock
          block={block}
          onKept={() => focusBlock(block.id, true)}
          onDiscarded={focusBlocks}
        >
          {body}
        </RequestedBlock>
      ) : (
        body
      )}
    </section>
  )
}

const blockToolbarClass =
  "pointer-events-none absolute top-1.5 right-1.5 z-10 flex items-center gap-0.5 rounded-control border border-border bg-background p-0.5 opacity-0 empty:hidden group-focus-within/block:pointer-events-auto group-focus-within/block:opacity-100 group-hover/block:pointer-events-auto group-hover/block:opacity-100 has-aria-expanded:pointer-events-auto has-aria-expanded:opacity-100"

export function BlockList({
  observation,
  blocks,
  canAdd,
  canComment,
  onlyYou,
  reveal,
  onRevealed,
  onAdded,
  threads,
  highlightedBlockId,
  onOpenThread,
}: Props) {
  const headers = useMemo(
    () => headerBlocks(blocks, observation.findings),
    [blocks, observation.findings]
  )
  const canvasHost = useObservationCanvas({
    observationId: observation.id,
    blocks,
    canComment,
    onlyYou,
    arranging: false,
    onOpenThread,
  })

  const { canSuggest } = useSuggesting()
  useEffect(() => {
    if (canSuggest) loadDraft().catch(() => undefined)
  }, [canSuggest])

  useEffect(() => {
    if (reveal === null) return
    if (!blocks.some((block) => block.id === reveal.id)) return
    focusBlock(reveal.id, reveal.focus)
    onRevealed()
  }, [reveal, blocks, onRevealed])

  if (blocks.length === 0) {
    return (
      <p
        id={blocksListId}
        tabIndex={-1}
        className="text-13 text-muted-foreground outline-none"
      >
        No blocks yet
      </p>
    )
  }

  return (
    <CanvasHostProvider value={canvasHost}>
      <ol
        id={blocksListId}
        aria-label="Blocks"
        tabIndex={-1}
        className="flex flex-col gap-6 outline-none"
      >
        {blockRows(blocks).map((row) => (
          <li key={row.key} className="@container">
            <div className={rowGridClass}>
              {row.blocks.map((block) => (
                <BlockSection
                  key={block.id}
                  observation={observation}
                  block={block}
                  blocks={blocks}
                  headers={headers}
                  canAdd={canAdd}
                  onCanvas={takesBlockComments(block, canComment)}
                  onAdded={onAdded}
                  threads={threads.get(block.id) ?? noThreads}
                  highlighted={highlightedBlockId === block.id}
                  onOpenThread={onOpenThread}
                />
              ))}
            </div>
          </li>
        ))}
      </ol>
    </CanvasHostProvider>
  )
}
