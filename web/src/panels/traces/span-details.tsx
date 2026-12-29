import { useId, type ReactNode, type Ref } from "react"
import { Link } from "@tanstack/react-router"
import { MinusIcon, PlusIcon } from "lucide-react"

import { BreakableName } from "@/components/breakable-name"
import { CopyButton } from "@/components/copy-button"
import { StatusLabel } from "@/components/status-label"
import { buttonVariants } from "@/components/ui/button"
import { Count } from "@/components/ui/count"
import { traceLink, tracesLink } from "@/lib/links"
import { cn } from "@/lib/utils"

import { withUniqueKeys } from "../frames"
import type {
  SearchLink,
  TraceLinkTarget,
  TraceSearchLink,
  TraceViewProps,
} from "./traces-panel"
import type { Span, SpanAttribute } from "./trace-model"

export function kindLine(span: Span): string {
  return [
    span.service,
    span.kind === null ? "" : `${span.kind.toLowerCase()} span`,
  ]
    .filter(Boolean)
    .join(" / ")
}

const kv3Columns = "grid-cols-[minmax(0,1fr)_minmax(0,1.3fr)_auto]"

function SectionHeading({ title, count }: { title: string; count: number }) {
  return (
    <h3 className="m-0 flex items-center text-xs font-semibold text-foreground">
      {title}
      <Count value={count} />
    </h3>
  )
}

function EventList({
  span,
  formatDuration,
}: {
  span: Span
  formatDuration: (ms: number) => string
}) {
  if (span.events.length === 0) return null
  return (
    <section className="flex flex-col gap-1">
      <SectionHeading title="Events" count={span.events.length} />
      <ol className="m-0 flex list-none flex-col gap-1.5 p-0">
        {withUniqueKeys(
          span.events,
          (event) => `${event.time}:${event.name}`
        ).map(({ key, item: event }) => (
          <li
            key={key}
            className="flex flex-col gap-0.5 rounded-control border border-border px-2 py-1.5"
          >
            <div className="flex justify-between gap-2">
              <span className="font-medium [overflow-wrap:anywhere]">
                {event.name}
              </span>
              <span className="shrink-0 text-muted-foreground tabular-nums">
                +{formatDuration(event.time - span.start)}
              </span>
            </div>
            <TextPairRows pairs={event.attributes} />
          </li>
        ))}
      </ol>
    </section>
  )
}

function TextPairRows({ pairs }: { pairs: Record<string, string> }) {
  return Object.entries(pairs).map(([key, value]) => (
    <div
      key={key}
      className={cn("grid min-h-6 items-center gap-x-2", kv3Columns)}
    >
      <span className="font-mono [overflow-wrap:anywhere] text-muted-foreground">
        <BreakableName name={key} />
      </span>
      <span
        className={cn(
          "col-span-2 font-mono [overflow-wrap:anywhere]",
          key === "exception.message" && "whitespace-pre-wrap"
        )}
      >
        {value}
      </span>
    </div>
  ))
}

function LinkList({
  span,
  target,
}: {
  span: Span
  target: TraceLinkTarget | undefined
}) {
  if (span.links.length === 0) return null
  return (
    <section className="flex flex-col gap-1">
      <SectionHeading title="Links" count={span.links.length} />
      <ol className="m-0 flex list-none flex-col gap-1.5 p-0">
        {withUniqueKeys(
          span.links,
          (link) => `${link.traceId}:${link.spanId}`
        ).map(({ key, item: link }) => (
          <li
            key={key}
            className="flex flex-col gap-0.5 rounded-control border border-border px-2 py-1.5"
          >
            <div className="flex flex-wrap gap-x-2 gap-y-0.5">
              <span className="text-muted-foreground">Trace</span>
              {target ? (
                <Link
                  {...traceLink(link.traceId, target.ds, target, link.spanId)}
                  className="font-mono [overflow-wrap:anywhere] underline-offset-3 hover:underline"
                >
                  {link.traceId}
                </Link>
              ) : (
                <span className="font-mono [overflow-wrap:anywhere]">
                  {link.traceId}
                </span>
              )}
              <span className="text-muted-foreground">Span</span>
              <span className="font-mono [overflow-wrap:anywhere]">
                {link.spanId}
              </span>
            </div>
            <TextPairRows pairs={link.attributes} />
          </li>
        ))}
      </ol>
    </section>
  )
}

function SearchAction({
  link,
  label,
  children,
}: {
  link: TraceSearchLink
  label: string
  children: ReactNode
}) {
  return (
    <Link
      {...tracesLink(link.uid, { q: link.q })}
      aria-label={label}
      className={cn(buttonVariants({ size: "icon-xs" }), "size-5")}
    >
      {children}
    </Link>
  )
}

