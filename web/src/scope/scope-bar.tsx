import { useId, useState, type ReactNode, type SubmitEvent } from "react"
import { useQuery } from "@tanstack/react-query"
import {
  ChevronDownIcon,
  ClockIcon,
  DatabaseIcon,
  PlugIcon,
  TargetIcon,
} from "lucide-react"

import { StatusLabel } from "@/components/status-label"
import { Button } from "@/components/ui/button"
import { Checkbox } from "@/components/ui/checkbox"
import {
  Combobox,
  ComboboxContent,
  ComboboxEmpty,
  ComboboxInput,
  ComboboxItem,
  ComboboxList,
} from "@/components/ui/combobox"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import {
  Popover,
  PopoverContent,
  PopoverTitle,
  PopoverTrigger,
} from "@/components/ui/popover"
import { TimeRangeControl } from "@/dashboards/time-range-picker"
import { useDatasources, type DatasourceStatus } from "@/datasources/queries"
import { useNarrow } from "@/lib/use-narrow"
import { cn } from "@/lib/utils"

import { FirstSetup } from "./first-setup"
import { signalSources, type Signal } from "@/signals/signal"

import { signalServicesQuery } from "./queries"
import {
  asOfShort,
  datasourcesInScope,
  datasourcesText,
  healthOf,
  healthyOfText,
  readAsOf,
  replayText,
  servicesText,
  signalWindowOf,
  toggled,
  unhealthyText,
  windowClock,
  windowLabel,
  type Health,
  type ScopeDraft,
} from "./scope"

type Props = {
  value: ScopeDraft
  onChange: (next: ScopeDraft) => void
  editable: boolean
  pending?: boolean
  admin: boolean
  signal?: Signal | undefined
}

type PillProps = Props & { narrow: boolean }

const shownDots = 5

const pillClass =
  "h-7 max-w-full flex-none gap-1.5 px-2 font-normal narrow:h-8 [&_svg:not([class*='size-'])]:size-3.5"

const staticPillClass =
  "inline-flex h-7 max-w-full flex-none items-center gap-1.5 rounded-control border px-2 text-13 whitespace-nowrap narrow:h-8 [&_svg:not([class*='size-'])]:size-3.5"

const amberClass =
  "border-status-warning text-status-warning hover:text-status-warning aria-expanded:text-status-warning"

const dotTone: Record<Health["tone"], string> = {
  ok: "bg-status-ok",
  warning: "bg-status-warning",
  critical: "bg-status-critical",
  none: "bg-muted-foreground",
}

function zoneChoices(current: string): string[] {
  const named = Intl.supportedValuesOf("timeZone").filter(
    (zone) => zone !== "UTC"
  )
  const choices = ["UTC", ...named]
  return choices.includes(current) ? choices : [current, ...choices]
}

export function ZoneControl({
  value,
  disabled = false,
  className = "w-40",
  onChange,
}: {
  value: string
  disabled?: boolean
  className?: string
  onChange: (zone: string) => void
}) {
  return (
    <Combobox
      items={zoneChoices(value)}
      value={value}
      disabled={disabled}
      onValueChange={(next) => {
        if (next !== null) onChange(next)
      }}
    >
      <ComboboxInput
        aria-label={`Time zone: ${value}`}
        placeholder="Search time zones"
        className={className}
      />
      <ComboboxContent align="start" className="min-w-56">
        <ComboboxEmpty>No time zones found</ComboboxEmpty>
        <ComboboxList>
          {(zone: string) => (
            <ComboboxItem key={zone} value={zone}>
              {zone}
            </ComboboxItem>
          )}
        </ComboboxList>
      </ComboboxContent>
    </Combobox>
  )
}

function ChoiceList({
  label,
  items,
  chosen,
  disabled,
  onToggle,
}: {
  label: string
  items: { id: string; label: ReactNode }[]
  chosen: readonly string[]
  disabled: boolean
  onToggle: (id: string) => void
}) {
  const checked = new Set(chosen)
  return (
    <ul
      aria-label={label}
      className="flex max-h-64 flex-col gap-1.5 overflow-auto"
    >
      {items.map((item) => (
        <li key={item.id}>
          <Label className="gap-2 text-13 font-normal">
            <Checkbox
              checked={checked.has(item.id)}
              disabled={disabled}
              onCheckedChange={() => onToggle(item.id)}
            />
            {item.label}
          </Label>
        </li>
      ))}
    </ul>
  )
}

