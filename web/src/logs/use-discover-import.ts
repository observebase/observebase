import { useState, type ClipboardEvent } from "react"

import {
  DiscoverUrlError,
  importDiscoverUrl,
  importSummary,
  isDiscoverUrl,
} from "./discover-url"
import { decodePills, encodePills, mergePills, unpinnedCleared } from "./pills"
import { carriedQuery, defaultLanguage } from "./query-form"
import type { LogsSearch } from "./search"
import { useLogsWorkspace } from "./workspace"

export function useDiscoverImport(offered: boolean) {
  const { datasource, search, update, setDraft, run, mode, setMode } =
    useLogsWorkspace()
  const [note, setNote] = useState<string | null>(null)

  function importLink(text: string) {
    if (mode === "ask") setMode("code", false)
    let imported: ReturnType<typeof importDiscoverUrl>
    try {
      imported = importDiscoverUrl(text)
    } catch (error) {
      if (!(error instanceof DiscoverUrlError)) throw error
      setNote("That Discover link could not be read.")
      return
    }
    const kept = decodePills(search.f)
    const merged = mergePills(
      imported.q === undefined ? kept : unpinnedCleared(kept),
      imported.pills
    )
    const next: Partial<LogsSearch> = {}
    if (imported.from !== undefined) next.from = imported.from
    if (imported.to !== undefined) next.to = imported.to
    if (imported.cols !== undefined) next.cols = imported.cols.join(",")
    if (imported.pills.length > 0 && "pills" in merged) {
      next.f = encodePills(merged.pills)
    }
    if (imported.q !== undefined) {
      const query = carriedQuery(imported.q, "kql", defaultLanguage(datasource))
      setDraft(query)
      run(query, undefined, next)
    } else {
      update(next)
    }
    setNote(
      "blocked" in merged
        ? `${importSummary(imported)} ${merged.blocked}.`
        : importSummary(imported)
    )
  }

  function onPaste(event: ClipboardEvent<HTMLDivElement>) {
    if (!offered) return
    const text = event.clipboardData.getData("text/plain")
    if (!isDiscoverUrl(text)) return
    event.preventDefault()
    event.stopPropagation()
    importLink(text)
  }

  return { note, dismiss: () => setNote(null), importLink, onPaste }
}
