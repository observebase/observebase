import { useId, useState } from "react"
import {
  NodeViewContent,
  NodeViewWrapper,
  type NodeViewProps,
} from "@tiptap/react"
import { PencilIcon } from "lucide-react"

import { AnswerMarkdown } from "@/answers/answer-markdown"
import { Button } from "@/components/ui/button"
import { Textarea } from "@/components/ui/textarea"

import { FindingHeader } from "../finding-header"
import { sectionId } from "../section-id"
import { caretNear } from "./page-commands"
import { heightOf, rowIdOf, widthOf } from "./page-rows"
import { usePageScreen } from "./page-screen"
import { RowChrome, useRowActions, type RowShape } from "./row-chrome"
import { textRowTitle } from "./row-title"

const textClass = [
  "min-w-0 wrap-anywhere",
  "[&_p]:my-2 [&_p:first-child]:mt-0 [&_p:last-child]:mb-0",
  "[&_:is(h1,h2,h3,h4,h5,h6)]:mt-2 [&_:is(h1,h2,h3,h4,h5,h6)]:font-semibold",
  "[&_h1]:text-[18px] [&_h2]:text-[16px] [&_:is(h3,h4,h5,h6)]:text-[14px]",
  "[&_:is(ul,ol,pre,table,blockquote)]:my-2 [&_:is(ul,ol)]:pl-[18px]",
  "[&_ul]:list-disc [&_ol]:list-decimal",
  "[&_ul[data-type=taskList]]:list-none [&_ul[data-type=taskList]]:pl-0",
  "[&_li[data-checked]]:flex [&_li[data-checked]]:gap-2 [&_li[data-checked]>div]:min-w-0 [&_li[data-checked]>div]:flex-1",
  "[&_a]:underline [&_a]:underline-offset-2",
  "[&_code]:font-mono [&_code]:text-xs",
  "[&_pre]:overflow-auto [&_pre]:rounded-control [&_pre]:border [&_pre]:p-2",
  "[&_blockquote]:pl-3 [&_blockquote]:text-muted-foreground",
  "[&_table]:block [&_table]:max-w-full [&_table]:border-collapse [&_table]:overflow-x-auto [&_table]:text-13",
  "[&_:is(th,td)]:border [&_:is(th,td)]:px-2 [&_:is(th,td)]:py-1 [&_th]:text-left [&_th]:font-semibold",
  "[&_[data-mention]]:text-primary",
].join(" ")

export function TextRowView({ node }: NodeViewProps) {
  const { view, headers, highlightedBlockId } = usePageScreen()
  const id = rowIdOf(node)
  const block = view.blocks.get(id)
  const row: RowShape = {
    id,
    title: textRowTitle(node),
    width: widthOf(node),
    height: heightOf(node),
    hasHeight: false,
  }
  const actions = useRowActions(row, { canRemove: true })
  const header = block === undefined ? undefined : headers.get(block.id)
  return (
    <NodeViewWrapper
      {...(block === undefined
        ? {}
        : { id: sectionId(block.id), "data-block-id": block.id })}
      data-highlighted={
        block !== undefined && highlightedBlockId === block.id ? "" : undefined
      }
      className="group/block relative min-w-0 rounded-card data-[highlighted]:bg-selection data-[highlighted]:ring-4 data-[highlighted]:ring-selection"
    >
      <div contentEditable={false} data-row-chrome="">
        <RowChrome
          row={row}
          blockId={block?.id}
          actions={actions}
          toolbar="above"
        />
        {header === undefined ? null : <FindingHeader finding={header} />}
      </div>
      <NodeViewContent className={textClass} />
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
