import { Slider } from "@base-ui/react/slider"
import type { KeyboardEvent, MouseEvent, ReactNode } from "react"

import { cn } from "@/lib/utils"
import { effortName, effortNote } from "@/settings/format"

import { effortHeading, nearestStop, stopPercent } from "./effort-stops"

const firstStopKeys = new Set(["ArrowLeft", "ArrowDown", "Home"])

function UseEffortButton({
  compact,
  onClick,
  children,
}: {
  compact: boolean
  onClick: () => void
  children: ReactNode
}) {
  return (
    <button
      type="button"
      onClick={onClick}
      className={cn(
        "rounded-control px-1 text-xs text-muted-foreground outline-none hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring",
        compact ? "h-11" : "h-6"
      )}
    >
      {children}
    </button>
  )
}

function EffortStops({
  efforts,
  effort,
  heading,
  compact,
  onChange,
}: {
  efforts: readonly string[]
  effort: string | null
  heading: string
  compact: boolean
  onChange: (effort: string) => void
}) {
  const unset = effort === null
  const index = effort === null ? 0 : Math.max(0, efforts.indexOf(effort))
  const first = efforts[0]
  const last = efforts[efforts.length - 1]
  const choose = (stop: number) => {
    const picked = efforts[stop]
    if (picked !== undefined && picked !== effort) onChange(picked)
  }
  const onKeyDown = (event: KeyboardEvent<HTMLInputElement>) => {
    if (unset && firstStopKeys.has(event.key)) choose(0)
  }
  const onClick = (event: MouseEvent<HTMLElement>) => {
    if (!unset) return
    const box = event.currentTarget.getBoundingClientRect()
    choose(nearestStop((event.clientX - box.left) / box.width, efforts.length))
  }
  return (
    <div className="px-3" data-slot="effort-slider">
      <Slider.Root
        value={index}
        min={0}
        max={efforts.length - 1}
        step={1}
        onValueChange={choose}
      >
        <Slider.Control
          onClick={onClick}
          className={cn(
            "relative flex w-full touch-none items-center select-none",
            compact ? "h-11" : "h-7"
          )}
        >
          <Slider.Track className="relative h-1 w-full rounded-full bg-muted">
            {unset ? null : (
              <Slider.Indicator className="rounded-full bg-primary" />
            )}
            {efforts.map((stop, stopIndex) => (
              <span
                key={stop}
                aria-hidden="true"
                style={{
                  left: `${stopPercent(stopIndex, efforts.length)}%`,
                }}
                className={cn(
                  "absolute top-1/2 size-2 -translate-x-1/2 -translate-y-1/2 rounded-full",
                  !unset && stopIndex <= index ? "bg-primary" : "bg-border"
                )}
              />
            ))}
          </Slider.Track>
          <Slider.Thumb
            onKeyDown={onKeyDown}
            getAriaLabel={() => "Effort"}
            getAriaValueText={() => heading}
            className={cn(
              "size-4 rounded-full border-2 bg-background outline-none has-[:focus-visible]:ring-2 has-[:focus-visible]:ring-ring motion-safe:transition-transform active:motion-safe:scale-110",
              unset ? "border-border" : "border-primary"
            )}
          />
        </Slider.Control>
      </Slider.Root>
      <div className="flex justify-between text-xs text-muted-foreground">
        <span>{first === undefined ? null : effortName(first)}</span>
        <span>{last === undefined ? null : effortName(last)}</span>
      </div>
    </div>
  )
}

export function EffortSlider({
  efforts,
  effort,
  defaultEffort,
  compact,
  onChange,
}: {
  efforts: readonly string[]
  effort: string | null
  defaultEffort: string | null
  compact: boolean
  onChange: (effort: string | null) => void
}) {
  const unset = effort === null
  const heading = effortHeading(effort, defaultEffort, effortName)
  const sole = efforts.length === 1 ? efforts[0] : undefined
  const note = effort === null ? null : effortNote(effort)
  return (
    <div className="px-1.5 pb-1.5">
      <div
        className={cn(
          "flex items-center justify-between gap-2 px-1.5",
          compact ? "min-h-11" : "min-h-7"
        )}
      >
        <span className="text-xs font-medium text-muted-foreground">
          Effort
        </span>
        <span className="flex items-center gap-2">
          {effort !== defaultEffort ? (
            <UseEffortButton compact={compact} onClick={() => onChange(null)}>
              Use default
            </UseEffortButton>
          ) : null}
          <span className="text-xs font-medium text-foreground">{heading}</span>
        </span>
      </div>
      {sole !== undefined && unset ? (
        <div className="px-1.5">
          <UseEffortButton compact={compact} onClick={() => onChange(sole)}>
            Use {effortName(sole)}
          </UseEffortButton>
        </div>
      ) : null}
      {efforts.length < 2 ? null : (
        <EffortStops
          efforts={efforts}
          effort={effort}
          heading={heading}
          compact={compact}
          onChange={onChange}
        />
      )}
      {note === null ? null : (
        <p className="px-1.5 pt-1 text-xs text-foreground">{note}</p>
      )}
    </div>
  )
}
