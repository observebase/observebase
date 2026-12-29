import {
  useId,
  useRef,
  useState,
  type ReactNode,
  type Ref,
  type SubmitEvent,
} from "react"
import { CalendarIcon, ClockIcon } from "lucide-react"
import { toast } from "sonner"

import { loadProblemText } from "@/api/errors"
import { DateCalendar } from "@/components/date-calendar"
import { Button } from "@/components/ui/button"
import { FieldError, invalidProps } from "@/components/ui/field-error"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import {
  Popover,
  PopoverContent,
  PopoverTitle,
  PopoverTrigger,
} from "@/components/ui/popover"
import { pickDay, type DaySelection } from "@/lib/calendar"
import {
  describeRange,
  displayZone,
  quickRanges as defaultQuickRanges,
  type QuickRange,
  zonedTimeValue,
} from "@/lib/time"
import { preferredDisplayZone, useTimeZone } from "@/lib/preferences"
import { cn } from "@/lib/utils"
import type { Dashboard } from "@/spec"

import { useAddVersion } from "./queries"
import { saveToast } from "./save-outcome"
import { useSetDashboardSearch } from "./search"
import {
  calendarMonthOf,
  readDraft,
  type DraftField,
  type DraftProblem,
} from "./time-draft"
import { wordWhenRoomy } from "./top-row-fit"
import { zoneTag } from "./view-zone"
import { ZonePicker } from "./zone-picker"

export type TimeRangeValue = { from: string; to: string }

type SaveDefault = {
  saved: TimeRangeValue
  pending: boolean
  onSave: (next: TimeRangeValue) => void
}

type ControlProps = {
  value: TimeRangeValue
  onChange: (next: TimeRangeValue) => void
  quickRanges?: QuickRange[] | undefined
  zone?: string | null | undefined
  saveDefault?: SaveDefault | undefined
  defaultOpen?: boolean | undefined
  onDismiss?: (() => void) | undefined
  zoneTag?: string | null | undefined
  zoneControl?: ReactNode
}

function sameRange(a: TimeRangeValue, b: TimeRangeValue): boolean {
  return a.from === b.from && a.to === b.to
}

function QuickRanges({
  ranges,
  value,
  onChoose,
}: {
  ranges: readonly QuickRange[]
  value: TimeRangeValue
  onChoose: (from: string, to: string) => void
}) {
  return (
    <div
      role="group"
      aria-label="Quick ranges"
      className="grid grid-cols-2 gap-1 sm:flex sm:w-44 sm:shrink-0 sm:flex-col sm:gap-0 sm:border-r sm:pr-2"
    >
      {ranges.map((range) => (
        <Button
          key={range.label}
          variant="ghost"
          size="sm"
          className="justify-start aria-pressed:bg-muted"
          aria-pressed={sameRange(range, value)}
          onClick={() => onChoose(range.from, range.to)}
        >
          {range.label}
        </Button>
      ))}
    </div>
  )
}

function SaveDefaultButton({
  pending,
  alreadyDefault,
  onSave,
}: {
  pending: boolean
  alreadyDefault: boolean
  onSave: () => void
}) {
  return (
    <Button
      type="button"
      variant="outline"
      disabled={pending || alreadyDefault}
      aria-busy={pending}
      title={
        alreadyDefault
          ? "This is already the dashboard's default range"
          : "Apply this range and save it as the dashboard's default in a new version"
      }
      onClick={onSave}
    >
      Save as default
    </Button>
  )
}

