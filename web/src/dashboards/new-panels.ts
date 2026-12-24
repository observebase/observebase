import { useState } from "react"

import { newPanelIds, type PanelTree } from "@/observebase/build"

type SeenVersion = { version: number; spec: PanelTree }

const noNewPanels: ReadonlySet<string> = new Set()

function panelsAddedSince(
  seen: SeenVersion | undefined,
  next: SeenVersion
): ReadonlySet<string> {
  if (seen === undefined || next.version <= seen.version) return noNewPanels
  return newPanelIds(seen.spec, next.spec)
}

export function useFreshPanels(
  version: number,
  spec: PanelTree,
  quiet: boolean
): ReadonlySet<string> {
  const [seen, setSeen] = useState<{
    latest: SeenVersion | undefined
    fresh: ReadonlySet<string>
  }>({ latest: undefined, fresh: noNewPanels })
  if (version !== seen.latest?.version) {
    const next = { version, spec }
    setSeen({
      latest: next,
      fresh: quiet ? noNewPanels : panelsAddedSince(seen.latest, next),
    })
  }
  return seen.fresh
}
