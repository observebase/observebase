import { useLayoutEffect, type RefObject } from "react"

import { cn } from "@/lib/utils"

import { segmentsOf, type Mark, type MarkKind } from "./tokens"

const markClass: Record<MarkKind, string> = {
  thing: "rounded-chip bg-primary-container",
  mention: "rounded-chip bg-primary-container",
  unreadable: "rounded-chip bg-status-warning-container",
  time: "underline decoration-primary decoration-dotted decoration-2 underline-offset-4",
}

export function followScroll(
  mirror: HTMLElement | null,
  field: HTMLElement | null
) {
  if (mirror !== null && field !== null) mirror.scrollTop = field.scrollTop
}

export function TokenMirror({
  text,
  marks,
  className,
  mirror,
  field,
}: {
  text: string
  marks: readonly Mark[]
  className: string
  mirror: RefObject<HTMLDivElement | null>
  field: RefObject<HTMLTextAreaElement | null>
}) {
  const shown = marks.length > 0
  useLayoutEffect(() => {
    followScroll(mirror.current, field.current)
  }, [text, shown, mirror, field])
  if (!shown) return null
  return (
    <div
      ref={mirror}
      aria-hidden="true"
      data-testid="token-mirror"
      className={cn(
        "pointer-events-none absolute inset-0 overflow-hidden wrap-break-word whitespace-pre-wrap text-transparent",
        className
      )}
    >
      {segmentsOf(text, marks).map((segment) => (
        <span
          key={segment.at}
          data-mark={segment.kind ?? undefined}
          className={
            segment.kind === null
              ? undefined
              : cn("box-decoration-clone", markClass[segment.kind])
          }
        >
          {segment.text}
        </span>
      ))}
      {text.endsWith("\n") ? "​" : null}
    </div>
  )
}
