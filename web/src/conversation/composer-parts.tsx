import type { ReactNode } from "react"
import {
  ArrowUpIcon,
  ChevronDownIcon,
  CpuIcon,
  MessageSquareIcon,
} from "lucide-react"

import { AuthorMark } from "@/components/author-mark"
import type { AuthorMarkModel } from "@/lib/author"
import { Button } from "@/components/ui/button"
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuGroup,
  DropdownMenuLabel,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu"
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select"
import { cn } from "@/lib/utils"
import { effortName } from "@/settings/format"

import { signalKindLabels, signalKinds, type SignalKind } from "./composer-kind"
import { AudienceLabel } from "./audience-label"
import { EffortSlider } from "./effort-slider"
import { choiceText, providerGroups, useModelChoice } from "./model-choice"

export const composerFrameClass =
  "flex w-full flex-col rounded-card border border-input bg-background focus-within:ring-2 focus-within:ring-ring has-aria-invalid:border-destructive has-aria-invalid:ring-2 has-aria-invalid:ring-destructive/20 has-aria-invalid:focus-within:ring-destructive"

export const composerTextareaClass =
  "relative block field-sizing-content w-full min-w-0 resize-none border-0 bg-transparent outline-none placeholder:text-muted-foreground disabled:cursor-not-allowed disabled:opacity-60"

export const composerFullTextClass =
  "[scrollbar-gutter:stable] px-4 pt-2.5 pb-1.5 text-[15px] leading-[1.5] narrow:text-base"

export const composerRoundButtonClass = "size-8 rounded-full narrow:size-11"

export const composerMentionClass = "size-8 narrow:size-11"

export const composerChipSelectClass = "h-6 py-0 text-xs"

export function ComposerSendButton({
  label,
  empty,
  disabled,
  busy,
}: {
  label: string
  empty: boolean
  disabled: boolean
  busy: boolean
}) {
  return (
    <Button
      type="submit"
      variant={empty ? "secondary" : "default"}
      size="icon"
      aria-label={label}
      title={label}
      disabled={disabled}
      focusableWhenDisabled
      aria-busy={busy || undefined}
      className={composerRoundButtonClass}
    >
      <ArrowUpIcon aria-hidden="true" className="size-4 narrow:size-[18px]" />
    </Button>
  )
}

export function SignalKindChip({
  value,
  onChange,
}: {
  value: SignalKind
  onChange: (kind: SignalKind) => void
}) {
  const items = signalKinds.map((kind) => ({
    value: kind,
    label: signalKindLabels[kind],
  }))
  return (
    <Select<SignalKind>
      items={items}
      value={value}
      onValueChange={(next) => {
        if (next !== null) onChange(next)
      }}
    >
      <SelectTrigger
        size="sm"
        aria-label="Search or ask"
        className={cn(
          composerChipSelectClass,
          "w-fit flex-none gap-1 rounded-chip border-0 bg-primary-container px-2 font-medium text-on-primary-container narrow:h-7 [&_svg:not([class*='size-'])]:size-3"
        )}
      >
        <SelectValue />
      </SelectTrigger>
      <SelectContent alignItemWithTrigger={false} align="start" side="top">
        {items.map((item) => (
          <SelectItem key={item.value} value={item.value}>
            {item.label}
          </SelectItem>
        ))}
      </SelectContent>
    </Select>
  )
}

export function RecipientLine({
  recipient,
  mark = null,
  picker,
  landing,
  onlyYou,
}: {
  recipient: string
  mark?: AuthorMarkModel | null
  picker?: ReactNode
  landing?: string | null
  onlyYou: boolean | null
}) {
  return (
    <div className="flex min-w-0 items-center gap-x-1.5 overflow-hidden text-xs whitespace-nowrap text-muted-foreground [&>*]:flex-none [&>:last-child]:flex-initial">
      {picker ?? (
        <span className="flex items-center gap-1.5">
          {mark === null ? null : <AuthorMark mark={mark} size={20} />}
          {recipient}
        </span>
      )}
      {onlyYou === null ? null : (
        <>
          <span aria-hidden="true">·</span>
          <AudienceLabel onlyYou={onlyYou} />
        </>
      )}
      {landing == null ? null : (
        <>
          <span aria-hidden="true">·</span>
          <span className="flex min-w-0 items-center gap-1" title={landing}>
            <MessageSquareIcon
              aria-hidden="true"
              className="size-3 flex-none"
            />
            <span className="truncate">{landing}</span>
          </span>
        </>
      )}
    </div>
  )
}

export function ModelControl({ compact }: { compact: boolean }) {
  const { choice, hidden, models, chooseModel, chooseEffort } = useModelChoice()
  if (hidden || choice === null) return null
  const text = choiceText(choice)
  return (
    <DropdownMenu>
      <DropdownMenuTrigger
        aria-label={`Model: ${choice.entry.label}${
          choice.effort === null ? "" : `, effort ${effortName(choice.effort)}`
        }`}
        title={text}
        className={cn(
          "flex flex-none items-center gap-1 rounded-chip text-xs text-muted-foreground outline-none hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring",
          "ml-auto",
          compact ? "size-11 justify-center" : "h-7 min-w-0 px-2"
        )}
      >
        {compact ? (
          <CpuIcon aria-hidden="true" className="size-[18px]" />
        ) : (
          <>
            <span className="truncate">
              {choice.entry.label}
              {choice.effort === null ? null : (
                <span className="@max-[480px]/composer:hidden">
                  {` · ${effortName(choice.effort)}`}
                </span>
              )}
            </span>
            <ChevronDownIcon aria-hidden="true" className="size-3 flex-none" />
          </>
        )}
      </DropdownMenuTrigger>
      <DropdownMenuContent side="top" align="end" className="w-72">
        <DropdownMenuRadioGroup
          value={choice.entry.id}
          onValueChange={(id) => {
            const entry = models.find((model) => model.id === id)
            if (entry !== undefined) chooseModel(entry)
          }}
        >
          {providerGroups(models).map((group) => (
            <DropdownMenuGroup key={group.provider}>
              <DropdownMenuLabel>{group.label}</DropdownMenuLabel>
              {group.models.map((entry) => (
                <DropdownMenuRadioItem
                  key={entry.id}
                  value={entry.id}
                  className="rounded-control text-13"
                >
                  <span className="flex-1 truncate">{entry.label}</span>
                  {entry.priced ? null : (
                    <span className="text-xs text-muted-foreground">
                      No price
                    </span>
                  )}
                </DropdownMenuRadioItem>
              ))}
            </DropdownMenuGroup>
          ))}
        </DropdownMenuRadioGroup>
        {choice.entry.efforts.length === 0 ? null : (
          <>
            <DropdownMenuSeparator />
            <EffortSlider
              efforts={choice.entry.efforts}
              effort={choice.effort}
              defaultEffort={choice.entry.default_effort}
              compact={compact}
              onChange={chooseEffort}
            />
          </>
        )}
      </DropdownMenuContent>
    </DropdownMenu>
  )
}
