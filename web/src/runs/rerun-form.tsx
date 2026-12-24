import { ClockIcon } from "lucide-react"
import { useId, useState, type ReactNode, type SubmitEvent } from "react"

import { problemText } from "@/api/errors"
import { Button } from "@/components/ui/button"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import {
  TimeRangeControl,
  type TimeRangeValue,
} from "@/dashboards/time-range-picker"
import { agentZone } from "@/lib/preferences"
import type { ObservebaseRequest, RerunInput } from "@/observebase/queries"

import { asOfText, readAsOf } from "@/scope/scope"
import { ZoneControl } from "@/scope/scope-bar"
import { sameWindowDayBefore } from "./versions"

type WindowChoice = "hour" | "day-before" | "six-hours" | "custom"

const rerunProblems = {
  codes: {
    invalid_transition: "This question can no longer be run again.",
    forbidden_role: "Only an Admin can replay a past time.",
    assignee_unavailable: "The agent that answered it cannot take it again.",
  },
  fallback: "The question could not be run again.",
}

function Chip({
  pressed,
  disabled,
  onClick,
  children,
}: {
  pressed: boolean
  disabled?: boolean
  onClick: () => void
  children: ReactNode
}) {
  return (
    <button
      type="button"
      aria-pressed={pressed}
      disabled={disabled}
      onClick={onClick}
      className="inline-flex h-[22px] items-center gap-1.5 rounded-chip border bg-background px-1.5 text-xs whitespace-nowrap outline-none hover:bg-muted focus-visible:ring-2 focus-visible:ring-ring disabled:opacity-50 aria-pressed:border-transparent aria-pressed:bg-primary-container aria-pressed:text-on-primary-container narrow:h-8"
    >
      <ClockIcon aria-hidden="true" className="size-3" />
      {children}
    </button>
  )
}

export function RerunForm({
  request,
  admin,
  pending,
  problem,
  onSubmit,
  onCancel,
}: {
  request: Pick<ObservebaseRequest, "from" | "to" | "as_of" | "scope">
  admin: boolean
  pending: boolean
  problem: unknown
  onSubmit: (input: RerunInput) => void
  onCancel: () => void
}) {
  const ids = useId()
  const dayBefore = sameWindowDayBefore(request)
  const [choice, setChoice] = useState<WindowChoice>("hour")
  const [custom, setCustom] = useState<TimeRangeValue>({
    from: "now-1h",
    to: "now",
  })
  const [zone, setZone] = useState(
    request.scope?.time_zone ?? agentZone(undefined)
  )
  const [replay, setReplay] = useState(request.as_of !== null)
  const [asOfInput, setAsOfInput] = useState("")
  const [asOfProblem, setAsOfProblem] = useState<string | null>(null)
  const typed = asOfInput.trim() === "" ? null : readAsOf(asOfInput, zone)
  const shownAsOf =
    typed !== null && "value" in typed ? typed.value : request.as_of

  function window(): TimeRangeValue {
    switch (choice) {
      case "hour":
        return { from: "now-1h", to: "now" }
      case "six-hours":
        return { from: "now-6h", to: "now" }
      case "day-before":
        return dayBefore ?? { from: "now-1h", to: "now" }
      case "custom":
        return custom
    }
  }

  function submit(event: SubmitEvent) {
    event.preventDefault()
    let asOf: string | null | undefined
    if (admin) {
      if (!replay) {
        asOf = null
      } else if (asOfInput.trim() === "") {
        if (request.as_of === null) {
          setAsOfProblem("Enter a date and time, like 2026-11-14 09:00.")
          return
        }
        asOf = undefined
      } else {
        const read = readAsOf(asOfInput, zone)
        if ("problem" in read) {
          setAsOfProblem(read.problem)
          return
        }
        asOf = read.value
      }
    }
    onSubmit({
      ...window(),
      timeZone: zone,
      ...(asOf === undefined ? {} : { asOf }),
    })
  }

  return (
    <form
      aria-labelledby={`${ids}-title`}
      onSubmit={submit}
      className="flex flex-col gap-2.5 rounded-card border px-3.5 py-3 text-13"
    >
      <p id={`${ids}-title`} className="font-medium">
        Re-run the same question
      </p>
      <div
        role="group"
        aria-labelledby={`${ids}-title`}
        className="flex flex-wrap gap-1.5"
      >
        <Chip
          pressed={choice === "hour"}
          disabled={pending}
          onClick={() => setChoice("hour")}
        >
          Last 1h
        </Chip>
        <Chip
          pressed={choice === "day-before"}
          disabled={pending || dayBefore === null}
          onClick={() => setChoice("day-before")}
        >
          Same window yesterday
        </Chip>
        <Chip
          pressed={choice === "six-hours"}
          disabled={pending}
          onClick={() => setChoice("six-hours")}
        >
          Last 6h
        </Chip>
        <Chip
          pressed={choice === "custom"}
          disabled={pending}
          onClick={() => setChoice("custom")}
        >
          Custom…
        </Chip>
        {admin ? (
          <Chip
            pressed={replay}
            disabled={pending}
            onClick={() => {
              setReplay(!replay)
              setAsOfProblem(null)
            }}
          >
            {shownAsOf === null
              ? "As of… (admins)"
              : `As of ${asOfText(shownAsOf, zone)} (admins)`}
          </Chip>
        ) : null}
      </div>
      {choice === "custom" ? (
        <div className="flex flex-wrap items-center gap-2">
          <TimeRangeControl value={custom} zone={zone} onChange={setCustom} />
          <span className="text-muted-foreground">Time zone</span>
          <ZoneControl value={zone} disabled={pending} onChange={setZone} />
        </div>
      ) : null}
      {admin && replay ? (
        <div className="flex flex-col gap-1">
          <Label htmlFor={`${ids}-as-of`} className="text-13">
            As of, in {zone}
            {request.as_of === null ? "" : "; empty keeps the original's"}
          </Label>
          <Input
            id={`${ids}-as-of`}
            value={asOfInput}
            placeholder="2026-11-14 09:00"
            className="max-w-64"
            aria-invalid={asOfProblem !== null || undefined}
            onChange={(event) => {
              setAsOfInput(event.target.value)
              setAsOfProblem(null)
            }}
          />
          {asOfProblem === null ? null : (
            <p role="alert" className="text-xs text-destructive">
              {asOfProblem}
            </p>
          )}
        </div>
      ) : null}
      {problem === null || problem === undefined ? null : (
        <p role="alert" className="text-xs text-destructive">
          {problemText(problem, rerunProblems)}
        </p>
      )}
      <div className="flex flex-wrap gap-2">
        <Button
          type="submit"
          size="sm"
          disabled={pending}
          aria-busy={pending || undefined}
        >
          Re-run
        </Button>
        <Button
          type="button"
          variant="outline"
          size="sm"
          disabled={pending}
          onClick={onCancel}
        >
          Cancel
        </Button>
      </div>
    </form>
  )
}
