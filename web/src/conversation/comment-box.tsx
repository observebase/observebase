import { useId } from "react"
import { ChartLineIcon } from "lucide-react"

import { Checkbox } from "@/components/ui/checkbox"
import { Label } from "@/components/ui/label"
import { cn } from "@/lib/utils"

import { AudienceLabel } from "./audience-label"
import type { CommentAsk } from "./comment-ask"
import { LoadFailed } from "./responder-menu"

export function CommentContext({ text }: { text: string }) {
  return (
    <p className="flex items-center gap-1.5 px-3 pt-2.5 text-xs text-muted-foreground">
      <ChartLineIcon aria-hidden="true" className="size-3 flex-none" />
      <span className="line-clamp-2 min-w-0 wrap-anywhere" title={text}>
        {text}
      </span>
    </p>
  )
}

function askLabel({ current }: CommentAsk): string {
  return current === null || current.kind === "builtin"
    ? "Ask"
    : `Ask ${current.name}`
}

function AskControl({ ask }: { ask: CommentAsk }) {
  const id = useId()
  return (
    <span
      className={cn(
        "inline-flex min-w-0 items-center gap-2 pl-1 text-13",
        ask.ticked ? "text-foreground" : "text-muted-foreground"
      )}
    >
      <Checkbox
        id={id}
        checked={ask.ticked}
        disabled={!ask.tickable}
        onCheckedChange={ask.setTicked}
      />
      <Label htmlFor={id} className="min-w-0 text-13 font-normal">
        <span className="truncate">{askLabel(ask)}</span>
      </Label>
    </span>
  )
}

export function CommentFooter({
  ask,
  onlyYou,
}: {
  ask: CommentAsk | null
  onlyYou?: boolean | undefined
}) {
  return (
    <div className="flex min-w-0 items-center gap-1">
      {ask?.shown === true ? <AskControl ask={ask} /> : null}
      {ask?.state === "failed" ? <LoadFailed onRetry={ask.retry} /> : null}
      {onlyYou === undefined ? null : (
        <AudienceLabel
          onlyYou={onlyYou}
          className="pl-1 text-xs text-muted-foreground"
        />
      )}
    </div>
  )
}
