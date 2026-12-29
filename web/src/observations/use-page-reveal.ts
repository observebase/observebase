import { useCallback, useState } from "react"

import type { Reveal } from "./block-list"
import { addedBlock, clearAdded } from "./just-added"
import type { Observation } from "./queries"

export type PageReveal = ReturnType<typeof usePageReveal>

export function usePageReveal(observation: Observation) {
  const [reveal, setReveal] = useState<Reveal | null>(() => {
    const id = addedBlock(observation.id)
    return id === null ? null : { id, focus: false }
  })
  const show = useCallback(
    (id: string, focus: boolean) => setReveal({ id, focus }),
    []
  )
  const added = useCallback((id: string) => show(id, true), [show])
  const revealed = useCallback(() => {
    clearAdded()
    setReveal(null)
  }, [])

  const [keptRunId, setKeptRunId] = useState<string | null>(null)
  const keptBlockId =
    keptRunId === null
      ? undefined
      : observation.blocks?.find((block) => block.run_id === keptRunId)?.id
  if (keptBlockId !== undefined) {
    setKeptRunId(null)
    setReveal({ id: keptBlockId, focus: false })
  }

  return { reveal, show, added, revealed, showKeptRun: setKeptRunId }
}
