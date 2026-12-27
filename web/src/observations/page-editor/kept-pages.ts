import type { Extensions } from "@tiptap/core"
import type { Node } from "@tiptap/pm/model"
import type { Transaction } from "@tiptap/pm/state"
import type { QueryClient } from "@tanstack/react-query"
import { toast } from "sonner"

import { api } from "@/api/client"
import { unwrap } from "@/api/errors"
import { observationKeys } from "@/api/keys"
import { plainTitle } from "@/comments/plain-title"
import { signedInPrincipalId, watchSession } from "@/lib/auth"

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
  readonly key: string
  private readonly personId: string
  title: string
  openIt: () => void = () => undefined
  viewers = 0
  isAboutToShow = false
  hasCursor = false
  readonly mentions = new MentionMenu()
  private removal: Removal | null = null
  private readonly listeners = new Set<() => void>()

  constructor(
    observation: Observation,
    personId: string,
    transport: PageTransport,
    rows: Extensions | undefined,
    attributes: Record<string, string>
  ) {
    this.key = keyOf(observation.id, personId)
    this.personId = personId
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

  get isInUse(): boolean {
    return this.viewers > 0 || this.isAboutToShow
  }

  get isMine(): boolean {
    return signedInPrincipalId() === this.personId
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

function keyOf(id: string, personId: string): string {
  return `${personId}:${id}`
}

function requireWriter(personId: string) {
  if (signedInPrincipalId() !== personId) {
    throw new Error("the writer of this page is not signed in")
  }
}

function transportFor(
  id: string,
  personId: string,
  queryClient: QueryClient
): PageTransport {
  return {
    edit: async (body) => {
      requireWriter(personId)
      const edited = await api
        .POST("/observations/{id}/edits", { params: { path: { id } }, body })
        .then(unwrapPageEdit)
      await queryClient.cancelQueries({
        queryKey: observationKeys.one(id),
        exact: true,
      })
      void refetchObservation(queryClient, id)
      void refreshLists(queryClient)
      return edited
    },
    arrange: async (body) => {
      requireWriter(personId)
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
    bringBack: async (blockId) => {
      requireWriter(personId)
      return await bringBackBlock(id, blockId)
    },
    reload: async () => {
      requireWriter(personId)
      await queryClient.cancelQueries({
        queryKey: observationKeys.one(id),
        exact: true,
      })
      const envelope = await queryClient.query({
        ...observationQuery(id),
        staleTime: 0,
      })
      return envelope.observation.blocks ?? []
    },
  }
}

function askBeforeUnload(event: BeforeUnloadEvent) {
  if (
    [...pages.values()].some((page) => page.isMine && !page.session.isSettled)
  ) {
    event.preventDefault()
  }
}

function saveAll() {
  for (const page of pages.values()) {
    if (page.isMine) void page.session.flush()
  }
}

let remindedId: string | undefined
let stopWatching = () => {}

function followPerson() {
  const id = signedInPrincipalId()
  if (id === remindedId) return
  remindedId = id
  for (const page of pages.values()) remind(page)
}

function keep(page: KeptPage) {
  if (pages.size === 0) {
    remindedId = signedInPrincipalId()
    stopWatching = watchSession(followPerson)
    window.addEventListener("beforeunload", askBeforeUnload)
    window.addEventListener("online", saveAll)
  }
  pages.set(page.key, page)
}

function letGo(page: KeptPage) {
  if (pages.get(page.key) !== page) return
  page.session.dispose()
  pages.delete(page.key)
  if (pages.size > 0) return
  stopWatching()
  window.removeEventListener("beforeunload", askBeforeUnload)
  window.removeEventListener("online", saveAll)
}

export function openPage(
  observation: Observation,
  personId: string,
  queryClient: QueryClient,
  {
    rows,
    attributes = {},
  }: { rows?: Extensions; attributes?: Record<string, string> } = {}
): KeptPage {
  const { id } = observation
  const known = pages.get(keyOf(id, personId))
  if (known !== undefined) {
    known.isAboutToShow = true
    return known
  }
  const page = new KeptPage(
    observation,
    personId,
    transportFor(id, personId, queryClient),
    rows,
    attributes
  )
  keep(page)
  return page
}

export function viewPage(page: KeptPage, openIt: () => void) {
  page.viewers += 1
  page.isAboutToShow = false
  page.openIt = openIt
  remind(page)
  if (!page.session.isSettled) void page.session.flush()

  return () => {
    page.viewers -= 1
    void page.session.flush().then(() => {
      if (page.isInUse) return
      if (page.session.isSettled) {
        letGo(page)
        return
      }
      remind(page)
      const stop = page.session.subscribe(() => {
        if (page.isInUse) stop()
        else if (page.session.isSettled) {
          stop()
          remind(page)
          letGo(page)
        }
      })
    })
  }
}

function remind(page: KeptPage) {
  const id = `unsaved-${page.key}`
  if (page.viewers > 0 || !page.isMine || page.session.isSettled) {
    toast.dismiss(id)
    return
  }
  const { save } = page.session.current()
  const text = `Your latest changes to "${page.title}" are not saved.`
  const isLost = save.kind === "failed" && !save.triesAgain
  toast.error(isLost ? `${text} ${save.text}` : text, {
    id,
    duration: Infinity,
    ...(isLost
      ? {
          action: {
            label: "Copy my text",
            onClick: () => {
              void navigator.clipboard
                .writeText(page.session.unsavedText())
                .then(() => letGo(page))
                .catch(() => remind(page))
            },
          },
          cancel: { label: "Discard", onClick: () => letGo(page) },
        }
      : { action: { label: "Open the page", onClick: page.openIt } }),
  })
}
