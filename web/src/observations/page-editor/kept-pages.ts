import type { Extensions } from "@tiptap/core"
import type { Node } from "@tiptap/pm/model"
import type { Transaction } from "@tiptap/pm/state"
import type { QueryClient } from "@tanstack/react-query"
import { toast } from "sonner"

import { api } from "@/api/client"
import { unwrap } from "@/api/errors"
import { observationKeys } from "@/api/keys"
import { plainTitle } from "@/comments/plain-title"

import { holdsAgentOutput } from "../block-rows"
import { unwrapPageEdit } from "../errors"
import { bringBackBlock } from "../page-history-queries"
import {
  observationQuery,
  refreshLists,
  refetchObservation,
  writeLayout,
  type Observation,
} from "../queries"
import { ChangeMarks } from "./change-marks"
import { createPageEditor } from "./create-editor"
import { MentionMenu } from "./mention-menu"
import { removeRow } from "./page-commands"
import { allowRemoval } from "./page-guards"
import { rowIdOf } from "./page-rows"
import { PageTyping } from "./page-typing"
import { PageSession, type PageTransport } from "./page-session"

export type Removal = { rows: readonly Node[]; confirm: () => void }

export class KeptPage {
  readonly session: PageSession
  title: string
  viewers = 0
  hasCursor = false
  readonly mentions = new MentionMenu()
  private removal: Removal | null = null
  private readonly listeners = new Set<() => void>()

  constructor(
    observation: Observation,
    transport: PageTransport,
    rows: Extensions | undefined,
    attributes: Record<string, string>
  ) {
    this.title = plainTitle(observation.title)
    const editor = createPageEditor({
      ...(rows === undefined ? {} : { rows }),
      attributes,
      more: [PageTyping, ChangeMarks, this.mentions.extension],
      question: {
        isNeeded: (row) => {
          const block = this.session.blockOf(rowIdOf(row))
          return block !== undefined && holdsAgentOutput(block)
        },
        ask: (gone, tr) => {
          this.setRemoval({
            rows: gone,
            confirm: () => this.remove(gone, tr),
          })
        },
      },
    })
    editor.on("focus", () => {
      this.hasCursor = true
    })
    this.session = new PageSession(
      editor,
      transport,
      observation.blocks ?? [],
      (text) => toast.info(text)
    )
  }

  readonly subscribe = (listener: () => void) => {
    this.listeners.add(listener)
    return () => {
      this.listeners.delete(listener)
    }
  }

  readonly currentRemoval = (): Removal | null => this.removal

  setRemoval(removal: Removal | null) {
    this.removal = removal
    for (const listener of this.listeners) listener()
  }

  private remove(rows: readonly Node[], asked: Transaction) {
    const { view } = this.session.editor
    this.setRemoval(null)
    if (asked.before === view.state.doc) {
      view.dispatch(allowRemoval(asked))
      return
    }
    for (const row of rows) {
      const tr = removeRow(view.state, rowIdOf(row))
      if (tr !== null) view.dispatch(allowRemoval(tr))
    }
  }
}

const pages = new Map<string, KeptPage>()

function transportFor(id: string, queryClient: QueryClient): PageTransport {
  return {
    edit: async (body) => {
      const edited = await api
        .POST("/observations/{id}/edits", { params: { path: { id } }, body })
        .then(unwrapPageEdit)
      await queryClient.cancelQueries({
        queryKey: observationKeys.one(id),
        exact: true,
      })
      writeLayout(queryClient, id, edited.blocks)
      void refetchObservation(queryClient, id)
      void refreshLists(queryClient)
      return edited
    },
    arrange: async (body) => {
      const { blocks } = await api
        .PUT("/observations/{id}/layout", { params: { path: { id } }, body })
        .then(unwrap)
      await queryClient.cancelQueries({
        queryKey: observationKeys.one(id),
        exact: true,
      })
      writeLayout(queryClient, id, blocks)
      void refetchObservation(queryClient, id)
    },
    bringBack: (blockId) => bringBackBlock(id, blockId),
    reload: async () => {
      const envelope = await queryClient.query({
        ...observationQuery(id),
        staleTime: 0,
      })
      return envelope.observation.blocks ?? []
    },
  }
}

function askBeforeUnload(event: BeforeUnloadEvent) {
  if ([...pages.values()].some(({ session }) => !session.isSettled)) {
    event.preventDefault()
  }
}

function saveAll() {
  for (const { session } of pages.values()) void session.flush()
}

function keep(id: string, page: KeptPage) {
  if (pages.size === 0) {
    window.addEventListener("beforeunload", askBeforeUnload)
    window.addEventListener("online", saveAll)
  }
  pages.set(id, page)
}

function letGo(id: string, page: KeptPage) {
  if (pages.get(id) !== page) return
  page.session.dispose()
  pages.delete(id)
  if (pages.size > 0) return
  window.removeEventListener("beforeunload", askBeforeUnload)
  window.removeEventListener("online", saveAll)
}

export function openPage(
  observation: Observation,
  queryClient: QueryClient,
  {
    rows,
    attributes = {},
  }: { rows?: Extensions; attributes?: Record<string, string> } = {}
): KeptPage {
  const { id } = observation
  const known = pages.get(id)
  if (known !== undefined) return known
  const page = new KeptPage(
    observation,
    transportFor(id, queryClient),
    rows,
    attributes
  )
  keep(id, page)
  return page
}

export function viewPage(id: string, page: KeptPage, openIt: () => void) {
  page.viewers += 1
  const notice = `unsaved-${id}`
  toast.dismiss(notice)
  if (!page.session.isSettled) void page.session.flush()

  return () => {
    page.viewers -= 1
    void page.session.flush().then(() => {
      if (page.viewers > 0) return
      if (page.session.isSettled) {
        letGo(id, page)
        return
      }
      showUnsaved(id, page, notice, openIt)
      const stop = page.session.subscribe(() => {
        if (page.viewers > 0) stop()
        else if (page.session.isSettled) {
          stop()
          toast.dismiss(notice)
          letGo(id, page)
        }
      })
    })
  }
}

function showUnsaved(
  id: string,
  page: KeptPage,
  notice: string,
  openIt: () => void
) {
  const { save } = page.session.current()
  const text = `Your latest changes to "${page.title}" are not saved.`
  const isLost = save.kind === "failed" && !save.triesAgain
  toast.error(isLost ? `${text} ${save.text}` : text, {
    id: notice,
    duration: Infinity,
    ...(isLost
      ? {
          action: {
            label: "Copy my text",
            onClick: () => {
              void navigator.clipboard
                .writeText(page.session.unsavedText())
                .then(() => letGo(id, page))
                .catch(() => showUnsaved(id, page, notice, openIt))
            },
          },
          cancel: { label: "Discard", onClick: () => letGo(id, page) },
        }
      : { action: { label: "Open the page", onClick: openIt } }),
  })
}
