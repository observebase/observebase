import { CheckIcon, XIcon, type LucideIcon } from "lucide-react"

import { Badge, type BadgeVariant } from "@/components/ui/badge"
import { CiteChip } from "@/answers/cite-chip"
import { cn } from "@/lib/utils"

import type { EvidenceItem } from "./claims-model"
import type { LedgerRow } from "./evidence-model"

const chipVariants: Record<LedgerRow["word"], BadgeVariant> = {
  Testing: "accent",
  Open: "muted",
  Supported: "ok",
  Confirmed: "ok",
  "Ruled out": "muted",
}

const chipIcons: Partial<Record<LedgerRow["word"], LucideIcon>> = {
  Supported: CheckIcon,
  Confirmed: CheckIcon,
  "Ruled out": XIcon,
}

function LedgerChip({ word }: { word: LedgerRow["word"] }) {
  const Icon = chipIcons[word]
  return (
    <Badge
      variant={chipVariants[word]}
      className={word === "Open" ? "text-foreground" : undefined}
    >
      {Icon === undefined ? null : <Icon aria-hidden="true" />}
      {word}
    </Badge>
  )
}

export function HypothesisList({
  rows,
  items,
  onPick,
}: {
  rows: readonly LedgerRow[]
  items: readonly EvidenceItem[]
  onPick: (evidenceId: string) => void
}) {
  return (
    <div className="-mx-4 flex flex-col">
      <ol aria-label="Hypothesis ledger" className="flex flex-col">
        {rows.map((row) => {
          const lines = [
            ...row.lines,
            ...(row.next === null ? [] : [`Next: ${row.next}`]),
          ]
          const chips = row.evidence.map((id) => (
            <CiteChip
              key={id}
              id={id}
              items={items}
              onPick={() => onPick(id)}
            />
          ))
          return (
            <li
              key={row.key}
              className="flex flex-col gap-[5px] border-b px-4 py-3"
            >
              <span className="flex items-center gap-2">
                <span className="font-mono text-11 text-muted-foreground">
                  {row.label}
                </span>
                <LedgerChip word={row.word} />
              </span>
              <span
                className={cn(
                  "text-[13.5px] font-medium wrap-anywhere",
                  row.struck && "text-muted-foreground line-through"
                )}
              >
                {row.text}
              </span>
              {lines.map((line, index) => (
                <span
                  key={index}
                  className="text-[12.5px] wrap-anywhere text-muted-foreground"
                >
                  {line}
                  {index === lines.length - 1 ? chips : null}
                </span>
              ))}
              {lines.length === 0 && row.evidence.length > 0 ? (
                <span className="text-[12.5px]">{chips}</span>
              ) : null}
            </li>
          )
        })}
      </ol>
    </div>
  )
}
