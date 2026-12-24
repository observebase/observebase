import type { ReactNode } from "react"

import type { ObservebaseRequest } from "@/observebase/queries"
import { useRunEvents } from "@/observebase/use-run-events"
import { cn } from "@/lib/utils"

import { RunHeaderLine, StageTrack } from "@/runs/run-parts"

import { stepMarks, stepsLabel, type StepMark } from "./thread-answer-model"
import { threadCardClass } from "./thread-card"

const markClasses: Record<StepMark, string> = {
  ok: "bg-status-ok",
  error: "bg-status-critical",
  live: "bg-primary",
}

function StepStrip({ run }: { run: ObservebaseRequest }) {
  const running = run.status === "queued" || run.status === "running"
  const marks = stepMarks(run.steps, running)
  if (marks.length === 0) return null
  return (
    <span
      role="img"
      aria-label={`Steps: ${stepsLabel(run.steps.length, running)}`}
      className="flex flex-wrap gap-[3px]"
    >
      {marks.map((mark, index) => (
        <span
          key={index}
          className={cn("h-3.5 w-1.5 rounded-full", markClasses[mark])}
        />
      ))}
    </span>
  )
}

export function ThreadRunCard({
  run,
  status,
}: {
  run: ObservebaseRequest
  status: ReactNode
}) {
  useRunEvents(run)
  return (
    <div className={threadCardClass}>
      <RunHeaderLine run={run} detail={run} />
      <p className="text-13 font-medium wrap-anywhere">{run.title}</p>
      <StageTrack stage={run.usage?.stage} finished={false} />
      <StepStrip run={run} />
      {status}
    </div>
  )
}
