import { ChevronLeftIcon, ChevronRightIcon } from "lucide-react"

import { Button } from "@/components/ui/button"

import {
  neighborVersionId,
  positionText,
  versionPosition,
} from "./answer-versions"

export function AnswerVersionSwitcher({
  ids,
  shownId,
  onPick,
}: {
  ids: readonly string[]
  shownId: string
  onPick: (id: string) => void
}) {
  const position = versionPosition(ids, shownId)
  if (ids.length < 2 || position === null) return null
  const earlier = neighborVersionId(ids, shownId, -1)
  const later = neighborVersionId(ids, shownId, 1)
  return (
    <div
      role="group"
      aria-label="Answer versions"
      className="flex flex-none items-center gap-0.5"
    >
      <Button
        type="button"
        size="icon-xs"
        aria-label="Earlier answer"
        title="Earlier answer"
        className="narrow:size-11"
        disabled={earlier === null}
        onClick={() => earlier !== null && onPick(earlier)}
      >
        <ChevronLeftIcon aria-hidden="true" />
      </Button>
      <span
        aria-live="polite"
        className="text-xs text-muted-foreground tabular-nums"
      >
        {positionText(position, ids.length)}
      </span>
      <Button
        type="button"
        size="icon-xs"
        aria-label="Later answer"
        title="Later answer"
        className="narrow:size-11"
        disabled={later === null}
        onClick={() => later !== null && onPick(later)}
      >
        <ChevronRightIcon aria-hidden="true" />
      </Button>
    </div>
  )
}
