import {
  useCallback,
  useEffect,
  useEffectEvent,
  useLayoutEffect,
  useRef,
  useState,
  type SubmitEvent,
} from "react"
import type { Editor } from "@tiptap/core"
import { TextSelection, type Selection } from "@tiptap/pm/state"
import {
  AtSignIcon,
  BoldIcon,
  CodeIcon,
  ItalicIcon,
  LinkIcon,
  MessageSquarePlusIcon,
  PencilIcon,
} from "lucide-react"
import { toast } from "sonner"

import { blockSurfaceId } from "@/comments/canvas-host"
import { Button } from "@/components/ui/button"
import { Input } from "@/components/ui/input"
import { useCanvasTool, type DraftTool } from "@/dashboards/canvas-tools"
import { useAgentInfo } from "@/observebase/queries"
import { safeUrl } from "@/panels/text/safe-url"

import { usePageScreen } from "./page-screen"
import { selectedWords, wordsOnBlock } from "./selected-words"
import { useEditorValue } from "./use-editor-value"

const gap = 8
const notSavedText =
  "This text is not saved yet, so nothing can point at it. Try again when the page is saved."

const startsWithDomain = /^[\w-]+(\.[\w-]+)+([/?#:]|$)/

function addressOf(typed: string): string {
  return startsWithDomain.test(typed) ? `https://${typed}` : typed
}

const formats = [
  { mark: "bold", label: "Bold", icon: <BoldIcon aria-hidden="true" /> },
  { mark: "italic", label: "Italic", icon: <ItalicIcon aria-hidden="true" /> },
  { mark: "code", label: "Code", icon: <CodeIcon aria-hidden="true" /> },
] as const

function useIsPointing(editor: Editor): boolean {
  const [isPointing, setIsPointing] = useState(false)
  useEffect(() => {
    const page = editor.view.dom
    const start = () => setIsPointing(true)
    const stop = () => setIsPointing(false)
    page.addEventListener("pointerdown", start)
    window.addEventListener("pointerup", stop)
    window.addEventListener("pointercancel", stop)
    return () => {
      page.removeEventListener("pointerdown", start)
      window.removeEventListener("pointerup", stop)
      window.removeEventListener("pointercancel", stop)
    }
  }, [editor])
  return isPointing
}

export function SelectionBar() {
  const { page } = usePageScreen()
  const { editor } = page.session
  const state = useEditorValue(editor, (current) => current)
  const isPointing = useIsPointing(editor)
  const [dismissed, setDismissed] = useState<Selection | null>(null)
  const { selection } = state
  const isShown =
    selection instanceof TextSelection &&
    selectedWords(state) !== null &&
    !isPointing &&
    dismissed?.eq(selection) !== true
  if (!isShown) return null
  return (
    <OpenBar
      editor={editor}
      selection={selection}
      onDismiss={() => {
        setDismissed(selection)
        editor.view.focus()
      }}
      onLeave={() => setDismissed(selection)}
    />
  )
}

function usePlaceAbove(editor: Editor, { from, to }: Selection) {
  const bar = useRef<HTMLDivElement>(null)
  const place = useCallback(() => {
    const element = bar.current
    if (element === null || to > editor.state.doc.content.size) return
    const start = editor.view.coordsAtPos(from)
    const end = editor.view.coordsAtPos(to)
    const { width, height } = element.getBoundingClientRect()
    const above = start.top - gap - height
    const top = above >= gap ? above : end.bottom + gap
    element.style.top = `${top}px`
    element.style.left = `${Math.max(gap, Math.min(start.left, window.innerWidth - width - gap))}px`
  }, [editor, from, to])
  useLayoutEffect(place)
  useEffect(() => {
    window.addEventListener("scroll", place, { capture: true, passive: true })
    window.addEventListener("resize", place)
    return () => {
      window.removeEventListener("scroll", place, { capture: true })
      window.removeEventListener("resize", place)
    }
  }, [place])
  return bar
}

function OpenBar({
  editor,
  selection,
  onDismiss,
  onLeave,
}: {
  editor: Editor
  selection: Selection
  onDismiss: () => void
  onLeave: () => void
}) {
  const { page, canComment, onSuggest } = usePageScreen()
  const mayAsk = useAgentInfo().data?.available === true && canComment
  const bar = usePlaceAbove(editor, selection)
  const [isLinking, setIsLinking] = useState(false)

  const dismiss = useEffectEvent(onDismiss)
  const leave = useEffectEvent(onLeave)

  useEffect(() => {
    const field = editor.view.dom
    const onKey = (event: globalThis.KeyboardEvent) => {
      if (event.key === "Escape") {
        event.preventDefault()
        event.stopPropagation()
        dismiss()
      }
      if (event.key === "F10" && event.altKey) {
        event.preventDefault()
        bar.current?.querySelector("button")?.focus()
      }
    }
    field.addEventListener("keydown", onKey)
    return () => field.removeEventListener("keydown", onKey)
  }, [editor, bar])

  useEffect(() => {
    const onFocus = ({ target }: FocusEvent) => {
      if (!(target instanceof Node)) return
      if (editor.view.dom.contains(target)) return
      if (bar.current?.contains(target) !== true) leave()
    }
    document.addEventListener("focusin", onFocus)
    return () => document.removeEventListener("focusin", onFocus)
  }, [editor, bar])

  async function openSpot(tool: DraftTool) {
    const words = await wordsOnBlock(page)
    if (words === null) {
      toast.error(notSavedText)
      return
    }
    const { block, anchor, at } = words
    useCanvasTool.getState().openDraft({
      ownerId: block.id,
      tool,
      anchor,
      at,
      surface: blockSurfaceId(block.id),
    })
    onDismiss()
  }

  async function suggest() {
    const words = await wordsOnBlock(page)
    if (words === null) toast.error(notSavedText)
    else onSuggest(words.block)
  }

  return (
    <div
      ref={bar}
      role="toolbar"
      aria-label="Selected text"
      data-selection-bar
      aria-keyshortcuts="Alt+F10"
      className="fixed z-30 flex items-center gap-0.5 rounded-control border border-border bg-popover p-0.5 text-popover-foreground shadow-md"
      onMouseDown={(event) => {
        if (!(event.target instanceof HTMLInputElement)) event.preventDefault()
      }}
      onKeyDown={(event) => {
        if (event.key !== "Escape") return
        event.preventDefault()
        event.stopPropagation()
        if (isLinking) setIsLinking(false)
        else onDismiss()
      }}
    >
      {isLinking ? (
        <LinkForm
          editor={editor}
          onDone={() => {
            setIsLinking(false)
            editor.view.focus()
          }}
        />
      ) : (
        <>
          {formats.map(({ mark, label, icon }) => (
            <Button
              key={mark}
              variant="ghost"
              size="icon-sm"
              aria-label={label}
              title={label}
              aria-pressed={editor.isActive(mark)}
              disabled={!editor.can().toggleMark(mark)}
              className="aria-pressed:bg-selection"
              onClick={() => editor.commands.toggleMark(mark)}
            >
              {icon}
            </Button>
          ))}
          <Button
            variant="ghost"
            size="icon-sm"
            aria-label="Link"
            title="Link"
            aria-pressed={editor.isActive("link")}
            disabled={!editor.can().toggleMark("link", { href: "/" })}
            className="aria-pressed:bg-selection"
            onClick={() => setIsLinking(true)}
          >
            <LinkIcon aria-hidden="true" />
          </Button>
          {canComment ? (
            <Button
              variant="ghost"
              size="sm"
              onClick={() => void openSpot("comment")}
            >
              <MessageSquarePlusIcon aria-hidden="true" />
              Comment
            </Button>
          ) : null}
          {canComment ? (
            <Button variant="ghost" size="sm" onClick={() => void suggest()}>
              <PencilIcon aria-hidden="true" />
              Suggest
            </Button>
          ) : null}
          {mayAsk ? (
            <Button
              variant="ghost"
              size="sm"
              onClick={() => void openSpot("ask")}
            >
              <AtSignIcon aria-hidden="true" />
              Ask
            </Button>
          ) : null}
        </>
      )}
    </div>
  )
}

function LinkForm({ editor, onDone }: { editor: Editor; onDone: () => void }) {
  const href: unknown = editor.getAttributes("link").href
  const [address, setAddress] = useState(typeof href === "string" ? href : "")
  const [isRefused, setIsRefused] = useState(false)

  function save(event: SubmitEvent) {
    event.preventDefault()
    const wanted = addressOf(address.trim())
    const change = editor.chain().extendMarkRange("link")
    if (wanted === "") change.unsetLink().run()
    else if (safeUrl(wanted) === "") {
      setIsRefused(true)
      return
    } else change.setLink({ href: wanted }).run()
    onDone()
  }

  return (
    <form className="flex items-center gap-1" onSubmit={save}>
      <Input
        autoFocus
        aria-label="Link address"
        aria-invalid={isRefused}
        placeholder="https://"
        className="h-8 w-64"
        value={address}
        onChange={(event) => {
          setAddress(event.target.value)
          setIsRefused(false)
        }}
      />
      <Button type="submit" size="sm">
        {address.trim() === "" && typeof href === "string" ? "Remove" : "Save"}
      </Button>
      {isRefused ? (
        <p role="alert" className="px-1 text-xs text-destructive">
          Use a web address, or a path that starts with /
        </p>
      ) : null}
    </form>
  )
}