function AttributeRow({
  attribute,
  searchLink,
}: {
  attribute: SpanAttribute
  searchLink: SearchLink | undefined
}) {
  const include = searchLink?.(attribute, false) ?? null
  const exclude = searchLink?.(attribute, true) ?? null
  return (
    <div className={cn("group grid min-h-7 items-center gap-x-2", kv3Columns)}>
      <span className="font-mono [overflow-wrap:anywhere] text-muted-foreground">
        <BreakableName name={attribute.key} />
      </span>
      <span className="font-mono [overflow-wrap:anywhere] whitespace-pre-wrap">
        {attribute.text}
      </span>
      <span className="flex items-center gap-0.5 opacity-0 group-focus-within:opacity-100 group-hover:opacity-100 [@media(hover:none)]:opacity-100">
        {include ? (
          <SearchAction
            link={include}
            label={`Search traces where ${attribute.key} is ${attribute.text}`}
          >
            <PlusIcon aria-hidden="true" />
          </SearchAction>
        ) : null}
        {exclude ? (
          <SearchAction
            link={exclude}
            label={`Search traces where ${attribute.key} is not ${attribute.text}`}
          >
            <MinusIcon aria-hidden="true" />
          </SearchAction>
        ) : null}
        <CopyButton
          size="icon-xs"
          className="size-5"
          text={attribute.text}
          label={`Copy value ${attribute.text}`}
        />
      </span>
    </div>
  )
}

function AttributeSection({
  title,
  items,
  searchLink,
}: {
  title: string
  items: SpanAttribute[]
  searchLink: SearchLink | undefined
}) {
  if (items.length === 0) return null
  return (
    <section className="flex flex-col gap-0.5">
      <SectionHeading title={title} count={items.length} />
      {withUniqueKeys(items, (attribute) => attribute.key).map(
        ({ key, item: attribute }) => (
          <AttributeRow
            key={key}
            attribute={attribute}
            searchLink={searchLink}
          />
        )
      )}
    </section>
  )
}

const attributeGroups = [
  { source: "span", title: "Span attributes" },
  { source: "resource", title: "Resource attributes" },
] as const

export function SpanAttributes({
  ref,
  id,
  span,
  formatDuration,
  className,
}: {
  ref?: Ref<HTMLDivElement>
  id?: string
  span: Span
  formatDuration: (ms: number) => string
  className: string
}) {
  const headingId = useId()
  const groups = attributeGroups.flatMap((group) => {
    const items = span.attributes.filter(
      (attribute) => attribute.source === group.source
    )
    return items.length === 0 ? [] : [{ ...group, items }]
  })
  return (
    <div
      ref={ref}
      id={id}
      className={cn("flex flex-col gap-2 text-xs", className)}
    >
      <p className="text-13 font-medium text-foreground">
        {span.operation || span.id}
      </p>
      {span.kind !== null ? (
        <p className="text-muted-foreground">{kindLine(span)}</p>
      ) : null}
      {groups.length === 0 ? (
        <p className="text-muted-foreground">No attributes.</p>
      ) : (
        groups.map((group) => (
          <div key={group.source} className="flex flex-col gap-1">
            <p
              id={`${headingId}-${group.source}`}
              className="text-xs font-medium text-muted-foreground"
            >
              {group.title}
            </p>
            <dl
              aria-labelledby={`${headingId}-${group.source}`}
              className="m-0 grid grid-cols-[minmax(5rem,max-content)_minmax(0,1fr)] gap-x-3 gap-y-0.5"
            >
              {withUniqueKeys(group.items, (attribute) => attribute.key).map(
                ({ key, item: attribute }) => (
                  <div key={key} className="contents">
                    <dt className="[overflow-wrap:anywhere] text-muted-foreground">
                      <BreakableName name={attribute.key} />
                    </dt>
                    <dd className="m-0 font-mono [overflow-wrap:anywhere] whitespace-pre-wrap">
                      {attribute.text}
                    </dd>
                  </div>
                )
              )}
            </dl>
          </div>
        ))
      )}
      <EventList span={span} formatDuration={formatDuration} />
    </div>
  )
}

export function SpanDetails({
  span,
  model,
  searchLink,
  traceLinks,
  extra,
}: {
  span: Span
  model: TraceViewProps["model"]
  searchLink: SearchLink | undefined
  traceLinks: TraceLinkTarget | undefined
  extra: ReactNode
}) {
  const share =
    model.duration > 0 ? Math.round((span.duration / model.duration) * 100) : 0
  const spanAttributes = span.attributes.filter(
    (attribute) => attribute.source === "span"
  )
  const resourceAttributes = span.attributes.filter(
    (attribute) => attribute.source === "resource"
  )
  return (
    <div className="flex flex-col gap-3 text-xs">
      <p className="flex flex-wrap gap-x-2.5 gap-y-0.5 tabular-nums">
        <span className="font-medium">
          <StatusLabel tone={span.error ? "critical" : "ok"}>
            {span.error ? "Error" : "OK"}
          </StatusLabel>
        </span>
        <span>{model.formatDuration(span.duration)}</span>
        <span className="text-muted-foreground">{share}% of the trace</span>
        <span className="text-muted-foreground">
          starts at +{model.formatDuration(span.start - model.start)}
        </span>
      </p>
      {span.statusMessage !== "" ? (
        <p className="wrap-break-word">{span.statusMessage}</p>
      ) : null}
      {span.attributes.length === 0 ? (
        <p className="text-muted-foreground">No attributes.</p>
      ) : null}
      <AttributeSection
        title="Attributes"
        items={spanAttributes}
        searchLink={searchLink}
      />
      <AttributeSection
        title="Resource"
        items={resourceAttributes}
        searchLink={searchLink}
      />
      <EventList span={span} formatDuration={model.formatDuration} />
      <LinkList span={span} target={traceLinks} />
      {extra}
    </div>
  )
}