function PillText({
  icon,
  label,
  chevron,
  children,
}: {
  icon: ReactNode
  label?: string | null | undefined
  chevron: boolean
  children: ReactNode
}) {
  return (
    <>
      <span className="flex text-muted-foreground">{icon}</span>
      {label === null || label === undefined ? null : (
        <span className="text-muted-foreground">{label}</span>
      )}
      {children}
      {chevron ? (
        <ChevronDownIcon
          aria-hidden="true"
          className="size-3 text-muted-foreground"
        />
      ) : null}
    </>
  )
}

function HealthLine({ datasource }: { datasource: DatasourceStatus }) {
  const health = healthOf(datasource)
  return (
    <span
      className="flex min-w-0 flex-wrap items-center gap-x-2"
      title={
        datasource.latency_ms === undefined
          ? undefined
          : `Last check took ${datasource.latency_ms} ms`
      }
    >
      <span>{datasource.name}</span>
      <span className="text-muted-foreground">{datasource.type}</span>
      <StatusLabel tone={health.tone}>{health.word}</StatusLabel>
    </span>
  )
}

function DatasourceList({
  all,
  value,
  onChange,
  editable,
  pending,
}: Props & { all: readonly DatasourceStatus[] }) {
  if (!editable) {
    return (
      <ul aria-label="Datasources" className="flex flex-col gap-1.5">
        {datasourcesInScope(value, all).map((datasource) => (
          <li key={datasource.uid} className="text-13">
            <HealthLine datasource={datasource} />
          </li>
        ))}
      </ul>
    )
  }
  return (
    <ChoiceList
      label="Datasources"
      items={all.map((datasource) => ({
        id: datasource.uid,
        label: <HealthLine datasource={datasource} />,
      }))}
      chosen={value.datasourceUids}
      disabled={pending === true}
      onToggle={(uid) =>
        onChange({
          ...value,
          datasourceUids: toggled(value.datasourceUids, uid),
        })
      }
    />
  )
}

function DatasourcePill(props: PillProps) {
  const { value, editable, pending, narrow, signal } = props
  const datasources = useDatasources()
  const all =
    signal === undefined
      ? (datasources.data ?? [])
      : signalSources(signal, datasources.data)
  const icon = <DatabaseIcon aria-hidden="true" />
  if (datasources.data === undefined || all.length === 0) {
    return (
      <span className={staticPillClass}>
        <PillText icon={icon} label="Datasources" chevron={false}>
          <span className="text-muted-foreground">
            {datasources.data !== undefined
              ? "none yet"
              : datasources.isError
                ? "could not be read"
                : "Loading..."}
          </span>
        </PillText>
      </span>
    )
  }
  const inScope = datasourcesInScope(value, all)
  const dots = inScope.slice(0, shownDots)
  const more = inScope.length - dots.length
  const healthy = healthyOfText(inScope)
  return (
    <Popover>
      <PopoverTrigger
        render={
          <Button
            variant="outline"
            size="sm"
            className={pillClass}
            disabled={pending}
            aria-label={`${editable ? "Choose datasources" : "Datasources"}, ${healthy} healthy`}
          />
        }
      >
        {narrow ? (
          <PillText icon={icon} chevron={false}>
            {datasourcesText(inScope.length, all.length)}
          </PillText>
        ) : (
          <PillText icon={icon} label="Datasources" chevron>
            <span aria-hidden="true" className="flex items-center gap-[3px]">
              {dots.map((datasource) => (
                <span
                  key={datasource.uid}
                  className={cn(
                    "size-1.5 rounded-full",
                    dotTone[healthOf(datasource).tone]
                  )}
                />
              ))}
              {more > 0 ? (
                <span className="pl-0.5 text-xs text-muted-foreground">
                  +{more}
                </span>
              ) : null}
            </span>
            <span className="font-medium">{healthy}</span>
          </PillText>
        )}
      </PopoverTrigger>
      <PopoverContent align="start" className="w-80">
        <PopoverTitle>Datasources</PopoverTitle>
        <DatasourceList {...props} all={all} />
      </PopoverContent>
    </Popover>
  )
}

