import {
  useEffect,
  type ComponentProps,
  type ReactNode,
  type RefObject,
} from "react"

import type { useThreads } from "@/comments/thread-queries"
import { RoleNote } from "@/components/role-note"
import { Composer } from "@/conversation/composer"
import { composerChipSelectClass } from "@/conversation/composer-parts"
import type { SpotTarget } from "@/conversation/send-plan"
import type { ComposerModel } from "@/conversation/use-composer"
import { cn } from "@/lib/utils"
import type { TextField } from "@/message-field/text-field"

import { BlockSelect } from "./block-select"
import type { DiscussionBlocks } from "./discussion-message"
import type { BlockRef } from "./discussion-model"

export type ComposerAbout = {
  target: SpotTarget
  label: string
  onRemove: () => void
}

export type WantedFocus = { wanted: boolean; onFocused: () => void }

const readOnlyText =
  "You can read this discussion. Users who can comment write here."

export function disabledReasonOf(
  { isPending, isError }: ReturnType<typeof useThreads>,
  canWrite: boolean
): string | null {
  if (isPending) return "Loading the discussion"
  if (isError) return "The discussion is not loaded"
  return canWrite ? null : readOnlyText
}

export function spotOf(
  anchor: string | null,
  onDashboard: boolean
): SpotTarget | undefined {
  if (anchor === null) return undefined
  return onDashboard ? { panelId: anchor } : { blockId: anchor }
}

export function useWantedFocus(
  field: RefObject<TextField | null>,
  focus: WantedFocus | undefined,
  isEnabled: boolean
) {
  const isWanted = focus?.wanted === true
  const onFocused = focus?.onFocused
  useEffect(() => {
    const element = field.current
    if (!isWanted || !isEnabled || element === null) return
    element.focus()
    element.setSelectionRange(element.value.length, element.value.length)
    onFocused?.()
  }, [isWanted, isEnabled, onFocused, field])
}

export function ReadOnlyNote({
  notice,
  action,
}: {
  notice: ReactNode
  action: ReactNode
}) {
  return (
    <div className="flex flex-wrap items-start justify-between gap-x-3 gap-y-2">
      <div className="min-w-0 flex-[1_1_16rem]">
        {notice ?? <RoleNote>{readOnlyText}</RoleNote>}
      </div>
      {action}
    </div>
  )
}

export function FeedComposer({
  model,
  about,
  anchored,
  blocks,
  ...rest
}: Pick<
  ComponentProps<typeof Composer>,
  "onlyYou" | "notice" | "disabledReason" | "runShown"
> & {
  model: ComposerModel
  about: ComposerAbout | undefined
  anchored: BlockRef | undefined
  blocks: DiscussionBlocks | undefined
}) {
  const label = "Write a comment"
  const pageChips =
    about === undefined
      ? []
      : [
          {
            id: "about",
            label: `About ${about.label}`,
            removeLabel: "Write about the whole page",
            onRemove: () => {
              about.onRemove()
              model.field.current?.focus()
            },
          },
        ]
  return (
    <Composer
      {...rest}
      model={model}
      label={label}
      placeholder={label}
      context={anchored?.title}
      aboutChips={pageChips}
      chips={
        blocks?.onAnchorChange === undefined ? undefined : (
          <BlockSelect
            label="Write on"
            noneLabel={blocks.noneLabel ?? "On the whole page"}
            optionPrefix="On "
            blocks={blocks.items}
            value={anchored?.id ?? null}
            onChange={blocks.onAnchorChange}
            className={cn("max-w-full min-w-0", composerChipSelectClass)}
          />
        )
      }
    />
  )
}
