import {
  useCallback,
  useEffect,
  useImperativeHandle,
  useMemo,
  useState,
  useSyncExternalStore,
  type ReactNode,
  type Ref,
} from "react"
import { createPortal } from "react-dom"
import { useQueryClient } from "@tanstack/react-query"
import { useNavigate } from "@tanstack/react-router"
import type { Editor } from "@tiptap/core"
import { TextSelection } from "@tiptap/pm/state"
import {
  EditorContent,
  ReactNodeViewRenderer,
  type ReactNodeViewRendererOptions,
} from "@tiptap/react"

import { CanvasHostProvider } from "@/comments/canvas-host"
import type { ThreadWithMessages } from "@/comments/thread-queries"
import { liveRegionText } from "@/lib/live-region"
import { observationLink } from "@/lib/links"
import { cn } from "@/lib/utils"

import type { AskedAbout } from "../asked-about"
import type { Reveal } from "../block-list"
import { blockTitle, rowGridClass, spanClass } from "../block-rows"
import { headerBlocks } from "../finding-header"
import { useObservationCanvas } from "../observation-canvas"
import type { PanelSources } from "../page-bar"
import type { AgentEdit } from "../margin/agent-edits"
import type { Block, Observation } from "../queries"
import type { Suggestion } from "../suggestion-queries"
import { RemoveBlockDialog } from "../remove-block-dialog"
import { usePersonId } from "../unsent-text"
import { showChanges, type RowChange, type RowChanges } from "./change-marks"
import { EditorBar } from "./editor-bar"
import { takeCreated } from "../just-created"
import { makeRoom } from "./insert-piece"
import { openPage, viewPage, type KeptPage } from "./kept-pages"
import { MentionList } from "./mention-list"
import {
  ObjectHostContext,
  ObjectRows,
  ObjectSlot,
  useObjectHosts,
} from "./object-row"
import { caretNear, findRow } from "./page-commands"
import { isBlank, isTextRow, markdownOf, rowIdOf, widthOf } from "./page-rows"
import { ObjectRow, RawMarkdown, TextRow } from "./page-schema"
import { PageScreenContext, type PageScreen } from "./page-screen"
import { textRowTitle } from "./row-title"
import { SaveStatus } from "./save-status"
import { askedAboutOf } from "./selected-words"
import { SelectionBar } from "./selection-bar"
import { RawMarkdownView, TextRowView } from "./text-row-view"
import { useEditorValue } from "./use-editor-value"
import { useRowArrange } from "./use-row-arrange"

const spanOf: ReactNodeViewRendererOptions["attrs"] = ({ node }) => ({
  class: `react-renderer min-w-0 ${spanClass[widthOf(node)]}`,
})

function isInChrome(target: EventTarget | null): boolean {
  return (
    target instanceof Element && target.closest("[data-row-chrome]") !== null
  )
}

const rowViews = [
  TextRow.extend({
    addNodeView: () =>
      ReactNodeViewRenderer(TextRowView, {
        attrs: spanOf,
        stopEvent: ({ event }) => isInChrome(event.target),
      }),
  }),
  ObjectRow.extend({
    addNodeView: () =>
      ReactNodeViewRenderer(ObjectSlot, {
        attrs: spanOf,
        stopEvent: () => true,
      }),
  }),
  RawMarkdown.extend({
    addNodeView: () => ReactNodeViewRenderer(RawMarkdownView),
  }),
]

const hintId = "page-editor-hint"

const pageAttributes = {
  role: "textbox",
  "aria-multiline": "true",
  "aria-label": "Page",
  "aria-describedby": hintId,
  class: cn(
    rowGridClass,
    "gap-y-6 outline-none [&.ProseMirror-focused>.ProseMirror-selectednode]:rounded-card [&.ProseMirror-focused>.ProseMirror-selectednode]:outline-2 [&.ProseMirror-focused>.ProseMirror-selectednode]:outline-offset-2 [&.ProseMirror-focused>.ProseMirror-selectednode]:outline-ring"
  ),
}

function useKeptPage(observation: Observation): KeptPage {
  const queryClient = useQueryClient()
  const navigate = useNavigate()
  const { id } = observation
  const personId = usePersonId()
  const [page] = useState(() =>
    openPage(observation, personId, queryClient, {
      rows: rowViews,
      attributes: pageAttributes,
    })
  )
  useEffect(
    () => viewPage(page, () => void navigate(observationLink(id))),
    [id, page, navigate]
  )
  useEffect(() => {
    if (observation.blocks !== undefined) {
      page.session.receive(observation.blocks)
    }
  }, [page, observation.blocks])
  return page
}