function HealthAlert({
  value,
  signal,
  ownLine = false,
}: Pick<Props, "value" | "signal"> & { ownLine?: boolean }) {
  const datasources = useDatasources()
  const all =
    signal === undefined
      ? (datasources.data ?? [])
      : signalSources(signal, datasources.data)
  const text = unhealthyText(datasourcesInScope(value, all))
  if (text === null) return null
  return (
    <span
      className={cn(
        "inline-flex flex-none items-center gap-1.5 text-xs text-status-critical",
        ownLine ? "items-start" : "whitespace-nowrap"
      )}
    >
      <PlugIcon
        aria-hidden="true"
        className={cn("size-3.5 flex-none", ownLine && "mt-px")}
      />
      {text}
    </span>
  )
}

function ServicePill({
  value,
  onChange,
  editable,
  pending,
  narrow,
  signal,
}: PillProps) {
  const [open, setOpen] = useState(false)
  const services = useQuery({
    ...signalServicesQuery(signalWindowOf(value), signal),
    enabled: open,
  })
  const names = services.data?.services.map((service) => service.name) ?? []
  const listed = new Set(names)
  const items = [
    ...value.services.filter((name) => !listed.has(name)),
    ...names,
  ]
  const text = servicesText(value.services)
  const content = (
    <PillText
      icon={<TargetIcon aria-hidden="true" />}
      label={narrow ? null : "Services"}
      chevron={editable && !narrow}
    >
      <span className="truncate font-medium">{text}</span>
    </PillText>
  )
  if (!editable) {
    return (
      <span className={staticPillClass}>
        {narrow ? <span className="sr-only">Services</span> : null}
        {content}
      </span>
    )
  }
  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger
        render={
          <Button
            variant="outline"
            size="sm"
            className={pillClass}
            disabled={pending}
            aria-label={`Choose services, ${text}`}
          />
        }
      >
        {content}
      </PopoverTrigger>
      <PopoverContent align="start">
        <PopoverTitle>Services</PopoverTitle>
        {services.data === undefined && value.services.length === 0 ? (
          <p className="text-13 text-muted-foreground">
            {services.isError
              ? "The services could not be read."
              : "Reading the services your datasources hold..."}
          </p>
        ) : items.length === 0 ? (
          <p className="text-13 text-muted-foreground">
            No services were seen in this window.
          </p>
        ) : (
          <ChoiceList
            label="Services"
            items={items.map((name) => ({ id: name, label: name }))}
            chosen={value.services}
            disabled={pending === true}
            onToggle={(name) =>
              onChange({ ...value, services: toggled(value.services, name) })
            }
          />
        )}
      </PopoverContent>
    </Popover>
  )
}

function AsOfForm({ value, onChange, pending }: Props) {
  const [text, setText] = useState("")
  const [problem, setProblem] = useState<string | null>(null)
  const inputId = useId()
  const problemId = useId()

  function replay(event: SubmitEvent) {
    event.preventDefault()
    const read = readAsOf(text, value.timeZone)
    if ("problem" in read) {
      setProblem(read.problem)
      return
    }
    onChange({ ...value, asOf: read.value })
    setText("")
  }

  return (
    <form onSubmit={replay} className="flex flex-col gap-2 border-t pt-2.5">
      <Label htmlFor={inputId} className="text-13">
        Replay as of a time in {value.timeZone}
      </Label>
      <Input
        id={inputId}
        value={text}
        placeholder="2026-11-14 09:00"
        aria-invalid={problem !== null || undefined}
        aria-describedby={problem === null ? undefined : problemId}
        onChange={(event) => {
          setText(event.target.value)
          setProblem(null)
        }}
      />
      {problem === null ? null : (
        <p id={problemId} role="alert" className="text-xs text-destructive">
          {problem}
        </p>
      )}
      <div className="flex flex-wrap gap-2">
        <Button type="submit" size="sm" disabled={pending}>
          Replay
        </Button>
        {value.asOf === null ? null : (
          <Button
            type="button"
            variant="outline"
            size="sm"
            disabled={pending}
            onClick={() => onChange({ ...value, asOf: null })}
          >
            Back to now
          </Button>
        )}
      </div>
    </form>
  )
}

