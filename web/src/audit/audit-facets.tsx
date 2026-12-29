import { useRef, type RefObject } from "react"
import { useQuery } from "@tanstack/react-query"
import { ChevronRightIcon, MinusIcon } from "lucide-react"

import type { AuditWindowKey } from "@/api/keys"
import { Button } from "@/components/ui/button"
import { Count } from "@/components/ui/count"
import { Skeleton } from "@/components/ui/skeleton"
import { countText } from "@/lib/text"
import { useNarrow } from "@/lib/use-narrow"
import { cn } from "@/lib/utils"

import { facetRemainder, liveFacetValues } from "./live-counts"
import {
  auditFacetsQuery,
  auditFieldsQuery,
  auditHistogramQuery,
  facetValues,
} from "./queries"
import {
  canEditTerms,
  termState,
  toggleTermRemembering,
  type WrapMemory,
  type FacetField,
} from "./query-text"
import type { AuditEvent } from "./stream"

const facetFields = [
  { name: "actor_name", label: "Actor" },
  { name: "action", label: "Action" },
  { name: "outcome", label: "Outcome" },
  { name: "origin", label: "Origin" },
  { name: "initiator", label: "Initiator" },
] as const

export function AuditFacets({
  window,
  query,
  live,
  onQuery,
}: {
  window: AuditWindowKey
  query: string
  live: readonly AuditEvent[]
  onQuery: (q: string) => void
}) {
  const fields = useQuery(auditFieldsQuery())
  const wrapMemory = useRef<WrapMemory | null>(null)
  const editable = canEditTerms(query)
  const narrow = useNarrow()
  const groups = (
    <div className="flex flex-wrap gap-x-6 gap-y-3">
      {facetFields.map((facet) => (
        <FacetGroup
          key={facet.name}
          window={window}
          query={query}
          label={facet.label}
          field={{
            name: facet.name,
            aliases:
              fields.data?.fields.find((field) => field.name === facet.name)
                ?.aliases ?? [],
          }}
          editable={editable}
          live={live}
          wrapMemoryRef={wrapMemory}
          onQuery={onQuery}
        />
      ))}
    </div>
  )
  if (!narrow) return groups
  return (
    <details className="group/disclosure rounded-card border">
      <summary className="flex cursor-pointer list-none items-center gap-1.5 rounded-card px-3 py-2.5 text-13 font-medium outline-none focus-visible:ring-2 focus-visible:ring-ring [&::-webkit-details-marker]:hidden">
        <ChevronRightIcon
          aria-hidden="true"
          className="size-4 flex-none text-muted-foreground group-open/disclosure:rotate-90 motion-safe:transition-transform"
        />
        Filters
      </summary>
      <div className="px-3 pb-3">{groups}</div>
    </details>
  )
}

function FacetGroup({
  window,
  query,
  label,
  field,
  editable,
  live,
  wrapMemoryRef,
  onQuery,
}: {
  window: AuditWindowKey
  query: string
  label: string
  field: FacetField
  editable: boolean
  live: readonly AuditEvent[]
  wrapMemoryRef: RefObject<WrapMemory | null>
  onQuery: (q: string) => void
}) {
  const facets = useQuery(auditFacetsQuery(window, field.name))
  const histogram = useQuery(auditHistogramQuery(window))
  if (facets.isError) return null
  const values = liveFacetValues(
    facets.data?.values ?? [],
    live,
    field.name,
    facetValues
  )
  const cutOff = values.length >= facetValues
  const remainder =
    histogram.data === undefined
      ? 0
      : facetRemainder(values, histogram.data.total + live.length)

  function toggle(value: string, exclude: boolean) {
    const next = toggleTermRemembering(
      query,
      field,
      value,
      exclude,
      wrapMemoryRef.current
    )
    if (next === null) return
    wrapMemoryRef.current = next.memory
    onQuery(next.text)
  }

  return (
    <div
      role="group"
      aria-label={`${label} values`}
      className="flex min-w-0 flex-col gap-1.5"
    >
      <span className="text-xs text-muted-foreground">
        {label}
        {cutOff ? ` (top ${facetValues})` : null}
      </span>
      {facets.data === undefined ? (
        <Skeleton className="h-6 w-32" />
      ) : values.length === 0 ? (
        <span className="text-xs text-muted-foreground">None</span>
      ) : (
        <ul className="flex flex-wrap gap-1.5">
          {values.map(({ value, count }) => (
            <FacetValue
              key={value}
              label={label}
              value={value}
              count={count}
              state={termState(query, field, value)}
              editable={editable}
              onToggle={(exclude) => toggle(value, exclude)}
            />
          ))}
          {remainder === 0 ? null : (
            <Remainder label={label} count={remainder} cutOff={cutOff} />
          )}
        </ul>
      )}
    </div>
  )
}

function FacetValue({
  label,
  value,
  count,
  state,
  editable,
  onToggle,
}: {
  label: string
  value: string
  count: number
  state: ReturnType<typeof termState>
  editable: boolean
  onToggle: (exclude: boolean) => void
}) {
  return (
    <li
      className={cn(
        "inline-flex h-6 items-center rounded-chip border text-xs",
        state === "include" &&
          "border-primary bg-primary-container text-on-primary-container"
      )}
    >
      <button
        type="button"
        aria-pressed={state === "include"}
        disabled={!editable}
        onClick={() => onToggle(false)}
        className="inline-flex h-full max-w-[220px] items-center gap-1.5 rounded-chip px-2 outline-none focus-visible:ring-2 focus-visible:ring-ring disabled:cursor-not-allowed disabled:opacity-60"
      >
        <span className={cn("truncate", state === "exclude" && "line-through")}>
          {value}
        </span>
        <Count value={count} selected={state === "include"} className="ml-0" />
      </button>
      <Button
        size="icon-xs"
        aria-pressed={state === "exclude"}
        aria-label={`Leave out ${label.toLowerCase()} ${value}`}
        title={`Leave out ${value}`}
        disabled={!editable}
        onClick={() => onToggle(true)}
      >
        <MinusIcon aria-hidden="true" />
      </Button>
    </li>
  )
}

function Remainder({
  label,
  count,
  cutOff,
}: {
  label: string
  count: number
  cutOff: boolean
}) {
  return (
    <li
      className="inline-flex h-6 items-center text-xs text-muted-foreground"
      title={
        cutOff
          ? `Events with another ${label.toLowerCase()}, or none`
          : `Events with no ${label.toLowerCase()}`
      }
    >
      {cutOff ? `+${countText(count)} more` : `${countText(count)} with none`}
    </li>
  )
}