export function TimeRangeControl({
  value,
  onChange,
  quickRanges = defaultQuickRanges,
  zone,
  saveDefault,
  defaultOpen = false,
  onDismiss,
  zoneTag = null,
  zoneControl,
}: ControlProps) {
  const preferredTimeZone = useTimeZone()
  const typedZone =
    zone === undefined
      ? preferredDisplayZone(preferredTimeZone)
      : (zone ?? undefined)
  const fromId = useId()
  const toId = useId()
  const fromRef = useRef<HTMLInputElement>(null)
  const toRef = useRef<HTMLInputElement>(null)
  const [open, setOpen] = useState(defaultOpen)
  const [draftFrom, setDraftFrom] = useState(() =>
    defaultOpen ? zonedTimeValue(value.from, typedZone) : ""
  )
  const [draftTo, setDraftTo] = useState(() =>
    defaultOpen ? zonedTimeValue(value.to, typedZone) : ""
  )
  const [problem, setProblem] = useState<DraftProblem | null>(null)
  const [calendarOpen, setCalendarOpen] = useState(false)
  const [picked, setPicked] = useState<DaySelection>(null)
  const [draftZone, setDraftZone] = useState(typedZone)
  if (draftZone !== typedZone) {
    setDraftZone(typedZone)
    const kept = readDraft(draftFrom, draftTo, draftZone).range
    if (kept !== undefined) {
      setDraftFrom(zonedTimeValue(kept.from, typedZone))
      setDraftTo(zonedTimeValue(kept.to, typedZone))
    }
  }

  function choose(nextFrom: string, nextTo: string) {
    onChange({ from: nextFrom, to: nextTo })
    setOpen(false)
  }

  function onOpenChange(next: boolean) {
    if (next) {
      setDraftFrom(zonedTimeValue(value.from, typedZone))
      setDraftTo(zonedTimeValue(value.to, typedZone))
      setProblem(null)
      setCalendarOpen(false)
      setPicked(null)
    } else {
      onDismiss?.()
    }
    setOpen(next)
  }

  function read(): TimeRangeValue | null {
    const result = readDraft(draftFrom, draftTo, typedZone)
    if (result.range === undefined) {
      setProblem(result.problem)
      const field = result.problem.field === "from" ? fromRef : toRef
      field.current?.focus()
      return null
    }
    return result.range
  }

  function onSubmit(event: SubmitEvent) {
    event.preventDefault()
    const range = read()
    if (range !== null) choose(range.from, range.to)
  }

  function onSaveDefault() {
    const range = read()
    if (range === null || saveDefault === undefined) return
    choose(range.from, range.to)
    saveDefault.onSave(range)
  }

  function onPickDay(day: string) {
    const next = pickDay(picked, day)
    setPicked(next)
    if (next === null) return
    setDraftFrom(`${next.start} 00:00`)
    setDraftTo(`${next.end ?? next.start} 23:59:59`)
    setProblem(null)
  }

  const rangeLabel = describeRange(value.from, value.to, quickRanges, typedZone)
  const reading = readDraft(draftFrom, draftTo, typedZone)
  const parsed = reading.range
  const shownProblem = problem === null ? null : (reading.problem ?? null)
  const alreadyDefault =
    saveDefault !== undefined &&
    parsed !== undefined &&
    sameRange(parsed, saveDefault.saved)

  const fieldProblem = (field: DraftField) =>
    shownProblem?.field === field ? shownProblem.message : null
  const buttonLabel = `Time range: ${rangeLabel}${zoneTag === null ? "" : `, ${zoneTag}`}`

  return (
    <Popover open={open} onOpenChange={onOpenChange}>
      <PopoverTrigger
        render={
          <Button
            variant="outline"
            aria-label={buttonLabel}
            title={buttonLabel}
          />
        }
      >
        <ClockIcon />
        <span className={wordWhenRoomy}>{rangeLabel}</span>
        {zoneTag === null ? null : (
          <span
            className={cn("font-normal text-muted-foreground", wordWhenRoomy)}
          >
            {zoneTag}
          </span>
        )}
      </PopoverTrigger>
      <PopoverContent
        align="end"
        className="max-h-[min(40rem,calc(100svh-4rem))] w-[min(34rem,calc(100vw-1rem))] gap-3 overflow-auto p-3"
      >
        <PopoverTitle className="sr-only">Time range</PopoverTitle>
        <div className="flex flex-col gap-3 sm:flex-row">
          <QuickRanges ranges={quickRanges} value={value} onChoose={choose} />
          <form onSubmit={onSubmit} className="flex flex-1 flex-col gap-2">
            <TimeField
              id={fromId}
              label="From"
              value={draftFrom}
              inputRef={fromRef}
              problem={fieldProblem("from")}
              onChange={setDraftFrom}
            />
            <TimeField
              id={toId}
              label="To"
              value={draftTo}
              inputRef={toRef}
              problem={fieldProblem("to")}
              onChange={setDraftTo}
            />
            <Button
              type="button"
              variant="outline"
              size="sm"
              className="self-start"
              aria-expanded={calendarOpen}
              onClick={() => setCalendarOpen((current) => !current)}
            >
              <CalendarIcon />
              Pick dates
            </Button>
            {calendarOpen ? (
              <DateCalendar
                initial={calendarMonthOf(draftFrom, typedZone)}
                selection={picked}
                onPick={onPickDay}
              />
            ) : null}
            <div className="flex flex-wrap gap-2">
              <Button type="submit">Apply</Button>
              {saveDefault === undefined ? null : (
                <SaveDefaultButton
                  pending={saveDefault.pending}
                  alreadyDefault={alreadyDefault}
                  onSave={onSaveDefault}
                />
              )}
            </div>
          </form>
        </div>
        {zoneControl === undefined ? null : (
          <div className="flex items-center justify-end gap-2 border-t pt-3">
            <span className="text-xs text-muted-foreground">Time zone</span>
            {zoneControl}
          </div>
        )}
      </PopoverContent>
    </Popover>
  )
}

