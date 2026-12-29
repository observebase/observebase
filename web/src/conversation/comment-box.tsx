import { useId, type RefObject } from "react"
import { ChartLineIcon } from "lucide-react"

import { Checkbox } from "@/components/ui/checkbox"
import { Label } from "@/components/ui/label"
import { cn } from "@/lib/utils"

import { AudienceLabel } from "./audience-label"
import type { CommentAsk } from "./comment-ask"
import { ResponderPicker } from "./responder-menu"

export function CommentContext({ text }: { text: string }) {
  return (
    <p className="flex items-center gap-1.5 px-3 pt-2.5 text-xs text-muted-foreground">
      <ChartLineIcon aria-hidden="true" className="size-3 flex-none" />
      <span className="min-w-0">{text}</span>
    </p>
  )
}

type FieldRef = RefObject<HTMLTextAreaElement | null>

function AskControls({ ask, field }: { ask: CommentAsk; field: FieldRef }) {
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
      <Label htmlFor={id} className="flex-none text-13 font-normal">
        Ask
      </Label>
      {ask.picker.current === null ? null : (
        <ResponderPicker state={ask.picker} field={field} variant="comment" />
      )}
    </span>
  )
}

export function CommentFooter({
  ask,
  field,
  onlyYou,
}: {
  ask: CommentAsk | null
  field: FieldRef
  onlyYou?: boolean | undefined
}) {
  return (
    <div className="flex min-w-0 items-center gap-1">
      {ask?.shown === true ? <AskControls ask={ask} field={field} /> : null}
      {ask?.state === "failed" ? (
        <ResponderPicker state={ask.picker} variant="comment" />
      ) : null}
      {onlyYou === undefined ? null : (
        <AudienceLabel
          onlyYou={onlyYou}
          className="pl-1 text-xs text-muted-foreground"
        />
      )}
    </div>
  )
}