function prefersReducedMotion(): boolean {
  return window.matchMedia("(prefers-reduced-motion: reduce)").matches
}

function goToRow(
  { session }: KeptPage,
  blockId: string,
  focus: boolean
): boolean {
  const { editor } = session
  const found = findRow(editor.state.doc, session.rowIdFor(blockId))
  const element = found === null ? null : editor.view.nodeDOM(found.pos)
  if (found === null || !(element instanceof HTMLElement)) return false
  const content = isTextRow(found.row)
    ? element
    : element.querySelector<HTMLElement>("[data-block-id]")
  if (content === null) return false
  element.scrollIntoView({
    block: "start",
    behavior: prefersReducedMotion() ? "auto" : "smooth",
  })
  if (!focus) return true
  if (isTextRow(found.row)) {
    editor.view.dispatch(caretNear(editor.state, found.pos + 1))
    editor.view.focus()
  } else content.focus({ preventScroll: true })
  return true
}

function focusEnd({ state, view }: Editor): void {
  const { tr } = state
  view.dispatch(tr.setSelection(TextSelection.atEnd(tr.doc)).scrollIntoView())
  view.focus()
}

function RevealRow({
  page,
  reveal,
  onRevealed,
}: {
  page: KeptPage
  reveal: Reveal
  onRevealed: () => void
}) {
  useEffect(() => {
    const showWhenRendered = () => {
      if (!goToRow(page, reveal.id, reveal.focus)) return
      rendering.disconnect()
      onRevealed()
    }
    const rendering = new MutationObserver(showWhenRendered)
    rendering.observe(page.session.editor.view.dom, {
      childList: true,
      subtree: true,
    })
    showWhenRendered()
    return () => rendering.disconnect()
  }, [page, reveal, onRevealed])
  return null
}

function EmptyHint({ editor }: { editor: Editor }) {
  const isEmpty = useEditorValue(
    editor,
    ({ doc }) => doc.childCount === 1 && isBlank(doc.child(0))
  )
  return isEmpty ? (
    <p
      aria-hidden="true"
      className="pointer-events-none absolute top-0 left-0 text-muted-foreground"
    >
      Write what you see, or add a panel below
    </p>
  ) : null
}

function RemovalQuestion({ page }: { page: KeptPage }) {
  const removal = useSyncExternalStore(page.subscribe, page.currentRemoval)
  const [first] = removal?.rows ?? []
  const block =
    first === undefined ? undefined : page.session.blockOf(rowIdOf(first))
  const title =
    block !== undefined
      ? blockTitle(block)
      : first === undefined
        ? ""
        : textRowTitle(first)
  return (
    <RemoveBlockDialog
      title={title}
      count={removal?.rows.length ?? 1}
      open={removal !== null}
      onOpenChange={(open) => {
        if (!open) page.setRemoval(null)
      }}
      onConfirm={() => removal?.confirm()}
    />
  )
}

function rowChanges(
  { session }: KeptPage,
  blocks: readonly Block[],
  suggestions: ReadonlyMap<string, Suggestion>,
  edits: readonly AgentEdit[]
): RowChanges {
  const changes = new Map<string, RowChange>()
  for (const block of blocks) {
    if (block.kind !== "text") continue
    const now = markdownOf(block)
    const suggestion = suggestions.get(block.id)
    const edit = edits.find(({ version }) => version.block_id === block.id)
    const rowId = session.rowIdFor(block.id)
    if (suggestion !== undefined) {
      if (suggestion.body === null) continue
      const wanted = markdownOf({ body: suggestion.body })
      changes.set(rowId, { kind: "suggestion", id: suggestion.id, now, wanted })
    } else if (edit !== undefined && edit.before.kind !== "unknown") {
      const before =
        edit.before.kind === "version" ? markdownOf(edit.before.version) : ""
      changes.set(rowId, { kind: "agent-edit", now, before })
    }
  }
  return changes
}

export type PageHandle = {
  makeRoom: () => Promise<number>
  focusEnd: () => void
  flush: () => Promise<void>
}

