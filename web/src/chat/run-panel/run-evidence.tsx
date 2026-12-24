import { useEffect } from "react"

import { cn } from "@/lib/utils"

import { evidenceElementId, type EvidenceRow } from "./run-trace-model"

export function RunEvidence({
  requestId,
  rows,
  highlighted,
  reveal,
  onShowStep,
  onRevealed,
}: {
  requestId: string
  rows: readonly EvidenceRow[]
  highlighted: string | null
  reveal: string | null
  onShowStep: (index: number) => void
  onRevealed: () => void
}) {
  useEffect(() => {
    if (reveal === null) return
    document
      .getElementById(evidenceElementId(requestId, reveal))
      ?.scrollIntoView({ block: "nearest" })
    onRevealed()
  }, [reveal, requestId, onRevealed])

  if (rows.length === 0) {
    return (
      <p className="text-13 text-muted-foreground">
        This run's answer cites no evidence.
      </p>
    )
  }
  return (
    <ol aria-label="Evidence" className="m-0 flex list-none flex-col gap-2 p-0">
      {rows.map(({ item, stepIndex, stepMessage }) => (
        <li
          key={item.id}
          id={evidenceElementId(requestId, item.id)}
          aria-current={item.id === highlighted ? "true" : undefined}
          className={cn(
            "flex flex-col gap-1 rounded-card border px-3 py-2.5",
            item.id === highlighted && "border-selection-strong bg-selection"
          )}
        >
          <div className="flex items-baseline gap-2">
            <span className="text-xs font-semibold text-muted-foreground tabular-nums">
              {item.label}
            </span>
            <span className="min-w-0 text-13 wrap-anywhere">{item.title}</span>
          </div>
          {stepIndex === null ? (
            <p className="text-xs text-muted-foreground">
              No step recorded for this evidence
            </p>
          ) : (
            <button
              type="button"
              onClick={() => onShowStep(stepIndex)}
              className="cursor-pointer self-start rounded-sm text-left text-xs wrap-anywhere text-muted-foreground underline outline-none hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring"
            >
              From step {stepIndex + 1}: {stepMessage}
            </button>
          )}
        </li>
      ))}
    </ol>
  )
}
