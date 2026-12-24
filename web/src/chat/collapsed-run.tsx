import { useQuery } from "@tanstack/react-query"
import {
  ChevronRightIcon,
  CrosshairIcon,
  LayoutDashboardIcon,
  PanelsTopLeftIcon,
  SearchIcon,
  type LucideIcon,
} from "lucide-react"

import { runKindOf, type RunKind } from "@/runs/run-record"
import { useFoldsIntoNewer } from "@/runs/versions-strip"
import { Badge } from "@/components/ui/badge"
import { observebaseRequestQuery } from "@/observebase/queries"
import { privateChatText, runWords } from "@/observebase/run-words"

import { collapsedMetaText } from "./collapsed-model"
import type { TurnSummary } from "./request-turn"
import { tookText } from "./turn-model"

const kindIcons: Record<RunKind, LucideIcon> = {
  Ask: SearchIcon,
  Investigate: CrosshairIcon,
  Revise: PanelsTopLeftIcon,
  Build: LayoutDashboardIcon,
}

export function CollapsedRun({
  summary,
  onExpand,
}: {
  summary: TurnSummary
  onExpand: () => void
}) {
  const detail = useQuery(observebaseRequestQuery(summary.id)).data
  const folded = useFoldsIntoNewer(summary.id, detail?.versions)
  const kind = runKindOf(detail ?? summary)
  const Icon = kindIcons[kind]
  const words = runWords(summary) ?? privateChatText
  const meta = collapsedMetaText({
    steps: detail?.steps.length,
    took: tookText(summary.started_at, summary.finished_at),
    claims: detail?.finding?.claims?.length,
  })
  if (folded) return null
  return (
    <section
      data-request={summary.id}
      aria-label={`Run: ${words}`}
      className="relative flex min-w-0 items-center gap-2.5 rounded-card border px-3.5 py-2.5 text-13 hover:bg-muted/40"
    >
      <Badge>
        <Icon aria-hidden="true" />
        {kind}
      </Badge>
      <span className="min-w-0 flex-1 truncate font-medium">{words}</span>
      {meta === "" ? null : (
        <span className="flex-none font-mono text-xs text-muted-foreground narrow:hidden">
          {meta}
        </span>
      )}
      <button
        type="button"
        aria-label="Expand run"
        aria-expanded={false}
        title="Expand run"
        onClick={onExpand}
        className="grid size-6 flex-none place-items-center rounded-control text-muted-foreground outline-none after:absolute after:inset-0 after:rounded-card hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring"
      >
        <ChevronRightIcon aria-hidden="true" className="size-4" />
      </button>
    </section>
  )
}
