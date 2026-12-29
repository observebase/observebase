import {
  createContext,
  useCallback,
  useContext,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
} from "react"
import { createPortal } from "react-dom"
import { useNavigate } from "@tanstack/react-router"
import type { Editor } from "@tiptap/core"
import type { Node } from "@tiptap/pm/model"
import { NodeViewWrapper, type NodeViewProps } from "@tiptap/react"
import { LayoutDashboardIcon, SnowflakeIcon } from "lucide-react"
import { toast } from "sonner"

import type { MenuItem } from "@/dashboards/panel-menu"
import { dashboardLink } from "@/lib/links"
import { cn } from "@/lib/utils"

import {
  BlockBody,
  commentAction,
  showsPanelMenu,
  takesMenuComment,
} from "../block-list"
import {
  addProblemText,
  blockTitle,
  hasHeight,
  type BlockWidth,
} from "../block-rows"
import { makeDashboardProblem } from "../make-dashboard-problem"
import { takesBlockComments } from "../observation-canvas"
import { useAddBlock, useMakeDashboard, type Block } from "../queries"
import { isRemoval, removalClass } from "../removal-look"
import { RequestedBlock } from "../requested-block"
import { sectionId } from "../section-id"
import { heightOf, isTextRow, rowIdOf, widthOf } from "./page-rows"
import { usePageScreen } from "./page-screen"
import { useEditorValue } from "./use-editor-value"
import { RowChrome, useRowActions, type RowShape } from "./row-chrome"

type HostOf = (rowId: string) => HTMLElement

export const ObjectHostContext = createContext<HostOf | null>(null)

export function useObjectHosts(): HostOf {
  const [hosts] = useState(() => new Map<string, HTMLElement>())
  return useCallback(
    (rowId) => {
      const host = hosts.get(rowId) ?? document.createElement("div")
      hosts.set(rowId, host)
      return host
    },
    [hosts]
  )
}

export function ObjectSlot({ node }: NodeViewProps) {
  const hostOf = useContext(ObjectHostContext)
  const slot = useRef<HTMLDivElement>(null)
  const id = rowIdOf(node)
  useLayoutEffect(() => {
    if (hostOf !== null) slot.current?.append(hostOf(id))
  }, [hostOf, id])
  return (
    <NodeViewWrapper contentEditable={false}>
      <div ref={slot} />
    </NodeViewWrapper>
  )
}

function objectsIn(doc: Node): readonly Node[] {
  return doc.children
    .filter((row) => !isTextRow(row))
    .toSorted((a, b) => rowIdOf(a).localeCompare(rowIdOf(b)))
}

function useObjects(editor: Editor): readonly Node[] {
  const [objects, setObjects] = useState(() => objectsIn(editor.state.doc))
  const doc = useEditorValue(editor, (state) => state.doc)
  const now = objectsIn(doc)
  const isSame =
    now.length === objects.length &&
    now.every((row, index) => objects[index]?.eq(row) === true)
  if (!isSame) setObjects(now)
  return isSame ? objects : now
}

export function ObjectRows({
  editor,
  hostOf,
}: {
  editor: Editor
  hostOf: HostOf
}) {
  const { view } = usePageScreen()
  return useObjects(editor).map((node) => {
    const id = rowIdOf(node)
    const block = view.blocks.get(id)
    return block === undefined
      ? null
      : createPortal(
          <ObjectRowContent
            rowId={id}
            block={block}
            width={widthOf(node)}
            height={heightOf(node)}
          />,
          hostOf(id),
          id
        )
  })
}

function useObjectActions(rowId: string, block: Block): MenuItem[] {
  const { observation, page, canComment, showBlock } = usePageScreen()
  const add = useAddBlock(observation.id)
  const make = useMakeDashboard({
    observationId: observation.id,
    blockId: block.id,
  })
  const navigate = useNavigate()
  if (takesMenuComment(block, takesBlockComments(block, canComment))) {
    return [commentAction(block)]
  }
  if (block.kind !== "panel" || block.state !== "live") return []

  async function freeze() {
    const position = await page.session.positionAfter(rowId)
    add.mutate(
      { kind: "snapshot", from_block_id: block.id, position },
      {
        onSuccess: (added) => showBlock(added.block.id, true),
        onError: (error) => toast.error(addProblemText(error)),
      }
    )
  }

  return [
    {
      id: "freeze",
      label: "Freeze as snapshot",
      icon: <SnowflakeIcon aria-hidden="true" />,
      disabled: add.isPending,
      onSelect: () => void freeze(),
    },
    {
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
    },
  ]
}

function ObjectRowContent({
  rowId,
  block,
  width,
  height,
}: {
  rowId: string
  block: Block
  width: BlockWidth
  height: number | null
}) {
  const {
    observation,
    page,
    headers,
    highlightedBlockId,
    canComment,
    suggestions,
    showBlock,
  } = usePageScreen()
  const title = blockTitle(block)
  const row: RowShape = {
    id: rowId,
    title,
    width,
    height,
    hasHeight: hasHeight(block),
  }
  const actions = useRowActions(row, {
    more: useObjectActions(rowId, block),
    canRemove: block.allowed_actions.includes("remove"),
  })
  const hasPanelMenu = showsPanelMenu(block)
  const onCanvas = takesBlockComments(block, canComment)
  const shaped = useMemo(
    () => ({ ...block, width, height }),
    [block, width, height]
  )
  const body = (
    <BlockBody
      block={shaped}
      blocks={observation.blocks ?? []}
      headers={headers}
      onCanvas={onCanvas}
      panelActions={actions}
      onCite={(id) => showBlock(id, true)}
    />
  )
  return (
    <section
      id={sectionId(block.id)}
      data-block-id={block.id}
      aria-label={title}
      tabIndex={onCanvas && block.kind !== "panel" ? 0 : -1}
      data-highlighted={highlightedBlockId === block.id ? "" : undefined}
      data-removal={isRemoval(suggestions.get(block.id))}
      className={cn(
        "group/block relative min-w-0 rounded-card outline-none focus-visible:ring-2 focus-visible:ring-ring data-[highlighted]:bg-selection data-[highlighted]:ring-4 data-[highlighted]:ring-selection",
        removalClass
      )}
    >
      <RowChrome
        row={row}
        blockId={block.id}
        actions={hasPanelMenu ? null : actions}
        toolbar={hasPanelMenu ? "top" : "corner"}
      />
      {block.state === "requested" ? (
        <RequestedBlock
          block={block}
          onKept={() => showBlock(block.id, true)}
          onDiscarded={() => page.session.editor.view.focus()}
        >
          {body}
        </RequestedBlock>
      ) : (
        body
      )}
    </section>
  )
}