function TimeField({
  id,
  label,
  value,
  inputRef,
  problem,
  onChange,
}: {
  id: string
  label: string
  value: string
  inputRef: Ref<HTMLInputElement>
  problem: string | null
  onChange: (next: string) => void
}) {
  const errorId = `${id}-error`
  return (
    <div className="flex flex-col gap-1">
      <Label htmlFor={id}>{label}</Label>
      <Input
        id={id}
        ref={inputRef}
        value={value}
        onChange={(event) => onChange(event.target.value)}
        autoComplete="off"
        spellCheck={false}
        {...invalidProps(errorId, problem)}
      />
      {problem === null ? null : (
        <FieldError id={errorId}>{problem}</FieldError>
      )}
    </div>
  )
}

type Props = {
  dashboardId: string
  from: string
  to: string
  quickRanges: QuickRange[]
  zone: { value: string; dashboardZone: string | undefined }
  defaultRange?: { spec: Dashboard; version: number } | null | undefined
}

export function TimeRangePicker({
  dashboardId,
  from,
  to,
  quickRanges,
  zone,
  defaultRange,
}: Props) {
  const setSearch = useSetDashboardSearch()
  const save = useAddVersion(dashboardId)
  const timezone = zone.value === "browser" ? undefined : zone.value

  function saveDefault(next: TimeRangeValue) {
    if (!defaultRange) return
    save.mutate(
      {
        spec: { ...defaultRange.spec, time: next },
        summary: `Set the default time range to ${describeRange(next.from, next.to, quickRanges, displayZone(undefined, timezone))}`,
        parent_version: defaultRange.version,
        propose: false,
      },
      {
        onSuccess: (outcome) => toast.success(saveToast(outcome)),
        onError: (error) =>
          toast.error(`Could not save the default. ${loadProblemText(error)}`),
      }
    )
  }

  return (
    <TimeRangeControl
      value={{ from, to }}
      onChange={(next) => setSearch((state) => ({ ...state, ...next }))}
      quickRanges={quickRanges}
      zone={displayZone(undefined, timezone) ?? null}
      zoneTag={zoneTag(zone.value)}
      zoneControl={<ZonePicker {...zone} />}
      saveDefault={
        defaultRange
          ? {
              saved: defaultRange.spec.time,
              pending: save.isPending,
              onSave: saveDefault,
            }
          : undefined
      }
    />
  )
}
