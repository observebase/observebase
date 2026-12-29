import { clockTime } from "@/chat/message-model"
import { MessageBody, noMentions } from "@/comments/message-body"
import { AuthorMark } from "@/components/author-mark"
import { Button } from "@/components/ui/button"
import { observebaseAgentMark } from "@/lib/author"

import { changedLine } from "./describe-state"
import type { CustomAgentDraft } from "./queries"
import { usdText } from "./state"

export function Request({ text }: { text: string }) {
  return (
    <div className="max-w-[60ch] self-end rounded-card bg-muted px-3 py-2 text-13 wrap-anywhere">
      <MessageBody body={text} mentions={noMentions} markdown />
    </div>
  )
}

export function Drafting({
  what,
  onCancel,
}: {
  what: string
  onCancel: () => void
}) {
  return (
    <div className="flex items-center gap-2 text-13 text-muted-foreground">
      <p role="status">Observer is drafting {what}.</p>
      <Button
        type="button"
        variant="ghost"
        size="sm"
        className="narrow:h-11"
        onClick={onCancel}
      >
        Cancel
      </Button>
    </div>
  )
}

export function ObserverSays({
  children,
  at,
}: {
  children: string
  at?: string | undefined
}) {
  return (
    <div className="flex items-start gap-2.5">
      <AuthorMark mark={observebaseAgentMark} />
      <div className="flex min-w-0 flex-col gap-0.5 text-13">
        <div className="flex items-baseline gap-2">
          <span className="font-semibold">Observer</span>
          {at === undefined ? null : (
            <time dateTime={at} className="text-xs text-muted-foreground">
              {clockTime(at)}
            </time>
          )}
        </div>
        <p className="wrap-anywhere">{children}</p>
      </div>
    </div>
  )
}

function windowText(seconds: number): string {
  const minutes = Math.round(seconds / 60)
  if (minutes < 60) {
    return `the last ${minutes} ${minutes === 1 ? "minute" : "minutes"}`
  }
  const hours = Math.round(seconds / 3600)
  if (hours < 48) return `the last ${hours} ${hours === 1 ? "hour" : "hours"}`
  return `the last ${Math.round(hours / 24)} days`
}

function sum(values: readonly number[]): number {
  return values.reduce((total, value) => total + value, 0)
}

function total(values: readonly (number | null)[]): number | null {
  const known = values.filter((value) => value !== null)
  return known.length === values.length ? sum(known) : null
}

type Backtested = Pick<CustomAgentDraft, "window_seconds" | "backtests">

export function backtestLine(draft: Backtested): string {
  const replayed = (draft.backtests ?? []).flatMap((item) =>
    item.backtest === null ? [] : [item.backtest]
  )
  if (draft.window_seconds === undefined || replayed.length === 0) return ""
  const window = windowText(draft.window_seconds)
  const woke = replayed.filter((result) => result.would_wake > 0)
  if (woke.length === 0) return `In ${window} it would not have woken.`
  const wakes = sum(woke.map((result) => result.would_wake))
  const times = wakes === 1 ? "time" : "times"
  const estimated = total(woke.map((result) => result.estimated_spend_usd))
  const highest = total(woke.map((result) => result.upper_bound_spend_usd))
  const spend =
    estimated !== null
      ? `, for about ${usdText(estimated)}`
      : highest !== null
        ? `, for up to ${usdText(highest)}`
        : ""
  return `In ${window} it would have woken ${wakes} ${times}${spend}.`
}

export function replyText(
  draft: CustomAgentDraft,
  first: boolean,
  backtest: Backtested = draft
): string {
  const head = !first
    ? `Made draft ${draft.number}.`
    : draft.change === undefined
      ? `Drafted ${draft.name}.`
      : `Drafted a change to ${draft.name}.`
  const changed = changedLine(draft)
  const said = changed === "" ? head : `${head} ${changed}.`
  const replayed = first ? backtestLine(backtest) : ""
  return replayed === "" ? said : `${said} ${replayed}`
}
