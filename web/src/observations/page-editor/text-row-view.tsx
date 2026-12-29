import { useId, useRef, useState, type RefObject } from "react"
import {
  NodeViewContent,
  NodeViewWrapper,
  type NodeViewProps,
} from "@tiptap/react"
import { PencilIcon } from "lucide-react"

import { AnswerMarkdown } from "@/answers/answer-markdown"
import { blockSurfaceId } from "@/comments/canvas-host"
import { CanvasSpots } from "@/comments/canvas-spots"
import { Button } from "@/components/ui/button"
import { Textarea } from "@/components/ui/textarea"
import { cn } from "@/lib/utils"

import { blockTitle } from "../block-rows"
import { FindingHeader } from "../finding-header"
import { takesBlockComments } from "../observation-canvas"
import type { Block } from "../queries"
import { isRemoval, removalClass } from "../removal-look"
import { sectionId } from "../section-id"
import { caretNear } from "./page-commands"
import { heightOf, isBlank, rowIdOf, widthOf } from "./page-rows"
import { usePageScreen } from "./page-screen"
import { RowChrome, useRowActions, type RowShape } from "./row-chrome"
import { RowProblemNotice } from "./row-problem"
import { textRowTitle } from "./row-title"
import { useTableActions } from "./table-actions"
import { textClass } from "./text-class"

function CommentSpots({
  block,
  surfaceRef,
}: {
  block: Block
  surfaceRef: RefObject<HTMLDivElement | null>
}) {
  return (
    <CanvasSpots
      owner={{
        ownerId: block.id,
        surfaceId: blockSurfaceId(block.id),
        copy: false,
      }}
      panelTitle={blockTitle(block)}
      surfaceRef={surfaceRef}
    />
  )
}

export function TextRowView({ node }: NodeViewProps) {
  const { page, view, headers, highlightedBlockId, canComment, suggestions } =
    usePageScreen()
  const surfaceRef = useRef<HTMLDivElement>(null)
  const id = rowIdOf(node)
  const block = view.blocks.get(id)
  const row: RowShape = {
    id,
    title: textRowTitle(node),
    width: widthOf(node),
    height: heightOf(node),
    hasHeight: false,
  }
  const actions = useRowActions(row, {
    more: useTableActions(page.session.editor, id),
    canRemove: true,
  })
  const problem = view.problems.get(id)
  const header = block === undefined ? undefined : headers.get(block.id)
  return (
    <NodeViewWrapper
      {...(block === undefined
        ? {}
        : { id: sectionId(block.id), "data-block-id": block.id })}
      data-highlighted={
        block !== undefined && highlightedBlockId === block.id ? "" : undefined
      }
      data-removal={
        block === undefined ? undefined : isRemoval(suggestions.get(block.id))
      }
      className={cn(
        "group/block relative min-w-0 rounded-card data-[highlighted]:bg-selection data-[highlighted]:ring-4 data-[highlighted]:ring-selection",
        removalClass
      )}
    >
      <div contentEditable={false} data-row-chrome="">
        {block === undefined && isBlank(node) ? null : (
          <RowChrome
            row={row}
            blockId={block?.id}
            actions={actions}
            toolbar="above"
          />
        )}
        {header === undefined ? null : <FindingHeader finding={header} />}
      </div>
      <div ref={surfaceRef} data-canvas-surface="" className="relative">
        <NodeViewContent className={textClass} />
      </div>
      {problem === undefined ? null : (
        <RowProblemNotice rowId={id} problem={problem} />
      )}
      {block !== undefined && takesBlockComments(block, canComment) ? (
        <CommentSpots block={block} surfaceRef={surfaceRef} />
      ) : null}
    </NodeViewWrapper>
  )
}

export function RawMarkdownView({ node, editor, getPos }: NodeViewProps) {
  const { page } = usePageScreen()
  const [isEditing, setIsEditing] = useState(false)
  const hintId = useId()
  const source = String(node.attrs.source)

  function change(markdown: string) {
    const pos = getPos()
    if (pos === undefined) return
    editor.view.dispatch(
      editor.state.tr.setNodeAttribute(pos, "source", markdown)
    )
  }

  function finish() {
    const pos = getPos()
    if (pos === undefined) return
    setIsEditing(false)
    const row = editor.state.doc.resolve(pos).node(1)
    page.session.replaceSource(rowIdOf(row), pos, source)
    editor.view.dispatch(caretNear(editor.state, pos))
    editor.view.focus()
  }

  if (isEditing) {
    return (
      <NodeViewWrapper
        contentEditable={false}
        className="my-2 flex flex-col gap-2"
      >
        <Textarea
          aria-label="Markdown source"
          aria-describedby={hintId}
          autoFocus
          className="min-h-24 font-mono text-xs"
          value={source}
          onChange={(event) => change(event.target.value)}
          onKeyDown={(event) => {
            if (event.key !== "Escape") return
            event.preventDefault()
            event.stopPropagation()
            finish()
          }}
        />
        <div className="flex items-center gap-2">
          <Button size="sm" onClick={finish}>
            Done
          </Button>
          <span id={hintId} className="text-xs text-muted-foreground">
            Saved as you type
          </span>
        </div>
      </NodeViewWrapper>
    )
  }
  return (
    <NodeViewWrapper
      contentEditable={false}
      className="group/source relative my-2"
    >
      <AnswerMarkdown markdown={source} agent={node.attrs.agent !== false} />
      <Button
        variant="outline"
        size="xs"
        className="absolute top-0 right-0 opacity-0 group-hover/source:opacity-100 focus-visible:opacity-100"
        onClick={() => setIsEditing(true)}
      >
        <PencilIcon aria-hidden="true" />
        Edit source
      </Button>
    </NodeViewWrapper>
  )
}
