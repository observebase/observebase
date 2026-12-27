import { useEffect, useMemo, useRef, useState, type ReactNode } from "react"
import { createPortal } from "react-dom"
import { useNavigate } from "@tanstack/react-router"
import {
  ArrowDownIcon,
  ArrowUpIcon,
  LayoutDashboardIcon,
  MoreHorizontalIcon,
  MoveHorizontalIcon,
  MoveVerticalIcon,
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
import { CanvasTools } from "@/dashboards/canvas-tools"
import { HeldDraft } from "@/dashboards/held-draft"
import type { MenuItem } from "@/dashboards/panel-menu"
import { dashboardLink } from "@/lib/links"
import { cn } from "@/lib/utils"
import { isRowPanel } from "@/spec"

import { addBlockRowId, useFreezeBlock } from "./add-block-row"
import {
  ArrangeAnnouncer,
  ArrangeHandle,
  DropBar,
  ResizeGrip,
} from "./arrange-handles"
import { panelBlockBody } from "./blocks/block-data"
import { PanelBlock } from "./blocks/panel-block"
import { RunBlock } from "./blocks/run-block"
import { SnapshotBlock } from "./blocks/snapshot-block"
import {
  blockHeight,
  blockRows,
  blockTitle,
  hasHeight,
  holdsAgentOutput,
  nextBlockId,
  rowGridClass,
  spanClass,
  widthSteps,
  type BlockWidth,
} from "./block-rows"
import { BlockThreadMarker } from "./block-thread-marker"
import { blockWriteProblem } from "./errors"
import { FindingHeader, headerBlocks } from "./finding-header"
import {
  useMakeDashboard,
  useRemoveBlock,
  type Block,
  type Observation,
} from "./queries"
import { takesBlockComments, useObservationCanvas } from "./observation-canvas"
import { makeDashboardProblem } from "./make-dashboard-problem"
import { RemoveBlockDialog } from "./remove-block-dialog"
import { RequestedBlock } from "./requested-block"
import { TextBlock } from "./text-block"
import { useArrange, type Arrange } from "./use-arrange"
import { WholeBlockCanvas } from "./whole-block-canvas"

export type Reveal = { id: string; focus: boolean }

type Props = {
  observation: Observation
  blocks: readonly Block[]
  canAdd: boolean
  canComment: boolean
  reveal: Reveal | null
  onRevealed: () => void
  onAdded: (blockId: string) => void
  footerSlot: HTMLElement | null
  threads: ReadonlyMap<string, readonly ThreadWithMessages[]>
  highlightedBlockId: string | null
  onOpenThread: (threadId: string) => void
}

const blocksListId = "observation-blocks"

const noActions: readonly MenuItem[] = []

const noThreads: readonly ThreadWithMessages[] = []

const widthLabels: Record<BlockWidth, string> = {
  third: "Make one third width",
  half: "Make half width",
  two_thirds: "Make two thirds width",
  full: "Make full width",
}

function sectionId(blockId: string): string {
  return `block-${blockId}`
}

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

function focusAfterRemoval(nextId: string | null) {
  const target =
    (nextId === null ? null : document.getElementById(sectionId(nextId))) ??
    document.getElementById(addBlockRowId) ??
    document.getElementById(blocksListId)
  target?.focus()
}

function showsPanelMenu(block: Block): boolean {
  if (block.kind !== "panel") return false
  const body = panelBlockBody(block)
  return body !== null && !isRowPanel(body.panel)
}

function useBlockActions({
  observation,
  block,
  arrange,
  canAdd,
  nextId,
  onAdded,
}: {
  observation: Observation
  block: Block
  arrange: Arrange | null
  canAdd: boolean
  nextId: string | null
  onAdded: (blockId: string) => void
}): { actions: MenuItem[]; dialog: ReactNode } {
  const remove = useRemoveBlock(observation.id)
  const [confirming, setConfirming] = useState(false)
  const freeze = useFreezeBlock(observation.id, {
    onAdded,
    onProblem: (text) => toast.error(text),
  })
  const isLivePanel = block.kind === "panel" && block.state === "live"
  const make = useMakeDashboard({
    observationId: observation.id,
    blockId: block.id,
  })
  const navigate = useNavigate()
  const position = arrange?.blocks.findIndex((b) => b.id === block.id) ?? -1
  const count = arrange?.blocks.length ?? 0

  function removeBlock() {
    remove.mutate(
      { blockId: block.id, version: block.version },
      {
        onSuccess: () => focusAfterRemoval(nextId),
        onError: (error) => toast.error(blockWriteProblem(error).text),
      }
    )
  }

  const actions: MenuItem[] = []
  if (arrange !== null) {
    if (position > 0) {
      actions.push({
        id: "move-up",
        label: "Move up",
        icon: <ArrowUpIcon aria-hidden="true" />,
        onSelect: () => arrange.moveBy(block, -1),
      })
    }
    if (position < count - 1) {
      actions.push({
        id: "move-down",
        label: "Move down",
        icon: <ArrowDownIcon aria-hidden="true" />,
        onSelect: () => arrange.moveBy(block, 1),
      })
    }
    for (const width of widthSteps) {
      if (width === block.width) continue
      actions.push({
        id: `width-${width}`,
        label: widthLabels[width],
        icon: <MoveHorizontalIcon aria-hidden="true" />,
        onSelect: () => arrange.setWidth(block, width),
      })
    }
    if (hasHeight(block) && block.height !== null) {
      actions.push({
        id: "reset-height",
        label: "Reset height",
        icon: <MoveVerticalIcon aria-hidden="true" />,
        onSelect: () => arrange.resetHeight(block),
      })
    }
  }
  if (canAdd && isLivePanel) {
    actions.push({
      id: "freeze",
      label: "Freeze as snapshot",
      icon: <SnowflakeIcon aria-hidden="true" />,
      onSelect: () => freeze.freeze(block),
    })
  }
  if (isLivePanel) {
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
  }
  if (block.allowed_actions.includes("remove")) {
    const asks = holdsAgentOutput(block)
    actions.push({
      id: "delete-block",
      label: "Delete block",
      icon: <Trash2Icon aria-hidden="true" />,
      opensPopup: asks,
      onSelect: () => (asks ? setConfirming(true) : removeBlock()),
    })
  }

  return {
    actions,
    dialog: (
      <RemoveBlockDialog
        title={blockTitle(block)}
        open={confirming}
        onOpenChange={setConfirming}
        onConfirm={removeBlock}
      />
    ),
  }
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

function BlockBody({
  block,
  blocks,
  headers,
  onCanvas,
  panelActions = noActions,
}: {
  block: Block
  blocks: readonly Block[]
  headers: ReturnType<typeof headerBlocks>
  onCanvas: boolean
  panelActions?: readonly MenuItem[]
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
          <RunBlock
            block={block}
            blocks={blocks}
            onCite={(id) => focusBlock(id, true)}
          />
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
  arrange,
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
  arrange: Arrange | null
  canAdd: boolean
  onCanvas: boolean
  onAdded: (blockId: string) => void
  threads: readonly ThreadWithMessages[]
  highlighted: boolean
  onOpenThread: (threadId: string) => void
}) {
  const nextId = nextBlockId(blocks, block.id)
  const { actions, dialog } = useBlockActions({
    observation,
    block,
    arrange,
    canAdd,
    nextId,
    onAdded,
  })
  const hasPanelMenu = showsPanelMenu(block)
  const body = (
    <BlockBody
      block={block}
      blocks={blocks}
      headers={headers}
      onCanvas={onCanvas}
      panelActions={actions}
    />
  )
  const dragged = arrange?.dragging?.id === block.id
  return (
    <section
      id={sectionId(block.id)}
      data-block-id={block.id}
      aria-label={blockTitle(block)}
      tabIndex={onCanvas && block.kind !== "panel" ? 0 : -1}
      data-highlighted={highlighted ? "" : undefined}
      className={`group/block relative min-w-0 rounded-card outline-none focus-visible:ring-2 focus-visible:ring-ring data-[highlighted]:bg-selection data-[highlighted]:ring-4 data-[highlighted]:ring-selection ${spanClass[block.width]} ${dragged ? "opacity-60" : ""}`}
    >
      <BlockThreadMarker
        title={blockTitle(block)}
        threads={threads}
        highlighted={highlighted}
        onOpen={onOpenThread}
      />
      {arrange?.dragging?.drop?.id === block.id ? (
        <DropBar drop={arrange.dragging.drop} />
      ) : null}
      <div
        className={cn(
          blockToolbarClass,
          hasPanelMenu ? "left-1/2 -translate-x-1/2" : "right-1.5"
        )}
      >
        {arrange === null ? null : (
          <ArrangeHandle block={block} arrange={arrange} />
        )}
        {hasPanelMenu ? null : <BlockMenu actions={actions} />}
      </div>
      {dialog}
      {block.state === "requested" ? (
        <RequestedBlock
          block={block}
          onKept={() => focusBlock(block.id, true)}
          onDiscarded={() => focusAfterRemoval(nextId)}
        >
          {body}
        </RequestedBlock>
      ) : (
        body
      )}
      {arrange === null ? null : <ResizeGrip block={block} arrange={arrange} />}
    </section>
  )
}

const blockToolbarClass =
  "pointer-events-none absolute top-1.5 z-10 flex items-center gap-0.5 rounded-control border border-border bg-background p-0.5 opacity-0 empty:hidden group-focus-within/block:pointer-events-auto group-focus-within/block:opacity-100 group-hover/block:pointer-events-auto group-hover/block:opacity-100 has-aria-expanded:pointer-events-auto has-aria-expanded:opacity-100"

export function BlockList({
  observation,
  blocks,
  canAdd,
  canComment,
  reveal,
  onRevealed,
  onAdded,
  footerSlot,
  threads,
  highlightedBlockId,
  onOpenThread,
}: Props) {
  const listRef = useRef<HTMLOListElement>(null)
  const arranging = useArrange({
    observationId: observation.id,
    blocks,
    listRef,
  })
  const headers = useMemo(
    () => headerBlocks(blocks, observation.findings),
    [blocks, observation.findings]
  )
  const canArrange = observation.allowed_actions.includes("update")
  const arrange = canArrange ? arranging : null
  const shown = arrange === null ? blocks : arrange.blocks
  const canvasHost = useObservationCanvas({
    observationId: observation.id,
    blocks,
    canComment,
    arranging: arranging.arranging,
    onOpenThread,
  })

  useEffect(() => {
    if (reveal === null) return
    if (!blocks.some((block) => block.id === reveal.id)) return
    focusBlock(reveal.id, reveal.focus)
    onRevealed()
  }, [reveal, blocks, onRevealed])

  if (blocks.length === 0) {
    return (
      <>
        <p
          id={blocksListId}
          tabIndex={-1}
          className="text-13 text-muted-foreground outline-none"
        >
          No blocks yet
        </p>
        <HeldDraft />
      </>
    )
  }

  return (
    <CanvasHostProvider value={canvasHost}>
      <>
        <ol
          id={blocksListId}
          ref={listRef}
          aria-label="Blocks"
          tabIndex={-1}
          className="flex flex-col gap-6 outline-none"
        >
          {blockRows(shown).map((row) => (
            <li key={row.key} className="@container">
              <div className={rowGridClass}>
                {row.blocks.map((block) => (
                  <BlockSection
                    key={block.id}
                    observation={observation}
                    block={block}
                    blocks={shown}
                    headers={headers}
                    arrange={arrange}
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
        {arrange === null ? null : <ArrangeAnnouncer arrange={arrange} />}
        {footerSlot === null
          ? null
          : createPortal(
              <CanvasTools
                permissions={{ comment: canComment, edit: false }}
                idle={!arranging.arranging}
                pageFooter
              />,
              footerSlot
            )}
      </>
    </CanvasHostProvider>
  )
}
