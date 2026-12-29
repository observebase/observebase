import { citeButtonClass } from "@/components/cite-chip"
import { evidenceNumeral } from "@/conversation/thread-answer-model"
import { cn } from "@/lib/utils"
import type { EvidenceItem } from "@/runs/claims-model"

export function CiteChip({
  id,
  items,
  onPick,
}: {
  id: string
  items: readonly EvidenceItem[]
  onPick: () => void
}) {
  const item = items.find((entry) => entry.id === id)
  const numeral = evidenceNumeral(item?.label ?? id)
  return (
    <button
      type="button"
      aria-label={
        item === undefined
          ? `Evidence ${numeral}`
          : `Evidence ${numeral}: ${item.title}`
      }
      onClick={onPick}
      className={cn(citeButtonClass, "mx-0.5 align-[1px]")}
    >
      {numeral}
    </button>
  )
}
