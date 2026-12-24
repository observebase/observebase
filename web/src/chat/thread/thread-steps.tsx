import { CheckIcon, CircleAlertIcon } from "lucide-react"

import type { ObservebaseRequest } from "@/observebase/queries"
import type { Step } from "@/observebase/request-model"

import { threadWorking } from "./thread-model"

function seconds(ms: number): string {
  return `${(ms / 1000).toFixed(1)} s`
}

function StepMark({ step }: { step: Step }) {
  return step.status === "error" ? (
    <CircleAlertIcon
      aria-label="Failed"
      className="size-3.5 text-status-critical"
    />
  ) : (
    <CheckIcon aria-label="Done" className="size-3.5 text-status-ok" />
  )
}

export function StepList({ request }: { request: ObservebaseRequest }) {
  const working = threadWorking(request)
  if (request.steps.length === 0 && !working) return null
  return (
    <ol aria-label="Steps" className="m-0 flex list-none flex-col p-0">
      {request.steps.map((step, index) => (
        <li
          key={`${step.at}-${index}`}
          className="grid grid-cols-[16px_minmax(0,1fr)_auto] items-center gap-2.5 border-t py-2 text-13"
        >
          <span className="grid place-items-center">
            <StepMark step={step} />
          </span>
          <span className="min-w-0 wrap-anywhere">{step.message}</span>
          <span className="text-xs whitespace-nowrap text-muted-foreground">
            {seconds(step.duration_ms)}
          </span>
        </li>
      ))}
      {working ? (
        <li
          role="status"
          className="grid grid-cols-[16px_minmax(0,1fr)_auto] items-center gap-2.5 border-t py-2 text-13"
        >
          <span className="grid place-items-center">
            <span
              aria-hidden="true"
              className="size-2 rounded-full bg-primary motion-safe:animate-pulse"
            />
          </span>
          <span className="min-w-0 wrap-anywhere">
            {request.live_text ?? "Working"}
          </span>
          <span className="text-xs text-muted-foreground">now</span>
        </li>
      ) : null}
    </ol>
  )
}
