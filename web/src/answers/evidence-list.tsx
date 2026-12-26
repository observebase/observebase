import { useId, useState } from "react"

import { Button } from "@/components/ui/button"
import { evidenceNumeral } from "@/conversation/thread-answer-model"
import { revealElement, useCaptionSource } from "@/runs/claims"
import type { EvidenceItem } from "@/runs/claims-model"
import type { Panel } from "@/spec"

import { EvidencePanel, type EvidenceFold } from "./evidence-panel"

const evidenceHeight = 180

export type EvidenceFolds = {
  picked: string | null
  elementId: (id: string) => string
  foldOf: (id: string) => EvidenceFold
  setAll: (ids: readonly string[], open: boolean) => void
  open: (id: string) => void
  pick: (id: string) => void
}

export function useEvidenceFolds(): EvidenceFolds {
  const prefix = useId()
  const [closed, setClosed] = useState<readonly string[]>([])
  const [picked, setPicked] = useState<string | null>(null)
  const elementId = (id: string) => `${prefix}-${id}`
  const open = (id: string) =>
    setClosed((ids) => ids.filter((other) => other !== id))
  return {
    picked,
    elementId,
    foldOf: (id) => ({
      open: !closed.includes(id),
      onToggle: () =>
        closed.includes(id) ? open(id) : setClosed([...closed, id]),
    }),
    setAll: (ids, opened) => setClosed(opened ? [] : ids),
    open,
    pick: (id) => {
      setPicked(id)
      open(id)
      revealElement(elementId(id))
    },
  }
}

function EvidenceEntry({
  answerId,
  item,
  panel,
  folds,
}: {
  answerId: string
  item: EvidenceItem
  panel: Panel
  folds: EvidenceFolds
}) {
  const source = useCaptionSource(item, panel)
  const picked = folds.picked === item.id
  return (
    <li
      id={folds.elementId(item.id)}
      tabIndex={-1}
      aria-current={picked || undefined}
      className="scroll-mt-4 rounded-card outline-none focus-visible:ring-2 focus-visible:ring-ring"
    >
      <EvidencePanel
        answerId={answerId}
        panel={panel}
        from={item.from}
        to={item.to}
        height={evidenceHeight}
        numeral={evidenceNumeral(item.label)}
        source={source ?? undefined}
        highlighted={picked}
        fold={folds.foldOf(item.id)}
      />
    </li>
  )
}

export function EvidenceList({
  answerId,
  items,
  panels,
  folds,
}: {
  answerId: string
  items: readonly EvidenceItem[]
  panels: readonly Panel[]
  folds: EvidenceFolds
}) {
  if (panels.length === 0) return null
  const ids = items.map((item) => item.id)
  const anyOpen = ids.some((id) => folds.foldOf(id).open)
  return (
    <div className="flex flex-col gap-2">
      {panels.length === 1 ? null : (
        <div className="-mb-1 flex items-center justify-between text-xs text-muted-foreground">
          <span>Evidence {panels.length}</span>
          <Button
            type="button"
            variant="ghost"
            size="xs"
            className="text-xs font-normal text-muted-foreground narrow:h-11"
            onClick={() => folds.setAll(ids, !anyOpen)}
          >
            {anyOpen ? "Collapse all" : "Expand all"}
          </Button>
        </div>
      )}
      <ul aria-label="Evidence" className="flex flex-col gap-2">
        {panels.map((panel, index) => {
          const item = items[index]
          return item === undefined ? null : (
            <EvidenceEntry
              key={panel.id}
              answerId={answerId}
              item={item}
              panel={panel}
              folds={folds}
            />
          )
        })}
      </ul>
    </div>
  )
}