export type PageEditorProps = {
  ref?: Ref<PageHandle>
  observation: Observation
  canComment: boolean
  onlyYou: boolean
  suggestions: ReadonlyMap<string, Suggestion>
  edits: readonly AgentEdit[]
  onSuggest: (block: Block) => void
  threads: ReadonlyMap<string, readonly ThreadWithMessages[]>
  highlightedBlockId: string | null
  onOpenThread: (threadId: string) => void
  reveal: Reveal | null
  onRevealed: () => void
  onAdded: (blockId: string) => void
  panels: PanelSources
  onAsk: (about: AskedAbout | null) => void
  saveSlot: HTMLElement | null
  barSlot: HTMLElement | null
}

export default function PageEditor({
  ref,
  observation,
  canComment,
  onlyYou,
  suggestions,
  edits,
  onSuggest,
  threads,
  highlightedBlockId,
  onOpenThread,
  reveal,
  onRevealed,
  onAdded,
  panels,
  onAsk,
  saveSlot,
  barSlot,
}: PageEditorProps): ReactNode {
  const page = useKeptPage(observation)
  const { session, mentions } = page
  const { editor } = session
  useImperativeHandle(
    ref,
    () => ({
      makeRoom: () => makeRoom(page),
      focusEnd: () => focusEnd(session.editor),
      flush: () => session.flush(),
    }),
    [page, session]
  )
  useEffect(() => {
    if (takeCreated(observation.id)) focusEnd(session.editor)
  }, [observation.id, session])
  const view = useSyncExternalStore(session.subscribe, session.current)
  const arrange = useRowArrange(editor)
  const hostOf = useObjectHosts()
  const blocks = useMemo(() => observation.blocks ?? [], [observation.blocks])
  const headers = useMemo(
    () => headerBlocks(blocks, observation.findings),
    [blocks, observation.findings]
  )
  const showBlock = useCallback(
    (blockId: string, focus: boolean) => {
      goToRow(page, blockId, focus)
    },
    [page]
  )
  const canvasHost = useObservationCanvas({
    observationId: observation.id,
    blocks,
    canComment,
    onlyYou,
    arranging: arrange.arranging,
    onOpenThread,
  })
  const screen = useMemo<PageScreen>(
    () => ({
      observation,
      page,
      view,
      arrange,
      headers,
      threads,
      highlightedBlockId,
      canComment,
      suggestions,
      onSuggest,
      onOpenThread,
      onAdded,
      showBlock,
    }),
    [
      observation,
      page,
      view,
      arrange,
      headers,
      threads,
      highlightedBlockId,
      canComment,
      suggestions,
      onSuggest,
      onOpenThread,
      onAdded,
      showBlock,
    ]
  )

  useEffect(() => {
    showChanges(editor.view, rowChanges(page, blocks, suggestions, edits))
  }, [editor, page, blocks, suggestions, edits])

  const line = arrange.dragging?.drop?.line
  return (
    <CanvasHostProvider value={canvasHost}>
      <PageScreenContext value={screen}>
        <ObjectHostContext value={hostOf}>
          <p id={hintId} className="sr-only">
            Select text and press Alt and F10 to format it or comment on it
          </p>
          <div className="group/page relative">
            <EmptyHint editor={editor} />
            <EditorContent editor={editor} className="@container" />
            <SelectionBar />
          </div>
          <ObjectRows editor={editor} hostOf={hostOf} />
          {reveal === null ? null : (
            <RevealRow page={page} reveal={reveal} onRevealed={onRevealed} />
          )}
        </ObjectHostContext>
        <RemovalQuestion page={page} />
        <MentionList
          menu={mentions}
          editor={editor}
          observationId={observation.id}
        />
        {line === undefined ? null : (
          <span
            aria-hidden="true"
            className="pointer-events-none fixed z-20 bg-primary"
            style={line}
          />
        )}
        <div aria-live="polite" className="sr-only">
          {liveRegionText(
            arrange.announcement.message,
            arrange.announcement.count
          )}
        </div>
        {saveSlot === null ? null : createPortal(<SaveStatus />, saveSlot)}
        {barSlot === null
          ? null
          : createPortal(
              <EditorBar
                panels={panels}
                onAsk={() => void askedAboutOf(page).then(onAsk)}
              />,
              barSlot
            )}
      </PageScreenContext>
    </CanvasHostProvider>
  )
}