function TimePill(props: PillProps) {
  const { value, onChange, editable, pending, admin, narrow } = props
  const label = windowLabel(value)
  const clock = windowClock(value)
  const icon = <ClockIcon aria-hidden="true" />
  const content = narrow ? (
    <PillText icon={icon} chevron={false}>
      {label ?? clock}
    </PillText>
  ) : (
    <PillText icon={icon} label={label} chevron={editable}>
      <span className="font-medium">{clock}</span>
    </PillText>
  )
  if (!editable) {
    return (
      <span className={staticPillClass}>
        <span className="sr-only">Window</span>
        {content}
      </span>
    )
  }
  return (
    <Popover>
      <PopoverTrigger
        render={
          <Button
            variant="outline"
            size="sm"
            className={pillClass}
            disabled={pending}
            aria-label={`Window: ${label === null ? "" : `${label}, `}${clock}`}
          />
        }
      >
        {content}
      </PopoverTrigger>
      <PopoverContent align="start" className="w-80">
        <PopoverTitle>Window</PopoverTitle>
        <div className="flex flex-wrap items-center gap-2">
          <TimeRangeControl
            value={{ from: value.from, to: value.to }}
            zone={value.timeZone}
            onChange={(range) => onChange({ ...value, ...range })}
          />
          <ZoneControl
            value={value.timeZone}
            disabled={pending === true}
            onChange={(timeZone) => onChange({ ...value, timeZone })}
          />
        </div>
        {admin ? <AsOfForm {...props} /> : null}
      </PopoverContent>
    </Popover>
  )
}

function AsOfPill(props: PillProps) {
  const { value, editable, admin, pending } = props
  if (value.asOf === null) return null
  const at = asOfShort(value.asOf, value.timeZone)
  const changes = editable && admin
  const content = (
    <PillText
      icon={<ClockIcon aria-hidden="true" />}
      label="As of"
      chevron={changes}
    >
      <span className="font-medium">{at}</span>
    </PillText>
  )
  if (!changes) {
    return <span className={cn(staticPillClass, amberClass)}>{content}</span>
  }
  return (
    <Popover>
      <PopoverTrigger
        render={
          <Button
            variant="outline"
            size="sm"
            className={cn(pillClass, amberClass)}
            disabled={pending}
            aria-label={`Replaying as of ${at}`}
          />
        }
      >
        {content}
      </PopoverTrigger>
      <PopoverContent align="start" className="w-80">
        <PopoverTitle>Replay</PopoverTitle>
        <AsOfForm {...props} />
      </PopoverContent>
    </Popover>
  )
}

function ReplayBanner({
  value,
  onChange,
  editable,
  pending,
  className,
}: Omit<Props, "admin"> & { className?: string }) {
  if (value.asOf === null) return null
  return (
    <div
      role="note"
      className={cn(
        "flex flex-wrap items-center gap-x-2.5 gap-y-1.5 rounded-control bg-status-warning-container px-3 py-2 text-13 text-status-warning",
        className
      )}
    >
      <ClockIcon aria-hidden="true" className="size-3.5 flex-none" />
      <span className="min-w-0 flex-1">
        {replayText(value.asOf, value.timeZone)}
      </span>
      {editable ? (
        <Button
          variant="outline"
          size="xs"
          className="text-foreground"
          disabled={pending}
          onClick={() => onChange({ ...value, asOf: null })}
        >
          Back to now
        </Button>
      ) : null}
    </div>
  )
}

export function ScopeBar({
  banner = true,
  end,
  ...props
}: Props & { banner?: boolean; end?: ReactNode }) {
  const narrow = useNarrow()
  const datasources = useDatasources()
  const empty = datasources.data !== undefined && datasources.data.length === 0
  const pills = { ...props, narrow }
  return (
    <>
      <section
        aria-label="Scope of this chat"
        className="flex w-full min-w-0 flex-col gap-2"
      >
        <div className="flex min-w-0 items-center gap-2">
          <div
            className={cn(
              "flex min-w-0 flex-1 items-center gap-2",
              narrow ? "overflow-x-auto" : "flex-wrap"
            )}
          >
            <TimePill {...pills} />
            <DatasourcePill {...pills} />
            {empty ? null : <ServicePill {...pills} />}
            {narrow ? null : <AsOfPill {...pills} />}
            {narrow ? null : (
              <HealthAlert value={props.value} signal={props.signal} />
            )}
          </div>
          {end === undefined ? null : <div className="flex-none">{end}</div>}
        </div>
        {narrow ? (
          <HealthAlert value={props.value} signal={props.signal} ownLine />
        ) : null}
        {banner ? <ReplayBanner {...props} /> : null}
      </section>
      {empty && props.editable ? <FirstSetup /> : null}
    </>
  )
}
